package distance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	dureeDefi  = 2 * time.Minute
	dureeVisit = 10 * time.Minute // sans geste
	maxVisites = 8
	maxJournal = 300
)

// Porte traduit les demandes déchiffrées en gestes de l'interface locale, et ne laisse passer que ceux d'une courte liste :
// voir les blocages, ouvrir et fermer des sites et des programmes. Le code, les réglages, le mode « tout ouvrir » et la
// désinstallation ne se touchent que sur place.
type Porte struct {
	Interface http.Handler // l'interface locale : mêmes contrôles, même compte d'essais de code
	Nom       string       // nom de cet ordinateur
	Consigner func(Action)

	mu      sync.Mutex
	defis   map[string]time.Time
	visites map[string]*visite
}

type visite struct {
	session  string // session de l'interface locale
	appareil string
	numero   int64 // dernier numéro reçu : une demande rejouée est refusée
	fin      time.Time
	mu       sync.Mutex
}

type message struct {
	Type     string          `json:"t"`
	Defi     string          `json:"defi"`
	Code     string          `json:"code"`
	Appareil string          `json:"appareil"`
	Visite   string          `json:"visite"`
	Numero   int64           `json:"numero"`
	Geste    string          `json:"geste"`
	Corps    json.RawMessage `json:"corps"`
}

// Reponse à une demande. Statut suit les codes HTTP.
type Reponse struct {
	Statut int `json:"statut"`
	Corps  any `json:"corps"`
}

func refus(n int, m string) Reponse { return Reponse{n, map[string]any{"erreur": m}} }

// Oublier ferme toutes les visites.
func (p *Porte) Oublier() {
	p.mu.Lock()
	p.defis, p.visites = nil, nil
	p.mu.Unlock()
}

// Traiter répond à un message déchiffré.
func (p *Porte) Traiter(clair []byte) []byte {
	var m message
	r := refus(400, "Demande illisible.")
	if json.Unmarshal(clair, &m) == nil {
		switch m.Type {
		case "bonjour":
			r = p.bonjour()
		case "entrer":
			r = p.entrer(m)
		case "faire":
			r = p.faire(m)
		}
	}
	b, _ := json.Marshal(r)
	return b
}

func (p *Porte) menage(n time.Time) {
	for k, f := range p.defis {
		if n.After(f) {
			delete(p.defis, k)
		}
	}
	for k, v := range p.visites {
		if n.After(v.fin) {
			delete(p.visites, k)
		}
	}
}

// bonjour donne un défi à usage unique : une entrée enregistrée au passage ne peut pas être rejouée.
func (p *Porte) bonjour() Reponse {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := time.Now()
	p.menage(n)
	if p.defis == nil {
		p.defis = map[string]time.Time{}
	}
	if len(p.defis) >= 50 {
		return refus(429, "Trop de demandes. Réessaie dans deux minutes.")
	}
	d := tirer(16)
	p.defis[d] = n.Add(dureeDefi)
	return Reponse{200, map[string]any{"defi": d, "ordinateur": p.Nom}}
}

func propre(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return strings.TrimSpace(s)
}

func (p *Porte) entrer(m message) Reponse {
	n := time.Now()
	p.mu.Lock()
	p.menage(n)
	_, ok := p.defis[m.Defi]
	delete(p.defis, m.Defi)
	p.mu.Unlock()
	if !ok {
		return refus(409, "La page est restée ouverte trop longtemps. Réessaie.")
	}
	a := propre(m.Appareil, 40)
	if a == "" {
		a = "Appareil inconnu"
	}
	c, _ := json.Marshal(map[string]string{"Code": m.Code})
	statut, corps := p.local("POST", "session", "", c)
	if statut != 200 {
		p.consigner(Action{n, a, "Code refusé", true})
		return Reponse{statut, corps}
	}
	s, _ := corps.(map[string]any)["session"].(string)
	id := tirer(16)
	p.mu.Lock()
	if p.visites == nil {
		p.visites = map[string]*visite{}
	}
	for len(p.visites) >= maxVisites { // la plus ancienne laisse sa place
		var k string
		for x, v := range p.visites {
			if k == "" || v.fin.Before(p.visites[k].fin) {
				k = x
			}
		}
		delete(p.visites, k)
	}
	p.visites[id] = &visite{session: s, appareil: a, fin: n.Add(dureeVisit)}
	p.mu.Unlock()
	p.consigner(Action{n, a, "Entrée avec le code", false})
	return Reponse{200, map[string]any{"visite": id}}
}

