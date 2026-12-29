// Package etat garde les réglages et répond à la seule question qui compte : cette adresse est-elle ouverte ?
package etat

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"filtreweb/internal/alerte"
	"filtreweb/internal/coffre"
	"filtreweb/internal/distance"
	"filtreweb/internal/journal"
	"filtreweb/internal/regles"
)

// Autorisation est une entrée de la liste des sites ouverts : un nom et les adresses qui vont avec.
type Autorisation struct {
	ID         string     `json:"id"`
	Nom        string     `json:"nom"`
	Modele     string     `json:"modele,omitempty"`
	Domaines   []string   `json:"domaines"`
	Exclusions []string   `json:"exclusions,omitempty"`
	Ajoute     time.Time  `json:"ajoute"`
	Fin        *time.Time `json:"fin,omitempty"` // nil : sans limite
}

func (a Autorisation) active(n time.Time) bool { return a.Fin == nil || n.Before(*a.Fin) }

// Config est ce qui est enregistré sur le disque.
type Config struct {
	Version int              `json:"version"`
	Actif   bool             `json:"actif"` // le filtre a été mis en route après l'installation
	Code    coffre.Empreinte `json:"code"`
	Secours coffre.Empreinte `json:"secours"`
	Sites   []Autorisation   `json:"sites"`
	Masques []string         `json:"masques,omitempty"`
	// Profil en service, vide pour le profil par défaut, et les listes de sites des autres, gardées de côté.
	Profil   string                    `json:"profil,omitempty"`
	Autres   map[string][]Autorisation `json:"autres_profils,omitempty"`
	PauseFin *time.Time                `json:"pause_fin,omitempty"`
	PortUI   int                       `json:"port_interface"`
	PortMand int                       `json:"port_relais"`
	// Politiques trouvées avant la nôtre dans les navigateurs, à remettre au moment de désinstaller.
	Avant map[string]json.RawMessage `json:"politiques_avant,omitempty"`
	// Personne prévenue par mail quand on touche au filtre.
	Alerte *alerte.Lien `json:"alerte,omitempty"`
	// Accès de l'administrateur par internet, nil s'il est coupé.
	Distance *distance.Lien `json:"distance,omitempty"`
	// Programmes pris pour des navigateurs et que l'administrateur laisse sortir sans passer par le filtre.
	Programmes []Programme `json:"programmes,omitempty"`
}

// Programme laissé libre, pour un temps ou pour toujours.
type Programme struct {
	Chemin string     `json:"chemin"`
	Fin    *time.Time `json:"fin,omitempty"`
}

// Temoin se souvient, hors du dossier des réglages, que le filtre a été mis en route et à quoi ressemblent ses bons
// réglages. Il permet de voir qu'ils ont été modifiés ou effacés en dehors du programme.
type Temoin interface {
	// Lire rend les empreintes acceptées (la dernière et la précédente) et si le filtre était en route.
	Lire() (empreintes []string, actif, existe bool)
	Ecrire(empreinte, precedente string, actif bool) error
}

// Apprentissage : pendant quelques minutes tout est ouvert et chaque adresse appelée est relevée, pour ouvrir un site
// avec tout ce dont il a besoin.
type Apprentissage struct {
	Nom     string             `json:"nom"`
	Fin     time.Time          `json:"fin"`
	Releves map[string]*Releve `json:"-"`
}

// Releve est une adresse vue pendant l'apprentissage.
type Releve struct {
	Hote    string        `json:"hote"`
	Domaine string        `json:"domaine"`
	Genre   journal.Genre `json:"genre"`
	Fois    int           `json:"fois"`
	Large   bool          `json:"large,omitempty"`
}

// Raison d'une décision.
type Raison string

const (
	ParSite          Raison = "site"
	ParEntretien     Raison = "entretien"
	ParPause         Raison = "pause"
	ParApprentissage Raison = "apprentissage"
	FiltreArrete     Raison = "arrete"
	Ferme            Raison = "ferme"
)

