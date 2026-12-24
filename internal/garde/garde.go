package garde

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// NomRegle est le nom commun à toutes nos règles de pare-feu : il suffit pour les retrouver et les retirer toutes.
const NomRegle = "FiltreWeb"

// Parefeu est ce que la garde demande au pare-feu Windows.
type Parefeu interface {
	// Bloquer interdit à ce programme toute sortie, sauf vers cet ordinateur lui-même.
	Bloquer(programme string) error
	// Debloquer retire nos règles posées sur ce programme.
	Debloquer(programme string) error
	// Bloques rend les programmes qui ont une règle active à notre nom, en minuscules.
	Bloques() (map[string]bool, error)
	ToutRetirer() error
	// Actif dit si le pare-feu Windows est en marche sur tous les profils.
	Actif() bool
}

// Machine rend les programmes de navigation installés et ceux en cours.
type Machine interface {
	Installes() []string
	EnCours() []string
	Infos(programme string) Infos
}

// Garde applique et surveille la protection.
type Garde struct {
	Registre Registre
	Parefeu  Parefeu
	Machine  Machine
	Port     func() int
	// Voulu dit si la protection doit être en place.
	Voulu func() bool
	// LireAvant et GarderAvant relisent et enregistrent les politiques trouvées avant les nôtres.
	LireAvant   func() Avant
	GarderAvant func(Avant) error
	Noter       func(format string, a ...any)
	// EssaiLocal vérifie qu'une règle de pare-feu laisse bien un programme joindre cet ordinateur lui-même. Sur un PC
	// où ce n'est pas le cas, nos règles couperaient les navigateurs du filtre : on s'en passe alors, et on le dit.
	EssaiLocal func() bool
	// Altere est appelé quand un réglage de navigateur ("navigateurs") ou une règle ("parefeu") a été retiré par
	// quelqu'un d'autre. Il ne doit pas bloquer.
	Altere func(quoi string)
	// Permis dit si l'administrateur laisse ce programme sortir librement. Facultatif.
	Permis func(programme string) bool

	mu          sync.Mutex
	sansParefeu bool
	vus         map[string]bool // programme → est un navigateur
	poses       map[string]time.Time
	relues      map[string]bool   // règles vues en place au moins une fois
	refuses     map[string]string // programme → erreur du pare-feu
	liberes     map[string]bool   // programmes que l'administrateur a laissés sortir, à refermer ensuite même s'ils ne tournent pas
	retablies   int
	dernierTour time.Time
}

func (g *Garde) noter(f string, a ...any) {
	if g.Noter != nil {
		g.Noter(f, a...)
	}
}

func cleChemin(p string) string { return strings.ToLower(strings.TrimSpace(p)) }

// Tour vérifie tout et rétablit ce qui manque.
func (g *Garde) Tour() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.Voulu() {
		return
	}
	n, err := PoserPolitiques(g.Registre, g.Port(), g.LireAvant(), g.GarderAvant)
	if err != nil {
		g.noter("politiques : %v", err)
	}
	if n > 0 {
		if !g.dernierTour.IsZero() {
			g.retablies += n
			g.altere("navigateurs")
		}
		g.noter("%d réglage(s) de navigateur écrit(s)", n)
	}
	g.programmes(append(g.Machine.Installes(), g.Machine.EnCours()...), true)
	g.dernierTour = time.Now()
}

// Guetter regarde seulement les programmes en cours : appelé souvent, il doit rester léger.
func (g *Garde) Guetter() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.Voulu() {
		g.programmes(g.Machine.EnCours(), false)
	}
}

