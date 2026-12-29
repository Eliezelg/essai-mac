// Package panneau est l'interface : une page servie sur cet ordinateur seulement, et les actions derrière ses boutons.
package panneau

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"filtreweb/internal/alerte"
	"filtreweb/internal/coffre"
	"filtreweb/internal/distance"
	"filtreweb/internal/etat"
	"filtreweb/internal/garde"
	"filtreweb/internal/journal"
	"filtreweb/internal/regles"

	"rsc.io/qr"
)

//go:embed page
var page embed.FS

const inactivite = 10 * time.Minute

// Panneau sert l'interface.
type Panneau struct {
	Moteur  *etat.Moteur
	Journal *journal.Journal
	Version string
	// JetonInstall rend l'empreinte du jeton déposé avec l'accord d'un administrateur, "" s'il n'y en a pas.
	JetonInstall func() string
	// Apres est appelé après tout changement qui peut refermer une adresse.
	Apres func()
	// Activer met la protection en place après l'installation.
	Activer func()
	// Verifier fait le point sans rien changer.
	Verifier func() []garde.Point
	// Boite reçoit les signaux destinés à la personne prévenue.
	Boite *alerte.Boite
	// Envoyer envoie tout de suite les signaux en attente, et rend l'erreur s'ils ne partent pas.
	Envoyer func() error
	// Contact rend la date du dernier échange réussi avec l'avertisseur.
	Contact func() time.Time
	// Coupes rend les programmes privés d'internet, Appliquer met en place un changement les concernant.
	Coupes    func() ([]garde.Coupe, error)
	Appliquer func()
	// Distance donne l'accès par internet. Facultatif.
	Distance *distance.Service
	// Desinstaller retire tout.
	Desinstaller func() error

	demande *alerte.Lien // personne à qui un code vient d'être envoyé
	Verrou  coffre.Verrou
	mu      sync.Mutex
	jetons  map[string]time.Time
}

type erreur struct {
	Code    int    `json:"-"`
	Message string `json:"erreur"`
	Attente int    `json:"attente,omitempty"` // secondes
	Quoi    string `json:"quoi,omitempty"`
}

func (e *erreur) Error() string { return e.Message }

var errSession = &erreur{Code: http.StatusUnauthorized, Message: "Entre le code administrateur pour continuer.", Quoi: "session"}

func faute(m string) error { return &erreur{Code: http.StatusBadRequest, Message: m} }