// Decision sur une adresse.
type Decision struct {
	Ouvert bool
	Raison Raison
	Par    string
}

// Moteur : réglages en mémoire et règles compilées.
type Moteur struct {
	mu         sync.RWMutex
	fichier    string
	copie      string // troisième exemplaire, dans un autre dossier
	temoin     Temoin
	empreinte  string
	cfg        Config
	jeu        *regles.Jeu
	entretien  *regles.Jeu
	prochain   time.Time // première échéance d'une ouverture temporaire
	appr       *Apprentissage
	clos       bool
	altere     bool
	Maintenant func() time.Time

	// Horloge qui ne recule pas : voir SurveillerHorloge.
	Horloge  string               // fichier où la dernière heure vue est gardée, "" pour ne pas la garder
	Ecoule   func() time.Duration // temps écoulé, insensible aux réglages de l'heure
	vuMur    time.Time
	vuEcoule time.Duration
	vuGarde  time.Time
}

var ErrIntrouvable = errors.New("Cette entrée n'existe plus.")

// Ouvrir relit les réglages, sans témoin.
func Ouvrir(fichier string) (*Moteur, error) { return OuvrirAvecTemoin(fichier, "", nil) }

func empreinteDe(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func lireConfig(f string) (c Config, b []byte, err error) {
	if f == "" {
		return c, nil, os.ErrNotExist
	}
	if b, err = os.ReadFile(f); err != nil {
		return c, nil, err
	}
	if err = json.Unmarshal(b, &c); err != nil || c.Version < 1 {
		return c, nil, fmt.Errorf("%s illisible : %w", f, errors.Join(err, errors.New("contenu inattendu")))
	}
	return c, b, nil
}

// OuvrirAvecTemoin relit les réglages : le fichier principal, sinon le troisième exemplaire, sinon la copie de sûreté.
// Seuls des réglages que le témoin reconnaît sont acceptés. Si le filtre était en route et qu'aucun ne convient, il se
// ferme : plus aucun site ne s'ouvre dans les navigateurs, jusqu'à ce qu'un administrateur choisisse un nouveau code.
func OuvrirAvecTemoin(fichier, copie string, t Temoin) (*Moteur, error) {
	m := &Moteur{fichier: fichier, copie: copie, temoin: t, Maintenant: time.Now, entretien: regles.NouveauJeu()}
	debut := time.Now()
	m.Ecoule = func() time.Duration { return time.Since(debut) }
	for _, d := range regles.Entretien {
		m.entretien.Ouvrir(d, "entretien")
	}
	m.cfg = Config{Version: 1, PortUI: 47811, PortMand: 47812}
	var bonnes []string
	var actif, existe bool
	if t != nil {
		bonnes, actif, existe = t.Lire()
	}
	if t != nil && !existe {
		// Témoin absent : première ouverture par cette version, ou témoin effacé. Le troisième exemplaire en tient lieu.
		if c, b, err := lireConfig(copie); err == nil {
			bonnes, actif, existe = []string{empreinteDe(b)}, c.Actif, true
			m.altere = c.Actif
		}
	}
	var premiere error
	trouve := false
	for i, f := range []string{fichier, copie, fichier + ".bak"} {
		if fichier == "" {
			break
		}
		c, b, err := lireConfig(f)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && premiere == nil {
				premiere = err
			}
			continue
		}
		e := empreinteDe(b)
		if existe && !slices.Contains(bonnes, e) {
			continue
		}
		if c.PortUI == 0 {
			c.PortUI = 47811
		}
		if c.PortMand == 0 {
			c.PortMand = 47812
		}
		m.cfg, m.empreinte, trouve = c, e, true
		m.altere = m.altere || i > 0 && existe && actif
		break
	}
	if trouve {
		if premiere != nil && !m.altere {
			premiere = nil
		}
		if t != nil && (m.altere || !existe && m.cfg.Actif) {
			premiere = errors.Join(premiere, m.enregistrer())
		}
	} else if existe && actif {
		m.clos, m.altere = true, true
		m.cfg.Actif = true
	}
	if m.cfg.Actif && m.cfg.Code.Vide() {
		m.clos = true
	}
	m.compiler()
	return m, premiere
}