func (p *Porte) consigner(a Action) {
	if p.Consigner != nil {
		p.Consigner(a)
	}
}

var perdue = refus(401, "Entre le code administrateur pour continuer.")

func (p *Porte) faire(m message) Reponse {
	n := time.Now()
	p.mu.Lock()
	p.menage(n)
	v := p.visites[m.Visite]
	p.mu.Unlock()
	if v == nil {
		return perdue
	}
	v.mu.Lock() // une demande à la fois par visite, dans l'ordre
	defer v.mu.Unlock()
	if m.Numero <= v.numero {
		return refus(409, "Demande déjà reçue.")
	}
	v.numero = m.Numero
	r, geste := p.geste(v, m)
	if r.Statut == 401 {
		p.mu.Lock()
		delete(p.visites, m.Visite)
		p.mu.Unlock()
		return perdue
	}
	if geste != "" {
		p.mu.Lock()
		v.fin = n.Add(dureeVisit)
		p.mu.Unlock()
		if r.Statut == 200 {
			p.consigner(Action{n, v.appareil, geste, false})
		}
	}
	return r
}

var pourCombien = map[string]string{"1h": "pour 1 heure", "24h": "pour 24 heures", "toujours": "pour toujours"}

// geste exécute une demande de la liste permise. Il rend aussi une phrase pour la liste des actions, "" pour une lecture.
func (p *Porte) geste(v *visite, m message) (Reponse, string) {
	var c struct{ Adresse, Nom, Modele, Duree, ID, Chemin string }
	_ = json.Unmarshal(m.Corps, &c)
	json_ := func(x any) []byte { b, _ := json.Marshal(x); return b }
	duree, connue := pourCombien[c.Duree]
	switch m.Geste {
	case "voir":
		return p.voir(v.session), ""
	case "quitter":
		p.local("DELETE", "session", v.session, nil)
		return perdue, ""
	case "ouvrir":
		if !connue {
			return refus(400, "Choisis une durée."), ""
		}
		if c.Modele != "" {
			s, r := p.local("POST", "sites", v.session, json_(map[string]any{"modele": c.Modele, "duree": c.Duree}))
			nom, _ := r.(map[string]any)["nom"].(string)
			return Reponse{s, garder(r, "nom", "fin", "erreur")}, fmt.Sprintf("Ouvert %s : %s", duree, propre(nom, 80))
		}
		s, r := p.local("GET", "portee?hote="+url.QueryEscape(sansChemin(c.Adresse)), v.session, nil)
		if s != 200 {
			return Reponse{s, r}, ""
		}
		x := r.(map[string]any)
		nom, _ := x["nom"].(string)
		regle := nom
		if e, _ := x["entier"].(bool); !e {
			regle = "=" + nom
		}
		s, r = p.local("POST", "sites", v.session, json_(map[string]any{"nom": nom, "domaines": []string{regle}, "duree": c.Duree}))
		g := garder(r, "nom", "fin", "erreur")
		if e, _ := g["erreur"].(string); e != "" {
			g["erreur"] = strings.TrimPrefix(e, "=") // « = » veut dire « cette adresse seule » : une notation interne
		}
		return Reponse{s, g}, fmt.Sprintf("Ouvert %s : %s", duree, nom)
	case "fermer":
		nom := "un site"
		if s, r := p.local("GET", "etat", v.session, nil); s == 200 {
			for _, x := range liste(r.(map[string]any)["sites"]) {
				if x["id"] == c.ID {
					nom, _ = x["nom"].(string)
				}
			}
		}
		s, r := p.local("DELETE", "sites/"+url.PathEscape(c.ID), v.session, nil)
		return Reponse{s, r}, "Fermé : " + propre(nom, 80)
	case "programme":
		x := map[string]any{"chemin": c.Chemin}
		if c.Duree == "" {
			x["fermer"] = true
		} else {
			x["duree"] = c.Duree
		}
		s, r := p.local("POST", "programmes", v.session, json_(x))
		quoi := "Programme coupé : "
		if c.Duree != "" {
			quoi = fmt.Sprintf("Programme libéré %s : ", duree)
		}
		return Reponse{s, r}, quoi + propre(c.Chemin[strings.LastIndexAny(c.Chemin, `\/`)+1:], 80)
	}
	return refus(400, "Ce geste ne se fait que sur l'ordinateur."), ""
}