// Gestionnaire rend le gestionnaire HTTP complet.
func (p *Panneau) Gestionnaire() http.Handler {
	racine, _ := fs.Sub(page, "page")
	fichiers := http.FileServerFS(racine)
	api := http.NewServeMux()
	route := func(motif string, session bool, f func(*http.Request) (any, error)) {
		api.HandleFunc(motif, func(w http.ResponseWriter, q *http.Request) {
			var r any
			var err error
			// Lire ne prolonge pas la session : la page se rafraîchit seule, elle ne se verrouillerait jamais.
			if session && !p.sessionValide(q, q.Method != http.MethodGet) {
				err = errSession
			} else {
				r, err = f(q)
			}
			repondre(w, r, err)
		})
	}
	route("GET /api/etat", false, p.etat)
	route("GET /api/journal", true, p.lireJournal)
	route("GET /api/programmes", true, p.lireProgrammes)
	route("POST /api/programmes", true, p.reglerProgramme)
	route("POST /api/demande", false, func(q *http.Request) (any, error) { // la fenêtre a vu ce site à l'écran
		var d struct{ Hote string }
		err := lire(q, &d)
		p.Journal.Demande(regles.NormaliserHote(d.Hote))
		return nil, err
	})
	route("GET /api/portee", false, p.portee)
	route("POST /api/autoriser", false, p.autoriser) // le code est dans la demande
	route("GET /api/evenements", false, p.evenements)
	route("GET /api/verification", false, func(q *http.Request) (any, error) {
		return p.Verifier(), nil
	})
	route("POST /api/installation", false, p.installer)
	route("POST /api/session", false, p.ouvrirSession)
	route("DELETE /api/session", false, p.fermerSession)
	route("POST /api/oubli", false, p.oubli)
	route("POST /api/activer", true, p.activer)
	route("POST /api/sites", true, p.ajouterSite)
	route("PUT /api/sites/{id}", true, p.modifierSite)
	route("DELETE /api/sites/{id}", true, p.retirerSite)
	route("DELETE /api/journal", true, func(*http.Request) (any, error) { p.Journal.Vider(); return nil, p.Journal.Enregistrer() })
	route("POST /api/profil", true, p.changerProfil)
	route("POST /api/masques", true, p.masquer)
	route("POST /api/pause", true, p.pause)
	route("DELETE /api/pause", false, p.finPause) // refermer est toujours permis
	route("POST /api/apprentissage", true, p.apprendre)
	route("DELETE /api/apprentissage", false, p.finApprentissage)
	route("POST /api/apprentissage/garder", true, p.garder)
	route("POST /api/code", true, p.changerCode)
	route("POST /api/secours", true, p.nouveauSecours)
	route("POST /api/alerte/demande", true, p.demanderAccord)
	route("POST /api/alerte/confirmation", true, p.confirmerAccord)
	route("POST /api/alerte/essai", true, p.essayerAlerte)
	route("DELETE /api/alerte", true, p.neplusPrevenir)
	route("GET /api/distance", true, p.lienDistance)
	route("POST /api/distance", true, p.activerDistance)
	route("DELETE /api/distance", true, p.couperDistance)
	route("POST /api/desinstallation", true, p.desinstaller)

	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
		// Un site web ne doit pas pouvoir parler au filtre en faisant pointer son nom vers cet ordinateur.
		if !hoteLocal(q.Host) {
			http.Error(w, "Adresse refusée.", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(q.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			// Cet en-tête ne peut pas être envoyé depuis un autre site sans une permission que nous ne donnons jamais.
			if q.Header.Get("X-Filtre-Web") != "1" {
				http.Error(w, "Demande refusée.", http.StatusForbidden)
				return
			}
			q.Body = http.MaxBytesReader(w, q.Body, 128<<10)
			api.ServeHTTP(w, q)
			return
		}
		h.Set("Cache-Control", "no-cache")
		fichiers.ServeHTTP(w, q)
	})
}

func hoteLocal(h string) bool {
	if n, _, err := net.SplitHostPort(h); err == nil {
		h = n
	}
	return h == "127.0.0.1" || strings.EqualFold(h, "localhost")
}

func repondre(w http.ResponseWriter, r any, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil {
		var e *erreur
		if !errors.As(err, &e) {
			e = &erreur{Code: http.StatusBadRequest, Message: err.Error()}
		}
		w.WriteHeader(e.Code)
		_ = json.NewEncoder(w).Encode(e)
		return
	}
	if r == nil {
		r = map[string]bool{"ok": true}
	}
	_ = json.NewEncoder(w).Encode(r)
}

func lire(q *http.Request, v any) error {
	d := json.NewDecoder(q.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return faute("Demande illisible.")
	}
	return nil
}

// ---- code et session ----

func (p *Panneau) nouvelleSession() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	j := hex.EncodeToString(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.jetons == nil {
		p.jetons = map[string]time.Time{}
	}
	n := time.Now()
	for k, f := range p.jetons {
		if n.After(f) {
			delete(p.jetons, k)
		}
	}
	p.jetons[j] = n.Add(inactivite)
	return j
}

func (p *Panneau) sessionValide(q *http.Request, prolonger bool) bool {
	j := q.Header.Get("X-Filtre-Session")
	if j == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.jetons[j]
	n := time.Now()
	if !ok || n.After(f) {
		delete(p.jetons, j)
		return false
	}
	if prolonger {
		p.jetons[j] = n.Add(inactivite)
	}
	return true
}

func (p *Panneau) fermerToutesLesSessions() {
	p.mu.Lock()
	p.jetons = nil
	p.mu.Unlock()
}

func (p *Panneau) essayer(f func() bool, message string) error {
	ok, a := p.Verrou.Essayer(f)
	if ok {
		return nil
	}
	e := &erreur{Code: http.StatusForbidden, Message: message, Quoi: "code", Attente: int((a + time.Second - 1) / time.Second)}
	if a > 0 {
		e.Code = http.StatusTooManyRequests
		e.Message = "Trop d'erreurs."
	}
	return e
}