// Clos dit que le filtre s'est fermé parce que ses réglages ont disparu ou ont été modifiés.
func (m *Moteur) Clos() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.clos
}

// Altere dit que les réglages avaient été modifiés ou effacés en dehors du programme à l'ouverture.
func (m *Moteur) Altere() bool { return m.altere }

// Controler compare le fichier du disque à ce que le programme y a écrit, et le remet s'il a changé.
func (m *Moteur) Controler() (altere bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fichier == "" || m.clos || !m.cfg.Actif || m.empreinte == "" {
		return false
	}
	for _, f := range []string{m.fichier, m.copie} {
		if f == "" {
			continue
		}
		if b, err := os.ReadFile(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			continue // fichier occupé un instant
		} else if err == nil && empreinteDe(b) == m.empreinte {
			continue
		}
		altere = m.enregistrer() == nil
		break
	}
	return altere
}

func (m *Moteur) compiler() {
	n := m.Maintenant()
	j := regles.NouveauJeu()
	m.prochain = time.Time{}
	for _, s := range m.cfg.Sites {
		if !s.active(n) {
			continue
		}
		for _, d := range s.Domaines {
			j.Ouvrir(d, s.Nom)
		}
		if s.Fin != nil && (m.prochain.IsZero() || s.Fin.Before(m.prochain)) {
			m.prochain = *s.Fin
		}
	}
	for _, s := range m.cfg.Sites {
		for _, d := range s.Exclusions {
			j.Exclure(d)
		}
		// Les exclusions ajoutées à un modèle depuis l'installation valent aussitôt, sans rien refaire à la main.
		if md, ok := regles.ModeleParID(s.Modele); ok {
			for _, d := range md.Exclusions {
				j.Exclure(d)
			}
		}
	}
	m.jeu = j
}

// enregistrer écrit les réglages : le témoin d'abord, qui accepte l'ancien et le nouveau, puis le fichier (nouveau
// fichier complet, puis échange, l'ancien restant en copie de sûreté), puis le troisième exemplaire.
func (m *Moteur) enregistrer() error {
	if m.fichier == "" {
		return nil
	}
	b, err := json.MarshalIndent(m.cfg, "", " ")
	if err != nil {
		return err
	}
	e := empreinteDe(b)
	if m.temoin != nil {
		if err := m.temoin.Ecrire(e, m.empreinte, m.cfg.Actif); err != nil {
			return err
		}
	}
	if ancien, err := os.ReadFile(m.fichier); err == nil && empreinteDe(ancien) == m.empreinte {
		_ = ecrireFichier(m.fichier+".bak", ancien)
	}
	if err := ecrireFichier(m.fichier, b); err != nil {
		if m.temoin != nil {
			_ = m.temoin.Ecrire(m.empreinte, e, m.cfg.Actif)
		}
		return err
	}
	m.empreinte = e
	if m.copie != "" {
		if err := os.MkdirAll(filepath.Dir(m.copie), 0o700); err == nil {
			_ = ecrireFichier(m.copie, b)
		}
	}
	return nil
}

func ecrireFichier(nom string, b []byte) error {
	tmp := nom + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, nom)
}

// Changer applique une modification et l'enregistre ; si l'écriture échoue, rien ne change.
func (m *Moteur) Changer(f func(*Config) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	avant := m.cfg
	b, err := json.Marshal(m.cfg)
	if err != nil {
		return err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return err
	}
	if err := f(&c); err != nil {
		return err
	}
	m.cfg = c
	if err := m.enregistrer(); err != nil {
		m.cfg = avant
		return fmt.Errorf("Le réglage n'a pas pu être enregistré : %w", err)
	}
	if !m.cfg.Code.Vide() {
		m.clos = false // un nouveau code vient d'être choisi
	}
	m.compiler()
	return nil
}