func (g *Garde) programmes(liste []string, complet bool) {
	if g.sansParefeu {
		return
	}
	if g.vus == nil {
		g.vus, g.poses, g.refuses, g.relues = map[string]bool{}, map[string]time.Time{}, map[string]string{}, map[string]bool{}
		g.liberes = map[string]bool{}
	}
	var enPlace map[string]bool
	if complet {
		var err error
		if enPlace, err = g.Parefeu.Bloques(); err != nil {
			g.noter("lecture du pare-feu : %v", err)
			enPlace = nil
		}
		// Un programme libéré ou refermé par l'administrateur l'est tout de suite, même s'il ne tourne pas.
		if g.Permis != nil {
			for k := range enPlace {
				if !PrisEnCharge(k) && g.Permis(k) {
					liste = append(liste, k)
				}
			}
			for k := range g.liberes {
				if !g.Permis(k) {
					liste = append(liste, k)
				}
			}
		}
	}
	retiree := false
	for _, p := range liste {
		k := cleChemin(p)
		if k == "" {
			continue
		}
		nav, connu := g.vus[k]
		if !connu {
			nav = EstNavigateur(p, func() Infos { return g.Machine.Infos(p) })
			if len(g.vus) > 5000 {
				g.vus = map[string]bool{}
			}
			g.vus[k] = nav
		}
		if !nav {
			continue
		}
		pose, deja := g.poses[k]
		if g.Permis != nil && !PrisEnCharge(p) && g.Permis(p) {
			if deja || enPlace[k] {
				if err := g.Parefeu.Debloquer(p); err != nil {
					g.noter("pare-feu, %s : %v", p, err)
					continue
				}
				g.noter("accès direct permis par l'administrateur : %s", p)
				delete(g.poses, k)
				delete(g.relues, k)
				delete(g.refuses, k)
				delete(enPlace, k)
				g.liberes[k] = true
			}
			continue
		}
		delete(g.liberes, k)
		switch {
		case enPlace != nil && enPlace[k]:
			if !deja {
				g.poses[k] = time.Now()
			}
			g.relues[k] = true
			continue
		case enPlace != nil && g.relues[k]: // elle était là, elle n'y est plus
			retiree = true
			delete(g.relues, k)
		case deja && enPlace == nil:
			continue
		case deja && time.Since(pose) < 5*time.Minute && enPlace != nil && !enPlace[k] && g.refuses[k] == "":
			// La règle vient d'être posée mais ne se relit pas : ne pas en empiler une à chaque tour.
			continue
		}
		if err := g.Parefeu.Bloquer(p); err != nil {
			g.refuses[k] = err.Error()
			g.poses[k] = time.Now()
			g.noter("pare-feu, %s : %v", p, err)
			continue
		}
		delete(g.refuses, k)
		g.poses[k] = time.Now()
		g.noter("accès direct fermé : %s", p)
	}
	if retiree {
		g.altere("parefeu")
	}
}

func (g *Garde) altere(quoi string) {
	if g.Altere != nil {
		g.Altere(quoi)
	}
}

// Demarrer remet en place ce qui manque puis surveille jusqu'à l'arrêt. Les règles et les réglages déjà là ne sont pas
// retirés, même un instant : pendant l'arrêt du service, ce sont eux qui gardent les navigateurs fermés.
func (g *Garde) Demarrer(ctx context.Context) {
	if g.Voulu() {
		g.reprendre()
	}
	court, long := time.NewTicker(2*time.Second), time.NewTicker(15*time.Second)
	defer court.Stop()
	defer long.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-court.C:
			g.Guetter()
		case <-long.C:
			g.Tour()
		}
	}
}

func (g *Garde) reprendre() {
	if len(g.LireAvant()) > 0 { // la protection avait déjà été posée : qu'en reste-t-il ?
		for _, ok := range PolitiquesEnPlace(g.Registre, g.Port()) {
			if !ok {
				g.altere("navigateurs")
				break
			}
		}
		if b, err := g.Parefeu.Bloques(); err == nil && len(b) == 0 && len(g.Machine.Installes()) > 0 {
			g.altere("parefeu")
		}
	}
	g.essayerLocal()
	g.Tour()
}

func (g *Garde) essayerLocal() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sansParefeu = g.EssaiLocal != nil && !g.EssaiLocal()
	if g.sansParefeu {
		g.noter("le pare-feu de ce PC filtre aussi les connexions locales : règles non posées")
		if err := g.Parefeu.ToutRetirer(); err != nil {
			g.noter("pare-feu : %v", err)
		}
	}
}

// Remettre efface nos règles et les repose : à la mise en route, pas de doublon ni de reste d'une installation passée.
func (g *Garde) Remettre() {
	g.mu.Lock()
	if err := g.Parefeu.ToutRetirer(); err != nil {
		g.noter("pare-feu : %v", err)
	}
	g.vus, g.poses, g.refuses, g.relues = nil, nil, nil, nil
	g.dernierTour = time.Time{}
	g.mu.Unlock()
	g.essayerLocal()
	g.Tour()
}