func (p *Panneau) ouvrirSession(q *http.Request) (any, error) {
	var d struct{ Code string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	c := p.Moteur.Lire()
	if c.Code.Vide() {
		return nil, faute("Le filtre n'est pas encore installé.")
	}
	if err := p.essayer(func() bool { return c.Code.Correspond(d.Code) }, "Ce n'est pas le bon code."); err != nil {
		return nil, err
	}
	return map[string]any{"session": p.nouvelleSession()}, nil
}

func (p *Panneau) fermerSession(q *http.Request) (any, error) {
	p.mu.Lock()
	delete(p.jetons, q.Header.Get("X-Filtre-Session"))
	p.mu.Unlock()
	return nil, nil
}

// oubli : le code de secours permet de choisir un nouveau code. Il ne sert qu'une fois, un autre est donné.
func (p *Panneau) oubli(q *http.Request) (any, error) {
	var d struct{ Secours, Nouveau string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	if err := coffre.VerifierForme(d.Nouveau); err != nil {
		return nil, err
	}
	c := p.Moteur.Lire()
	if err := p.essayer(func() bool { return c.Secours.Correspond(coffre.NormaliserSecours(d.Secours)) }, "Ce n'est pas le bon code de secours."); err != nil {
		return nil, err
	}
	s, err := p.poserCodes(d.Nouveau, nil)
	if err != nil {
		return nil, err
	}
	p.fermerToutesLesSessions()
	p.deposer(alerte.CodeOublie)
	return map[string]any{"secours": s, "session": p.nouvelleSession()}, nil
}

func (p *Panneau) deposer(g alerte.Genre) {
	if p.Boite == nil {
		return
	}
	_, _ = p.Boite.Deposer(g)
	if p.Envoyer != nil {
		go p.Envoyer()
	}
}

// poserCodes enregistre un nouveau code (s'il est donné) et un nouveau code de secours.
func (p *Panneau) poserCodes(code string, aussi func(*etat.Config) error) (string, error) {
	var e coffre.Empreinte
	var err error
	if code != "" {
		if e, err = coffre.Proteger(code); err != nil {
			return "", err
		}
	}
	s, err := coffre.NouveauSecours()
	if err != nil {
		return "", err
	}
	es, err := coffre.Proteger(coffre.NormaliserSecours(s))
	if err != nil {
		return "", err
	}
	return s, p.Moteur.Changer(func(c *etat.Config) error {
		if code != "" {
			c.Code = e
		}
		c.Secours = es
		if aussi != nil {
			return aussi(c)
		}
		return nil
	})
}

func (p *Panneau) changerCode(q *http.Request) (any, error) {
	var d struct{ Ancien, Nouveau string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	if err := coffre.VerifierForme(d.Nouveau); err != nil {
		return nil, err
	}
	c := p.Moteur.Lire()
	if err := p.essayer(func() bool { return c.Code.Correspond(d.Ancien) }, "Ce n'est pas le code actuel."); err != nil {
		return nil, err
	}
	e, err := coffre.Proteger(d.Nouveau)
	if err != nil {
		return nil, err
	}
	if err := p.Moteur.Changer(func(c *etat.Config) error { c.Code = e; return nil }); err != nil {
		return nil, err
	}
	p.fermerToutesLesSessions()
	p.deposer(alerte.CodeChange)
	return map[string]any{"session": p.nouvelleSession()}, nil
}

func (p *Panneau) nouveauSecours(*http.Request) (any, error) {
	s, err := p.poserCodes("", nil)
	return map[string]any{"secours": s}, err
}

// ---- installation ----

// EmpreinteJeton rend ce qui est déposé sur le disque : le jeton lui-même n'y figure pas.
func EmpreinteJeton(j string) string {
	s := sha256.Sum256([]byte(j))
	return hex.EncodeToString(s[:])
}

func (p *Panneau) installer(q *http.Request) (any, error) {
	var d struct {
		Jeton, Code string
		Profil      string
		Modeles     []string
		Sites       []string
	}
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	if !p.Moteur.Lire().Code.Vide() {
		return nil, faute("Le filtre est déjà installé. Utilise le code administrateur.")
	}
	attendu := p.JetonInstall()
	if attendu == "" || subtle.ConstantTimeCompare([]byte(attendu), []byte(EmpreinteJeton(d.Jeton))) != 1 {
		return nil, &erreur{Code: http.StatusForbidden, Message: "Ouvre Filtre web depuis le bureau pour choisir le code : cette page ne vient pas de lui.", Quoi: "jeton"}
	}
	if err := coffre.VerifierForme(d.Code); err != nil {
		return nil, err
	}
	profil, ok := regles.ProfilParID(d.Profil)
	if !ok {
		return nil, faute("Profil inconnu.")
	}
	n := time.Now()
	sites, err := etat.SitesDe(d.Modeles, n)
	if err != nil {
		return nil, err
	}
	for _, s := range d.Sites {
		if strings.TrimSpace(s) == "" {
			continue
		}
		r, err := regles.Lire(s)
		if err != nil {
			return nil, fmt.Errorf("%s : %w", strings.TrimSpace(s), err)
		}
		sites = append(sites, etat.Autorisation{ID: etat.NouvelID(), Nom: strings.TrimPrefix(r, "="), Domaines: []string{r}, Ajoute: n})
	}
	s, err := p.poserCodes(d.Code, func(c *etat.Config) error { c.Profil, c.Sites = profil.ID, sites; return nil })
	if err != nil {
		return nil, err
	}
	return map[string]any{"secours": s, "session": p.nouvelleSession()}, nil
}

func (p *Panneau) activer(*http.Request) (any, error) {
	if err := p.Moteur.Changer(func(c *etat.Config) error { c.Actif = true; return nil }); err != nil {
		return nil, err
	}
	if p.Activer != nil {
		p.Activer()
	}
	p.apres()
	return nil, nil
}

func (p *Panneau) apres() {
	if p.Apres != nil {
		p.Apres()
	}
}

// ---- lecture ----

func (p *Panneau) etat(q *http.Request) (any, error) {
	p.Moteur.Menage()
	c := p.Moteur.Lire()
	session := p.sessionValide(q, false)
	if c.Sites == nil {
		c.Sites = []etat.Autorisation{}
	}
	profil, _ := regles.ProfilParID(c.Profil)
	r := map[string]any{
		"profil": profil.ID, "profils": regles.Profils(),
		"version": p.Version, "installe": !c.Code.Vide(), "actif": c.Actif, "session": session, "sites": c.Sites,
		"modeles": regles.Modeles, "pause_fin": c.PauseFin, "attente": int(p.Verrou.Attente().Seconds()),
		"maintenant": time.Now(),
	}
	if p.Moteur.Clos() {
		r["clos"] = true
	}
	r["alerte"] = p.etatAlerte(c, session)
	r["distance"] = p.etatDistance(c, session)
	if nom, fin, rel, ok := p.Moteur.Apprentissage(); ok {
		n := len(rel)
		if rel == nil || !session { // les adresses visitées ne se lisent qu'avec le code
			rel = []etat.Releve{}
		}
		r["apprentissage"] = map[string]any{"nom": nom, "fin": fin, "en_cours": time.Now().Before(fin), "releves": rel, "combien": n}
	}
	return r, nil
}

func (p *Panneau) lireJournal(*http.Request) (any, error) {
	c := p.Moteur.Lire()
	type ligne struct {
		journal.Ligne
		Masque bool   `json:"masque"`
		Ouvert bool   `json:"ouvert"`
		Large  bool   `json:"large,omitempty"`
		Regle  string `json:"regle"` // ce que les boutons rapides ouvrent
	}
	r := []ligne{}
	for _, l := range p.Journal.Lignes() {
		d := p.Moteur.Decider(l.Hote)
		_, regle := regles.Portee(l.Hote)
		r = append(r, ligne{l, slices.Contains(c.Masques, l.Hote), d.Ouvert && (d.Raison == etat.ParSite || d.Raison == etat.ParEntretien), regles.EstLarge(l.Domaine), regle})
	}
	return r, nil
}

func (p *Panneau) evenements(q *http.Request) (any, error) {
	n, _ := strconv.ParseInt(q.URL.Query().Get("depuis"), 10, 64)
	if a, _ := strconv.Atoi(q.URL.Query().Get("attendre")); a > 0 {
		ctx, fin := context.WithTimeout(q.Context(), time.Duration(min(a, 25))*time.Second)
		p.Journal.Attendre(ctx, n)
		fin()
	}
	c := p.Moteur.Lire()
	e, dernier := p.Journal.Depuis(n)
	e = slices.DeleteFunc(e, func(x journal.Evenement) bool { return slices.Contains(c.Masques, x.Hote) })
	if e == nil {
		e = []journal.Evenement{}
	}
	return map[string]any{"evenements": e, "dernier": dernier, "actif": c.Actif, "installe": !c.Code.Vide()}, nil
}

// ---- sites ----

func duree(d string) (*time.Time, error) {
	n := time.Now()
	var f time.Time
	switch d {
	case "toujours":
		return nil, nil
	case "15min":
		f = n.Add(15 * time.Minute)
	case "1h":
		f = n.Add(time.Hour)
	case "24h":
		f = n.Add(24 * time.Hour)
	case "jour":
		a, m, j := n.Date()
		f = time.Date(a, m, j+1, 0, 0, 0, 0, n.Location())
	default:
		return nil, faute("Choisis une durée.")
	}
	return &f, nil
}

func (p *Panneau) ajouterSite(q *http.Request) (any, error) {
	var d struct {
		Nom, Modele, Duree string
		Domaines           []string
	}
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	fin, err := duree(d.Duree)
	if err != nil {
		return nil, err
	}
	var exclusions []string
	if d.Modele != "" {
		m, ok := regles.ModeleParID(d.Modele)
		if !ok {
			return nil, faute("Modèle inconnu.")
		}
		d.Nom, d.Domaines, exclusions = m.Nom, m.Domaines, m.Exclusions
	}
	a, err := p.Moteur.Autoriser(d.Nom, d.Domaines, exclusions, d.Modele, fin)
	if err != nil {
		return nil, err
	}
	p.apres()
	return a, nil
}

// portee dit ce qu'une autorisation d'un seul geste ouvrirait.
func (p *Panneau) portee(q *http.Request) (any, error) {
	h := regles.NormaliserHote(q.URL.Query().Get("hote"))
	if h == "" {
		return nil, regles.ErrInvalide
	}
	nom, regle := regles.Portee(h)
	return map[string]any{"hote": h, "nom": nom, "entier": !strings.HasPrefix(regle, "="), "ouvert": p.Moteur.Decider(h).Ouvert}, nil
}

// autoriser ouvre un site bloqué en un geste, avec le code donné à chaque fois. C'est ce que fait la fenêtre qui
// s'affiche quand un site est bloqué. Aucune session n'est ouverte : la fenêtre refermée, tout redemande le code.
func (p *Panneau) autoriser(q *http.Request) (any, error) {
	var d struct{ Code, Hote, Duree string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	h := regles.NormaliserHote(d.Hote)
	if h == "" {
		return nil, regles.ErrInvalide
	}
	if d.Duree != "1h" && d.Duree != "24h" && d.Duree != "toujours" {
		return nil, faute("Choisis une durée.")
	}
	c := p.Moteur.Lire()
	if c.Code.Vide() {
		return nil, faute("Ouvre d'abord Filtre web depuis le bureau pour choisir un code.")
	}
	if err := p.essayer(func() bool { return c.Code.Correspond(d.Code) }, "Ce n'est pas le bon code."); err != nil {
		return nil, err
	}
	fin, err := duree(d.Duree) // après la vérification du code, qui prend du temps
	if err != nil {
		return nil, err
	}
	nom, regle := regles.Portee(h)
	if _, err := p.Moteur.Autoriser(nom, []string{regle}, nil, "", fin); err != nil {
		return nil, err
	}
	p.apres()
	return map[string]any{"nom": nom, "fin": fin}, nil
}

// ---- programmes coupés d'internet ----

func (p *Panneau) lireProgrammes(*http.Request) (any, error) {
	type ligne struct {
		garde.Coupe
		Ouvert bool       `json:"ouvert"`
		Fin    *time.Time `json:"fin,omitempty"`
	}
	r := []ligne{}
	if p.Coupes == nil {
		return r, nil
	}
	p.Moteur.Menage()
	permis := p.Moteur.Lire().Programmes
	for _, x := range permis {
		r = append(r, ligne{garde.Coupe{Chemin: x.Chemin, Nom: garde.NomAffiche(x.Chemin)}, true, x.Fin})
	}
	l, err := p.Coupes()
	if err != nil {
		return nil, errors.New("Les règles du pare-feu n'ont pas pu être relues.")
	}
	for _, x := range l {
		if !slices.ContainsFunc(permis, func(y etat.Programme) bool { return strings.EqualFold(x.Chemin, y.Chemin) }) {
			r = append(r, ligne{x, false, nil})
		}
	}
	return r, nil
}

func (p *Panneau) reglerProgramme(q *http.Request) (any, error) {
	var d struct {
		Chemin, Duree string
		Fermer        bool
	}
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	d.Chemin = strings.TrimSpace(d.Chemin)
	if d.Chemin == "" || len(d.Chemin) > 1000 || strings.ContainsAny(d.Chemin, "\"\r\n") {
		return nil, faute("Programme inconnu.")
	}
	var fin *time.Time
	if !d.Fermer {
		if garde.PrisEnCharge(d.Chemin) {
			return nil, faute("Ce navigateur passe par le filtre : ouvre plutôt les sites un par un.")
		}
		l, err := p.Coupes()
		if err != nil || !slices.ContainsFunc(l, func(x garde.Coupe) bool { return strings.EqualFold(x.Chemin, d.Chemin) }) {
			return nil, faute("Ce programme n'est pas dans la liste des programmes coupés.")
		}
		if fin, err = duree(d.Duree); err != nil {
			return nil, err
		}
	}
	if err := p.Moteur.PermettreProgramme(d.Chemin, !d.Fermer, fin); err != nil {
		return nil, err
	}
	if p.Appliquer != nil {
		p.Appliquer()
	}
	return nil, nil
}

func (p *Panneau) modifierSite(q *http.Request) (any, error) {
	var d struct {
		Nom      string
		Domaines []string
	}
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	err := p.Moteur.ModifierSite(q.PathValue("id"), d.Nom, d.Domaines)
	p.apres()
	return nil, err
}

func (p *Panneau) retirerSite(q *http.Request) (any, error) {
	err := p.Moteur.RetirerSite(q.PathValue("id"))
	p.apres()
	return nil, err
}

func (p *Panneau) changerProfil(q *http.Request) (any, error) {
	var d struct{ Profil string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	if d.Profil == "" {
		return nil, faute("Choisis un profil.")
	}
	err := p.Moteur.ChangerProfil(d.Profil)
	p.apres()
	return nil, err
}

func (p *Panneau) masquer(q *http.Request) (any, error) {
	var d struct {
		Hote   string
		Masque bool
	}
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	h := regles.NormaliserHote(d.Hote)
	if h == "" {
		return nil, regles.ErrInvalide
	}
	return nil, p.Moteur.Changer(func(c *etat.Config) error {
		c.Masques = slices.DeleteFunc(c.Masques, func(x string) bool { return x == h })
		if d.Masque {
			if len(c.Masques) >= 1000 {
				c.Masques = c.Masques[1:]
			}
			c.Masques = append(c.Masques, h)
		}
		return nil
	})
}

// ---- pause et apprentissage ----

func (p *Panneau) pause(q *http.Request) (any, error) {
	var d struct{ Minutes int }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	if d.Minutes < 1 || d.Minutes > 24*60 {
		return nil, faute("Choisis une durée entre une minute et un jour.")
	}
	f := time.Now().Add(time.Duration(d.Minutes) * time.Minute)
	return nil, p.Moteur.Changer(func(c *etat.Config) error { c.PauseFin = &f; return nil })
}

func (p *Panneau) finPause(*http.Request) (any, error) {
	if p.Moteur.Lire().PauseFin == nil {
		return nil, nil
	}
	err := p.Moteur.Changer(func(c *etat.Config) error { c.PauseFin = nil; return nil })
	p.apres()
	return nil, err
}

func (p *Panneau) apprendre(q *http.Request) (any, error) {
	var d struct {
		Nom     string
		Minutes int
	}
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	if d.Minutes < 1 || d.Minutes > 30 {
		return nil, faute("Choisis une durée entre 1 et 30 minutes.")
	}
	p.Moteur.CommencerApprentissage(d.Nom, time.Duration(d.Minutes)*time.Minute)
	return nil, nil
}

func (p *Panneau) finApprentissage(q *http.Request) (any, error) {
	oublier := q.URL.Query().Get("oublier") == "1"
	if oublier && !p.sessionValide(q, true) {
		return nil, errSession
	}
	p.Moteur.ArreterApprentissage(oublier)
	p.apres()
	return nil, nil
}

func (p *Panneau) garder(q *http.Request) (any, error) {
	var d struct {
		Nom      string
		Domaines []string
	}
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	a, err := p.Moteur.Autoriser(d.Nom, d.Domaines, nil, "", nil)
	if err != nil {
		return nil, err
	}
	p.Moteur.ArreterApprentissage(true)
	p.apres()
	return a, nil
}

func (p *Panneau) desinstaller(q *http.Request) (any, error) {
	var d struct{ Code string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	c := p.Moteur.Lire()
	if err := p.essayer(func() bool { return c.Code.Correspond(d.Code) }, "Ce n'est pas le bon code."); err != nil {
		return nil, err
	}
	if p.Distance != nil && c.Distance != nil {
		ctx, fin := context.WithTimeout(q.Context(), 5*time.Second)
		_ = distance.Retirer(ctx, *c.Distance)
		fin()
	}
	return nil, p.Desinstaller()
}

// ---- accès par internet ----

func (p *Panneau) etatDistance(c etat.Config, session bool) any {
	r := map[string]any{"possible": p.Distance != nil, "actif": c.Distance != nil, "pret": distance.ServeurParDefaut != "", "actions": []distance.Action{}}
	if p.Distance == nil {
		return r
	}
	if c.Distance != nil {
		e := p.Distance.Etat()
		r["depuis"], r["panne"], r["relie"] = c.Distance.Depuis, e.Panne, time.Since(e.Contact) < time.Minute
	}
	if session {
		r["actions"] = p.Distance.Actions()
	}
	return r
}

// lienDistance rend le lien à ouvrir sur le téléphone, et le carré à scanner.
func (p *Panneau) lienDistance(*http.Request) (any, error) {
	l := p.Moteur.Lire().Distance
	if l == nil {
		return nil, faute("L'accès par internet n'est pas en place.")
	}
	a := l.Adresse()
	c, err := qr.Encode(a, qr.M)
	if err != nil {
		return nil, err
	}
	var d strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Black(x, y) {
				fmt.Fprintf(&d, "M%d %dh1v1h-1z", x+4, y+4)
			}
		}
	}
	return map[string]any{"lien": a, "trace": d.String(), "taille": c.Size + 8}, nil
}

// activerDistance met l'accès en place, ou change le lien : l'ancien ne marche plus.
func (p *Panneau) activerDistance(q *http.Request) (any, error) {
	var d struct{ Adresse string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	if p.Distance == nil {
		return nil, faute("L'accès par internet n'existe pas dans cette version.")
	}
	serveur, cle := distance.ServeurParDefaut, distance.CleParDefaut
	if strings.TrimSpace(d.Adresse) != "" || serveur == "" {
		var err error
		if serveur, cle, err = distance.LireServeur(d.Adresse); err != nil {
			return nil, err
		}
	}
	ctx, fin := context.WithTimeout(q.Context(), 20*time.Second)
	defer fin()
	return nil, p.Distance.Activer(ctx, serveur, cle)
}

func (p *Panneau) couperDistance(q *http.Request) (any, error) {
	if p.Distance == nil {
		return nil, nil
	}
	ctx, fin := context.WithTimeout(q.Context(), 10*time.Second)
	defer fin()
	return nil, p.Distance.Couper(ctx)
}

// ---- personne prévenue ----

// masquerAdresse cache l'adresse mail à qui n'a pas donné le code : « a•••@gmail.com ».
func masquerAdresse(a string) string {
	n, d, ok := strings.Cut(a, "@")
	if !ok || n == "" {
		return "•••"
	}
	return string([]rune(n)[:1]) + "•••@" + d
}

func (p *Panneau) etatAlerte(c etat.Config, session bool) any {
	voir := func(l *alerte.Lien) map[string]any {
		a := l.Destinataire
		if !session {
			a = masquerAdresse(a)
		}
		return map[string]any{"destinataire": a, "pc": l.PC, "depuis": l.Depuis, "perdu": l.Perdu}
	}
	r := map[string]any{"historique": []alerte.Signal{}}
	if c.Alerte != nil {
		r["personne"] = voir(c.Alerte)
	}
	p.mu.Lock()
	if p.demande != nil {
		r["demande"] = voir(p.demande)
	}
	p.mu.Unlock()
	if p.Boite != nil {
		h := p.Boite.Historique()
		r["historique"] = h[:min(len(h), 10)]
		r["en_attente"] = p.Boite.EnAttente()
	}
	if p.Contact != nil {
		if t := p.Contact(); !t.IsZero() {
			r["contact"] = t
		}
	}
	return r
}

func (p *Panneau) demanderAccord(q *http.Request) (any, error) {
	var d struct{ Relais, Destinataire, PC string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	l := alerte.Lien{Destinataire: strings.ToLower(strings.TrimSpace(d.Destinataire)), PC: strings.TrimSpace(d.PC)}
	var err error
	if l.Relais, l.Cle, err = alerte.LireRelais(d.Relais); err != nil {
		return nil, err
	}
	if l.Destinataire == "" || l.PC == "" {
		return nil, faute("Remplis l'adresse mail et le nom de l'ordinateur.")
	}
	ctx, fin := context.WithTimeout(q.Context(), 20*time.Second)
	defer fin()
	if err := alerte.Demander(ctx, l); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.demande = &l
	p.mu.Unlock()
	return nil, nil
}

func (p *Panneau) confirmerAccord(q *http.Request) (any, error) {
	var d struct{ Code string }
	if err := lire(q, &d); err != nil {
		return nil, err
	}
	p.mu.Lock()
	x := p.demande
	p.mu.Unlock()
	if x == nil {
		return nil, faute("Refais d'abord la demande.")
	}
	l := *x
	ctx, fin := context.WithTimeout(q.Context(), 25*time.Second)
	defer fin()
	var err error
	if l.Jeton, err = alerte.Confirmer(ctx, l, d.Code); err != nil {
		return nil, err
	}
	l.Cle, l.Depuis = "", time.Now()
	ancien := p.Moteur.Lire().Alerte
	if err := p.Moteur.Changer(func(c *etat.Config) error { c.Alerte = &l; return nil }); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.demande = nil
	p.mu.Unlock()
	if ancien != nil && ancien.Jeton != "" && !ancien.Perdu {
		_ = alerte.Arreter(ctx, *ancien) // la personne d'avant sait qu'elle ne sera plus prévenue
	}
	return nil, nil
}

func (p *Panneau) essayerAlerte(*http.Request) (any, error) {
	if p.Moteur.Lire().Alerte == nil {
		return nil, faute("Personne n'est prévenu pour l'instant.")
	}
	if _, err := p.Boite.Deposer(alerte.Essai); err != nil {
		return nil, err
	}
	return nil, p.Envoyer()
}

// neplusPrevenir : la personne doit l'apprendre, donc rien ne change si l'avertisseur ne peut pas la joindre.
func (p *Panneau) neplusPrevenir(q *http.Request) (any, error) {
	l := p.Moteur.Lire().Alerte
	if l == nil {
		return nil, nil
	}
	if !l.Perdu {
		ctx, fin := context.WithTimeout(q.Context(), 20*time.Second)
		defer fin()
		if err := alerte.Arreter(ctx, *l); err != nil && !errors.Is(err, alerte.ErrPlusInscrit) {
			return nil, err
		}
	}
	return nil, p.Moteur.Changer(func(c *etat.Config) error { c.Alerte = nil; return nil })
}