// Lire rend une copie des réglages.
func (m *Moteur) Lire() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cfg
	c.Sites = slices.Clone(c.Sites)
	c.Masques = slices.Clone(c.Masques)
	c.Programmes = slices.Clone(c.Programmes)
	return c
}

// Decider répond pour un hôte normalisé.
func (m *Moteur) Decider(hote string) Decision {
	m.mu.RLock()
	n := m.Maintenant()
	if !m.prochain.IsZero() && !n.Before(m.prochain) {
		m.mu.RUnlock()
		m.mu.Lock()
		m.compiler()
		m.mu.Unlock()
		m.mu.RLock()
	}
	defer m.mu.RUnlock()
	if !m.cfg.Actif {
		return Decision{true, FiltreArrete, ""}
	}
	if _, ok := m.entretien.Chercher(hote); ok {
		return Decision{true, ParEntretien, ""}
	}
	if m.clos {
		return Decision{false, Ferme, ""}
	}
	if par, ok := m.jeu.Chercher(hote); ok {
		return Decision{true, ParSite, par}
	}
	if m.appr != nil && n.Before(m.appr.Fin) {
		return Decision{true, ParApprentissage, m.appr.Nom}
	}
	if m.cfg.PauseFin != nil && n.Before(*m.cfg.PauseFin) {
		return Decision{true, ParPause, ""}
	}
	return Decision{false, Ferme, ""}
}

// NouvelID tire un identifiant court.
func NouvelID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Autoriser ajoute une entrée. Une même liste d'adresses déjà présente est remplacée (nouvelle durée).
func (m *Moteur) Autoriser(nom string, domaines, exclusions []string, modele string, fin *time.Time) (Autorisation, error) {
	var propres []string
	for _, d := range domaines {
		r, err := regles.Lire(d)
		if err != nil {
			return Autorisation{}, fmt.Errorf("%s : %w", d, err)
		}
		if !slices.Contains(propres, r) {
			propres = append(propres, r)
		}
	}
	if len(propres) == 0 {
		return Autorisation{}, regles.ErrVide
	}
	if len(propres) > 500 {
		return Autorisation{}, errors.New("Trop d'adresses à la fois.")
	}
	nom = strings.TrimSpace(nom)
	if nom == "" {
		nom = strings.TrimPrefix(propres[0], "=")
	}
	if r := []rune(nom); len(r) > 80 {
		nom = string(r[:80])
	}
	a := Autorisation{ID: NouvelID(), Nom: nom, Modele: modele, Domaines: propres, Exclusions: exclusions, Ajoute: m.Maintenant(), Fin: fin}
	err := m.Changer(func(c *Config) error {
		c.Sites = slices.DeleteFunc(c.Sites, func(s Autorisation) bool {
			return modele != "" && s.Modele == modele || modele == "" && s.Modele == "" && slices.Equal(s.Domaines, propres)
		})
		c.Sites = append(c.Sites, a)
		return nil
	})
	return a, err
}

// ModifierSite change le nom et les adresses d'une entrée.
func (m *Moteur) ModifierSite(id, nom string, domaines []string) error {
	var propres []string
	for _, d := range domaines {
		if strings.TrimSpace(d) == "" {
			continue
		}
		r, err := regles.Lire(d)
		if err != nil {
			return fmt.Errorf("%s : %w", strings.TrimSpace(d), err)
		}
		if !slices.Contains(propres, r) {
			propres = append(propres, r)
		}
	}
	if len(propres) == 0 {
		return regles.ErrVide
	}
	return m.Changer(func(c *Config) error {
		i := slices.IndexFunc(c.Sites, func(s Autorisation) bool { return s.ID == id })
		if i < 0 {
			return ErrIntrouvable
		}
		c.Sites[i].Domaines = propres
		if nom = strings.TrimSpace(nom); nom != "" {
			c.Sites[i].Nom = nom
		}
		return nil
	})
}

