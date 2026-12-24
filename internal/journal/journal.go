// Package journal tient la liste des adresses bloquées, une ligne par adresse.
package journal

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"filtreweb/internal/regles"
)

const (
	maxLignes    = 2000
	conservation = 30 * 24 * time.Hour
)

// Genre dit ce que l'adresse est probablement. C'est une déduction faite sur le nom seul.
type Genre string

const (
	Site    Genre = "site"    // une adresse qu'on ouvre soi-même
	Element Genre = "element" // une partie de page (images, scripts…)
	Mesure  Genre = "mesure"  // mesure d'audience ou publicité
)

// Les navigateurs appellent ces adresses d'eux-mêmes, à chaque démarrage : elles ne sont pas annoncées. Si la personne
// en ouvre une, Demande la range parmi les sites.
var appelsDuNavigateur = []string{"www.google.com", "www.gstatic.com", "gstatic.com", "www.bing.com", "www.msn.com", "assets.msn.com", "www.googleapis.com", "googleapis.com"}

// GenreDe classe une adresse.
func GenreDe(hote string) Genre {
	if regles.EstMesure(hote) {
		return Mesure
	}
	if slices.Contains(appelsDuNavigateur, hote) {
		return Element
	}
	d := regles.DomaineEntier(hote)
	if hote == d || hote == "www."+d || hote == "m."+d {
		return Site
	}
	return Element
}

// Ligne du journal.
type Ligne struct {
	Hote        string    `json:"hote"`
	Domaine     string    `json:"domaine"`
	Genre       Genre     `json:"genre"`
	Fois        int       `json:"fois"`
	Premiere    time.Time `json:"premiere"`
	Derniere    time.Time `json:"derniere"`
	Navigateurs []string  `json:"navigateurs"`
	Pendant     string    `json:"pendant,omitempty"` // site ouvert qui était actif juste avant
}

// Evenement est un blocage récent, pour l'avertissement près de l'horloge.
type Evenement struct {
	Numero     int64  `json:"numero"`
	Hote       string `json:"hote"`
	Genre      Genre  `json:"genre"`
	Navigateur string `json:"navigateur,omitempty"`
	Pendant    bool   `json:"pendant,omitempty"` // un site ouvert était en cours de chargement ou d'usage
	quand      time.Time
}

// Journal en mémoire, enregistré de temps en temps.
type Journal struct {
	mu         sync.Mutex
	fichier    string
	lignes     map[string]*Ligne
	recents    []Evenement
	numero     int64
	modifie    bool
	arrivee    chan struct{} // fermé et remplacé à chaque blocage
	Maintenant func() time.Time
}

// Ouvrir relit le journal enregistré. Un fichier absent ou abîmé donne un journal vide.
func Ouvrir(fichier string) *Journal {
	j := &Journal{fichier: fichier, lignes: map[string]*Ligne{}, arrivee: make(chan struct{}), Maintenant: time.Now}
	if fichier == "" {
		return j
	}
	b, err := os.ReadFile(fichier)
	if err != nil {
		return j
	}
	var l []*Ligne
	if json.Unmarshal(b, &l) == nil {
		for _, x := range l {
			if x != nil && x.Hote != "" {
				j.lignes[x.Hote] = x
			}
		}
	}
	return j
}

// Noter ajoute un blocage.
func (j *Journal) Noter(hote, navigateur, pendant string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := j.Maintenant()
	l := j.lignes[hote]
	if l == nil {
		if len(j.lignes) >= maxLignes {
			j.oublierLaPlusVieille()
		}
		l = &Ligne{Hote: hote, Domaine: regles.DomaineEntier(hote), Genre: GenreDe(hote), Premiere: n}
		j.lignes[hote] = l
	}
	l.Fois++
	l.Derniere = n
	if pendant != "" {
		l.Pendant = pendant
	}
	if navigateur != "" && !slices.Contains(l.Navigateurs, navigateur) && len(l.Navigateurs) < 8 {
		l.Navigateurs = append(l.Navigateurs, navigateur)
	}
	j.numero++
	j.recents = append(j.recents, Evenement{j.numero, hote, l.Genre, navigateur, pendant != "", n})
	if len(j.recents) > 200 {
		j.recents = slices.Clone(j.recents[len(j.recents)-100:])
	}
	j.modifie = true
	close(j.arrivee)
	j.arrivee = make(chan struct{})
}

// Demande note qu'une personne a voulu ouvrir cette adresse elle-même : ce n'est pas un morceau de page.
func (j *Journal) Demande(hote string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if l := j.lignes[hote]; l != nil && l.Genre != Site {
		l.Genre, j.modifie = Site, true
	}
}

// Attendre rend la main au prochain blocage après ce numéro, ou à la fin de ctx.
func (j *Journal) Attendre(ctx context.Context, n int64) {
	j.mu.Lock()
	c, deja := j.arrivee, n != j.numero
	j.mu.Unlock()
	if deja {
		return
	}
	select {
	case <-c:
	case <-ctx.Done():
	}
}

func (j *Journal) oublierLaPlusVieille() {
	var v *Ligne
	for _, l := range j.lignes {
		if v == nil || l.Derniere.Before(v.Derniere) {
			v = l
		}
	}
	if v != nil {
		delete(j.lignes, v.Hote)
	}
}

// Lignes rend une copie, la plus récente d'abord.
func (j *Journal) Lignes() []Ligne {
	j.mu.Lock()
	defer j.mu.Unlock()
	r := make([]Ligne, 0, len(j.lignes))
	for _, l := range j.lignes {
		c := *l
		c.Navigateurs = slices.Clone(l.Navigateurs)
		r = append(r, c)
	}
	slices.SortFunc(r, func(a, b Ligne) int {
		if c := b.Derniere.Compare(a.Derniere); c != 0 {
			return c
		}
		return strings.Compare(a.Hote, b.Hote)
	})
	return r
}

// Depuis rend les événements de la dernière minute après ce numéro, et le dernier numéro. Tout programme de l'ordinateur
// peut les demander : le passé, lui, n'est lisible qu'avec le code. Un numéro inconnu (service relancé) repart de zéro.
func (j *Journal) Depuis(n int64) ([]Evenement, int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if n > j.numero {
		n = 0
	}
	var r []Evenement
	for _, e := range j.recents {
		if e.Numero > n && j.Maintenant().Sub(e.quand) < time.Minute {
			r = append(r, e)
		}
	}
	return r, j.numero
}

// Vider efface tout le journal.
func (j *Journal) Vider() {
	j.mu.Lock()
	j.lignes = map[string]*Ligne{}
	j.recents = nil
	j.modifie = true
	j.mu.Unlock()
}

// Enregistrer écrit le journal s'il a changé, après avoir oublié ce qui a plus de 30 jours.
func (j *Journal) Enregistrer() error {
	if j.fichier == "" {
		return nil
	}
	j.mu.Lock()
	limite := j.Maintenant().Add(-conservation)
	for h, l := range j.lignes {
		if l.Derniere.Before(limite) {
			delete(j.lignes, h)
			j.modifie = true
		}
	}
	if !j.modifie {
		j.mu.Unlock()
		return nil
	}
	j.modifie = false
	l := make([]*Ligne, 0, len(j.lignes))
	for _, x := range j.lignes {
		l = append(l, x)
	}
	b, err := json.Marshal(l)
	j.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := j.fichier + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, j.fichier)
}