// Retirer enlève toute la protection et remet les réglages d'avant.
func (g *Garde) Retirer() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.vus, g.poses, g.refuses, g.relues = nil, nil, nil, nil
	return errors.Join(RetirerPolitiques(g.Registre, g.LireAvant()), g.Parefeu.ToutRetirer())
}

// Coupe est un programme de navigation privé d'accès direct à internet, et que le filtre ne prend pas en charge : il n'a
// donc plus internet du tout.
type Coupe struct {
	Chemin  string `json:"chemin"`
	Nom     string `json:"nom"`
	EnCours bool   `json:"en_cours"`
}

// Coupes rend ces programmes, ceux en cours d'abord.
func (g *Garde) Coupes() ([]Coupe, error) {
	b, err := g.Parefeu.Bloques()
	if err != nil {
		return nil, err
	}
	enCours := map[string]bool{}
	for _, p := range g.Machine.EnCours() {
		enCours[cleChemin(p)] = true
	}
	r := []Coupe{}
	for p := range b {
		if PrisEnCharge(p) {
			continue
		}
		nom := strings.TrimSpace(g.Machine.Infos(p).Description)
		if nom == "" {
			nom = NomAffiche(p)
		}
		r = append(r, Coupe{p, nom, enCours[p]})
	}
	slices.SortFunc(r, func(x, y Coupe) int {
		if x.EnCours != y.EnCours {
			if x.EnCours {
				return -1
			}
			return 1
		}
		return strings.Compare(x.Chemin, y.Chemin)
	})
	return r, nil
}

// Point de contrôle montré dans l'interface.
type Point struct {
	Nom    string `json:"nom"`
	Etat   string `json:"etat"` // ok, attention, echec
	Detail string `json:"detail"`
}

// Verifier fait le point sans rien changer.
func (g *Garde) Verifier() []Point {
	var pts []Point
	pol := PolitiquesEnPlace(g.Registre, g.Port())
	var manque []string
	for nav, ok := range pol {
		if !ok {
			manque = append(manque, nav)
		}
	}
	slices.Sort(manque)
	if len(manque) == 0 {
		pts = append(pts, Point{"Navigateurs branchés sur le filtre", "ok", "Chrome, Edge, Brave et Firefox reçoivent le réglage, installés ou non."})
	} else {
		pts = append(pts, Point{"Navigateurs branchés sur le filtre", "echec", "Réglage absent pour " + strings.Join(manque, ", ") + ". Le filtre le remet tout seul dans les 15 secondes."})
	}
	g.mu.Lock()
	sans := g.sansParefeu
	g.mu.Unlock()
	b, err := g.Parefeu.Bloques()
	switch {
	case sans:
		pts = append(pts, Point{"Accès direct fermé par le pare-feu", "attention", "Le pare-feu de ce PC coupe aussi les navigateurs du filtre lui-même, donc les règles n'ont pas été posées. Chrome, Edge, Brave et Firefox restent filtrés, mais un autre navigateur ne l'est pas."})
	case err != nil:
		pts = append(pts, Point{"Accès direct fermé par le pare-feu", "echec", "Les règles du pare-feu n'ont pas pu être relues."})
	case !g.Parefeu.Actif():
		pts = append(pts, Point{"Accès direct fermé par le pare-feu", "attention", "Le pare-feu Windows est éteint, sans doute remplacé par celui d'un antivirus. Chrome, Edge, Brave et Firefox restent filtrés, mais un autre navigateur ne le serait pas."})
	case len(b) == 0:
		pts = append(pts, Point{"Accès direct fermé par le pare-feu", "attention", "Aucun navigateur n'a encore de règle."})
	default:
		var l []string
		for p := range b {
			l = append(l, NomAffiche(p))
		}
		slices.Sort(l)
		pts = append(pts, Point{"Accès direct fermé par le pare-feu", "ok", fmt.Sprintf("Règle posée pour %s.", strings.Join(slices.Compact(l), ", "))})
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.refuses) > 0 {
		var l []string
		for p := range g.refuses {
			l = append(l, NomAffiche(p))
		}
		slices.Sort(l)
		pts = append(pts, Point{"Règles refusées par Windows", "echec", "Windows a refusé la règle pour " + strings.Join(slices.Compact(l), ", ") + "."})
	}
	if g.retablies > 0 {
		pts = append(pts, Point{"Réglages rétablis", "attention", fmt.Sprintf("Des réglages de navigateur ont été modifiés puis remis en place (%d fois depuis le démarrage).", g.retablies)})
	}
	return pts
}