// SitesDe prépare une autorisation sans limite pour chaque modèle.
func SitesDe(modeles []string, n time.Time) ([]Autorisation, error) {
	var l []Autorisation
	for _, id := range modeles {
		m, ok := regles.ModeleParID(id)
		if !ok {
			return nil, errors.New("Modèle inconnu.")
		}
		l = append(l, Autorisation{ID: NouvelID(), Nom: m.Nom, Modele: m.ID, Domaines: m.Domaines, Exclusions: m.Exclusions, Ajoute: n})
	}
	return l, nil
}

// ChangerProfil met un autre profil en service. La liste de sites du profil quitté est gardée pour son retour, sauf ses
// ouvertures temporaires. Un profil jamais employé commence avec ses modèles.
func (m *Moteur) ChangerProfil(id string) error {
	p, ok := regles.ProfilParID(id)
	if !ok {
		return errors.New("Profil inconnu.")
	}
	n := m.Maintenant()
	return m.Changer(func(c *Config) error {
		avant, ok := regles.ProfilParID(c.Profil)
		if ok && avant.ID == p.ID {
			return nil
		}
		sites, connu := c.Autres[p.ID]
		if !connu {
			var err error
			if sites, err = SitesDe(p.Modeles, n); err != nil {
				return err
			}
		}
		if c.Autres == nil {
			c.Autres = map[string][]Autorisation{}
		}
		delete(c.Autres, p.ID)
		if ok {
			c.Autres[avant.ID] = slices.DeleteFunc(c.Sites, func(s Autorisation) bool { return s.Fin != nil })
		}
		c.Profil, c.Sites = p.ID, sites
		return nil
	})
}

// RetirerSite referme une entrée.
func (m *Moteur) RetirerSite(id string) error {
	return m.Changer(func(c *Config) error {
		i := slices.IndexFunc(c.Sites, func(s Autorisation) bool { return s.ID == id })
		if i < 0 {
			return ErrIntrouvable
		}
		c.Sites = slices.Delete(c.Sites, i, i+1)
		return nil
	})
}

// reculAdmis : en dessous, un écart vient des petites corrections que Windows fait lui-même.
const reculAdmis = 30 * time.Second

// SurveillerHorloge empêche de prolonger une ouverture temporaire en reculant l'heure de l'ordinateur : si l'heure recule,
// les échéances reculent d'autant, et la durée qui reste ne change pas. Une heure avancée, elle, referme plus tôt. À
// appeler régulièrement ; la dernière heure vue est gardée sur le disque pour couvrir aussi un redémarrage.
func (m *Moteur) SurveillerHorloge() (recul time.Duration) {
	m.mu.Lock()
	n, e := m.Maintenant().Round(0), m.Ecoule()
	attendu := m.vuMur
	if attendu.IsZero() {
		if b, err := os.ReadFile(m.Horloge); m.Horloge != "" && err == nil {
			_ = attendu.UnmarshalText(b)
		}
	} else {
		attendu = attendu.Add(e - m.vuEcoule)
	}
	if recul = attendu.Sub(n); recul <= reculAdmis || attendu.IsZero() {
		recul = 0
		if attendu.After(n) {
			n = attendu // les petits reculs s'additionnent, sinon il suffirait d'en faire beaucoup
		}
	}
	m.vuMur, m.vuEcoule = n, e
	garder := m.Horloge != "" && (recul > 0 || m.vuGarde.IsZero() || n.Sub(m.vuGarde) >= time.Minute)
	if garder {
		m.vuGarde = n
	}
	if m.appr != nil {
		m.appr.Fin = m.appr.Fin.Add(-recul)
	}
	m.mu.Unlock()
	if garder {
		b, _ := n.MarshalText()
		_ = os.WriteFile(m.Horloge, b, 0o600)
	}
	if recul > 0 {
		reculer := func(t *time.Time) *time.Time {
			if t == nil {
				return nil
			}
			x := t.Add(-recul)
			return &x
		}
		_ = m.Changer(func(c *Config) error {
			for i := range c.Sites {
				c.Sites[i].Fin = reculer(c.Sites[i].Fin)
			}
			for i := range c.Programmes {
				c.Programmes[i].Fin = reculer(c.Programmes[i].Fin)
			}
			c.PauseFin = reculer(c.PauseFin)
			return nil
		})
	}
	return recul
}