// sansChemin accepte une adresse collée en entier.
func sansChemin(s string) string {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			return u.Hostname()
		}
	}
	s, _, _ = strings.Cut(s, "/")
	return s
}

func liste(x any) []map[string]any {
	l, _ := x.([]any)
	r := make([]map[string]any, 0, len(l))
	for _, y := range l {
		if m, ok := y.(map[string]any); ok {
			r = append(r, m)
		}
	}
	return r
}

func garder(x any, champs ...string) map[string]any {
	m, _ := x.(map[string]any)
	r := map[string]any{}
	for _, c := range champs {
		if v, ok := m[c]; ok && v != nil && v != "" {
			r[c] = v
		}
	}
	return r
}

// voir rend en une fois tout ce que la page montre, et rien de plus.
func (p *Porte) voir(session string) Reponse {
	s, e := p.local("GET", "etat", session, nil)
	if s != 200 {
		return Reponse{s, e}
	}
	etat := e.(map[string]any)
	if ok, _ := etat["session"].(bool); !ok {
		return perdue
	}
	r := garder(etat, "version", "actif", "clos", "pause_fin", "maintenant")
	r["ordinateur"] = p.Nom
	sites, modeles := []any{}, []any{}
	for _, x := range liste(etat["sites"]) {
		sites = append(sites, garder(x, "id", "nom", "modele", "fin"))
	}
	// Seulement ceux du profil en service : les outils de travail ne se proposent pas dans Limoud.
	permis := map[any]bool{}
	for _, x := range liste(etat["profils"]) {
		if x["id"] == etat["profil"] {
			l, _ := x["modeles"].([]any)
			for _, id := range l {
				permis[id] = true
			}
		}
	}
	for _, x := range liste(etat["modeles"]) {
		if permis[x["id"]] {
			modeles = append(modeles, garder(x, "id", "nom"))
		}
	}
	r["sites"], r["modeles"] = sites, modeles
	for _, q := range []string{"journal", "programmes"} {
		s, x := p.local("GET", q, session, nil)
		if s != 200 {
			return Reponse{s, x}
		}
		l := []any{}
		for _, y := range liste(x) {
			if m, _ := y["masque"].(bool); m || len(l) >= maxJournal {
				continue
			}
			l = append(l, garder(y, "hote", "domaine", "genre", "fois", "derniere", "pendant", "ouvert", "large", "chemin", "nom", "en_cours", "fin"))
		}
		r[q] = l
	}
	return Reponse{200, r}
}

// local appelle l'interface de cet ordinateur, sans passer par le réseau.
func (p *Porte) local(methode, chemin, session string, corps []byte) (int, any) {
	q, err := http.NewRequest(methode, "http://127.0.0.1/api/"+chemin, io.NopCloser(bytes.NewReader(corps)))
	if err != nil {
		return 400, map[string]any{"erreur": "Demande illisible."}
	}
	q.Header.Set("X-Filtre-Web", "1")
	q.Header.Set("X-Filtre-Session", session)
	w := &memoire{h: http.Header{}, code: 200}
	p.Interface.ServeHTTP(w, q)
	var x any
	if json.Unmarshal(w.b.Bytes(), &x) != nil || x == nil {
		x = map[string]any{}
	}
	return w.code, x
}

type memoire struct {
	h    http.Header
	b    bytes.Buffer
	code int
}

func (m *memoire) Header() http.Header         { return m.h }
func (m *memoire) Write(b []byte) (int, error) { return m.b.Write(b) }
func (m *memoire) WriteHeader(c int)           { m.code = c }
