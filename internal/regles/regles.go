// Package regles décide si une adresse est ouverte ou non.
//
// Une règle s'écrit de deux façons :
//
//	exemple.com    le domaine et tous ses sous-domaines
//	=exemple.com   cette adresse exacte, rien d'autre
//
// La règle la plus précise l'emporte. À précision égale, une ouverture demandée par l'administrateur l'emporte
// sur une exclusion prévue par un modèle.
package regles

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var (
	ErrVide     = errors.New("Écris une adresse, par exemple exemple.com.")
	ErrInvalide = errors.New("Cette adresse n'est pas valide.")
	ErrTropLarg = errors.New("Cette adresse est trop large : elle ouvrirait une partie entière d'internet.")
)

// NormaliserHote met un nom d'hôte (avec ou sans port) sous sa forme de comparaison. Vide si inutilisable.
func NormaliserHote(h string) string {
	h = strings.TrimSpace(h)
	if hote, _, err := net.SplitHostPort(h); err == nil {
		h = hote
	}
	h = strings.Trim(h, "[]")
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.Unmap().WithZone("").String()
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return ""
	}
	ascii, err := idna.Lookup.ToASCII(h)
	if err != nil {
		// Des noms valides en pratique (avec un tiret bas) sont refusés par IDNA : on garde les noms ASCII simples.
		if !asciiSimple(h) {
			return ""
		}
		ascii = h
	}
	if len(ascii) > 253 || !asciiSimple(ascii) {
		return ""
	}
	return ascii
}

func asciiSimple(h string) bool {
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_') {
			return false
		}
	}
	return h != "" && h[0] != '.'
}

// Lire comprend ce qu'une personne tape ou colle (adresse complète, domaine, « *.exemple.com », « =exemple.com »)
// et rend une règle normalisée.
func Lire(saisie string) (string, error) {
	s := strings.TrimSpace(saisie)
	if s == "" {
		return "", ErrVide
	}
	exact := strings.HasPrefix(s, "=")
	s = strings.TrimPrefix(s, "=")
	s = strings.TrimPrefix(s, "*.")
	if ip, err := netip.ParseAddr(s); err == nil {
		return "=" + ip.Unmap().WithZone("").String(), nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", ErrInvalide
	}
	h := NormaliserHote(u.Hostname())
	if h == "" {
		return "", ErrInvalide
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return "=" + h, nil
	}
	if !strings.Contains(h, ".") {
		return "", ErrInvalide
	}
	if suffixe, icann := publicsuffix.PublicSuffix(h); suffixe == h && icann && !exact {
		return "", ErrTropLarg
	}
	if exact {
		return "=" + h, nil
	}
	return h, nil
}

// DomaineEntier rend le domaine enregistrable d'un hôte (cdn.exemple.co.il → exemple.co.il). Pour une adresse IP ou
// un nom sans domaine connu, l'hôte lui-même.
func DomaineEntier(h string) string {
	if _, err := netip.ParseAddr(h); err == nil {
		return h
	}
	d, err := publicsuffix.EffectiveTLDPlusOne(h)
	if err != nil {
		return h
	}
	return d
}

// Jeu est un ensemble de règles compilé pour une recherche rapide. Il ne change plus une fois construit.
type Jeu struct {
	exact  map[string]entree
	sousD  map[string]entree
	motifs []string // exclusions « *-fin.exemple.com », gardées sous la forme « -fin.exemple.com »
}

type entree struct {
	ouvre bool
	par   string
}

func NouveauJeu() *Jeu {
	return &Jeu{exact: map[string]entree{}, sousD: map[string]entree{}}
}

// Ouvrir ajoute une règle d'ouverture. par nomme ce qui l'a ajoutée.
func (j *Jeu) Ouvrir(regle, par string) { j.poser(regle, entree{true, par}) }

// Exclure ajoute une exception fermée ; elle ne remplace jamais une ouverture de même précision. Une exclusion de modèle
// peut aussi s'écrire « *-fin.exemple.com » : tout nom qui finit par -fin, juste sous exemple.com, et ses sous-domaines.
func (j *Jeu) Exclure(regle string) {
	if m, ok := strings.CutPrefix(regle, "*-"); ok {
		j.motifs = append(j.motifs, "-"+m)
		return
	}
	j.poser(regle, entree{false, ""})
}

func (j *Jeu) motif(h string) bool {
	for _, m := range j.motifs {
		if debut, ok := strings.CutSuffix(h, m); ok && debut != "" && !strings.Contains(debut, ".") {
			return true
		}
	}
	return false
}

func (j *Jeu) poser(regle string, e entree) {
	m := j.sousD
	if strings.HasPrefix(regle, "=") {
		regle, m = regle[1:], j.exact
	}
	if regle == "" {
		return
	}
	if ancien, deja := m[regle]; deja && ancien.ouvre {
		return
	}
	m[regle] = e
}

// Chercher dit si l'hôte est ouvert, et par quoi. L'hôte doit être normalisé.
func (j *Jeu) Chercher(hote string) (par string, ouvert bool) {
	if hote == "" {
		return "", false
	}
	if e, ok := j.exact[hote]; ok {
		return e.par, e.ouvre
	}
	if _, err := netip.ParseAddr(hote); err == nil {
		return "", false
	}
	for h := hote; ; {
		if e, ok := j.sousD[h]; ok {
			return e.par, e.ouvre
		}
		if j.motif(h) {
			return "", false
		}
		i := strings.IndexByte(h, '.')
		if i < 0 {
			return "", false
		}
		h = h[i+1:]
	}
}