// ProgrammePermis dit si l'administrateur laisse ce programme sortir librement.
func (m *Moteur) ProgrammePermis(chemin string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := m.Maintenant()
	return !m.clos && slices.ContainsFunc(m.cfg.Programmes, func(p Programme) bool {
		return strings.EqualFold(p.Chemin, chemin) && (p.Fin == nil || n.Before(*p.Fin))
	})
}

// PermettreProgramme laisse sortir un programme, ou le referme si permis est faux.
func (m *Moteur) PermettreProgramme(chemin string, permis bool, fin *time.Time) error {
	return m.Changer(func(c *Config) error {
		c.Programmes = slices.DeleteFunc(c.Programmes, func(p Programme) bool { return strings.EqualFold(p.Chemin, chemin) })
		if permis {
			c.Programmes = append(c.Programmes, Programme{chemin, fin})
		}
		return nil
	})
}

// Menage retire les ouvertures temporaires terminées.
func (m *Moteur) Menage() {
	n := m.Maintenant()
	c := m.Lire()
	fini := func(s Autorisation) bool { return !s.active(n) }
	finiProg := func(p Programme) bool { return p.Fin != nil && !n.Before(*p.Fin) }
	if slices.ContainsFunc(c.Sites, fini) || slices.ContainsFunc(c.Programmes, finiProg) || c.PauseFin != nil && !n.Before(*c.PauseFin) {
		_ = m.Changer(func(c *Config) error {
			c.Sites = slices.DeleteFunc(c.Sites, fini)
			c.Programmes = slices.DeleteFunc(c.Programmes, finiProg)
			if c.PauseFin != nil && !n.Before(*c.PauseFin) {
				c.PauseFin = nil
			}
			return nil
		})
	}
}

// CommencerApprentissage ouvre tout pour la durée donnée et relève les adresses.
func (m *Moteur) CommencerApprentissage(nom string, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appr = &Apprentissage{Nom: strings.TrimSpace(nom), Fin: m.Maintenant().Add(d), Releves: map[string]*Releve{}}
}

// Relever note une adresse vue pendant l'apprentissage.
func (m *Moteur) Relever(hote string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.appr == nil {
		return
	}
	r := m.appr.Releves[hote]
	if r == nil {
		if len(m.appr.Releves) >= 500 {
			return
		}
		r = &Releve{Hote: hote, Domaine: regles.DomaineEntier(hote), Genre: journal.GenreDe(hote), Large: regles.EstLarge(regles.DomaineEntier(hote))}
		m.appr.Releves[hote] = r
	}
	r.Fois++
}

// Apprentissage rend l'état en cours ou terminé mais pas encore traité.
func (m *Moteur) Apprentissage() (nom string, fin time.Time, releves []Releve, existe bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.appr == nil {
		return "", time.Time{}, nil, false
	}
	for _, r := range m.appr.Releves {
		releves = append(releves, *r)
	}
	slices.SortFunc(releves, func(a, b Releve) int { return strings.Compare(a.Hote, b.Hote) })
	return m.appr.Nom, m.appr.Fin, releves, true
}

// ArreterApprentissage referme tout de suite. Avec oublier, les relevés sont jetés.
func (m *Moteur) ArreterApprentissage(oublier bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.appr == nil {
		return
	}
	if oublier {
		m.appr = nil
		return
	}
	if n := m.Maintenant(); n.Before(m.appr.Fin) {
		m.appr.Fin = n
	}
}
