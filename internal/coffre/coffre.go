// Package coffre garde le code administrateur et le code de secours. Seule leur empreinte (Argon2id, sel aléatoire)
// est enregistrée : ni l'un ni l'autre ne peut être relu.
package coffre

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// LongueurMin est la longueur minimale du code administrateur.
const LongueurMin = 6

// Empreinte d'un code. Les réglages d'Argon2id sont enregistrés avec elle pour pouvoir évoluer.
type Empreinte struct {
	Sel     []byte `json:"sel"`
	Cle     []byte `json:"cle"`
	Tours   uint32 `json:"tours"`
	Memoire uint32 `json:"memoire_kio"`
	Fils    uint8  `json:"fils"`
}

// Une seule empreinte est calculée à la fois : 64 Mio chacune, un programme local ne doit pas pouvoir en empiler.
var unSeul sync.Mutex

func calculer(code string, sel []byte, tours, memoire uint32, fils uint8) []byte {
	unSeul.Lock()
	defer unSeul.Unlock()
	return argon2.IDKey([]byte(code), sel, tours, memoire, fils, 32)
}

// Vide dit qu'aucun code n'est enregistré.
func (e Empreinte) Vide() bool { return len(e.Cle) == 0 }

// Proteger rend l'empreinte d'un code.
func Proteger(code string) (Empreinte, error) {
	sel := make([]byte, 16)
	if _, err := rand.Read(sel); err != nil {
		return Empreinte{}, err
	}
	e := Empreinte{Sel: sel, Tours: 3, Memoire: 64 * 1024, Fils: 2}
	e.Cle = calculer(code, sel, e.Tours, e.Memoire, e.Fils)
	return e, nil
}

// Correspond compare un code à l'empreinte.
func (e Empreinte) Correspond(code string) bool {
	if e.Vide() || e.Tours == 0 || e.Fils == 0 || len(code) > 256 {
		return false
	}
	return subtle.ConstantTimeCompare(calculer(code, e.Sel, e.Tours, e.Memoire, e.Fils), e.Cle) == 1
}

// VerifierForme refuse les codes trop courts ou évidents.
func VerifierForme(code string) error {
	n := utf8.RuneCountInString(code)
	switch {
	case n < LongueurMin:
		return fmt.Errorf("Choisis un code d'au moins %d caractères.", LongueurMin)
	case len(code) > 256:
		return errors.New("Ce code est trop long.")
	case strings.TrimSpace(code) != code:
		return errors.New("Le code ne doit pas commencer ni finir par un espace.")
	}
	runes := []rune(code)
	pareil, monte, descend := true, true, true
	for i := 1; i < len(runes); i++ {
		d := runes[i] - runes[i-1]
		pareil, monte, descend = pareil && d == 0, monte && d == 1, descend && d == -1
	}
	if pareil || monte || descend {
		return errors.New("Ce code est trop facile à deviner.")
	}
	return nil
}

// NouveauSecours tire un code de secours : 20 caractères, 100 bits, par groupes de cinq.
func NouveauSecours() (string, error) {
	b := make([]byte, 13)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)[:20]
	return s[0:5] + "-" + s[5:10] + "-" + s[10:15] + "-" + s[15:20], nil
}

// NormaliserSecours accepte les minuscules, les espaces et les tirets oubliés, et les confusions 0/O, 1/I, 8/B.
func NormaliserSecours(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z', r >= '2' && r <= '7':
			return r
		case r == '0':
			return 'O'
		case r == '1':
			return 'I'
		case r == '8':
			return 'B'
		}
		return -1
	}, strings.ToUpper(s))
}

// Verrou ralentit les essais : après cinq erreurs, une minute d'attente, puis le double à chaque nouvelle erreur,
// jusqu'à une heure.
type Verrou struct {
	mu      sync.Mutex
	erreurs int
	jusqua  time.Time
	Horloge func() time.Time
	// Garder enregistre le compte des erreurs, pour qu'un redémarrage n'offre pas de nouveaux essais. Facultatif.
	Garder func(erreurs int, jusqua time.Time)
}

// Reprendre remet le compte enregistré. L'attente ne dépasse jamais une heure, même si l'horloge a changé.
func (v *Verrou) Reprendre(erreurs int, jusqua time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.erreurs = max(0, erreurs)
	if a := jusqua.Sub(v.maintenant()); a > 0 {
		v.jusqua = v.maintenant().Add(min(a, time.Hour))
	}
}

func (v *Verrou) garder() {
	if v.Garder != nil {
		v.Garder(v.erreurs, v.jusqua)
	}
}

func (v *Verrou) maintenant() time.Time {
	if v.Horloge != nil {
		return v.Horloge()
	}
	return time.Now()
}

// Attente rend le temps restant avant le prochain essai permis.
func (v *Verrou) Attente() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	return max(0, v.jusqua.Sub(v.maintenant()))
}

// Essayer lance l'essai s'il est permis et tient le compte des erreurs. Les essais passent un par un.
func (v *Verrou) Essayer(essai func() bool) (ok bool, attente time.Duration) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if a := v.jusqua.Sub(v.maintenant()); a > 0 {
		return false, a
	}
	if essai() {
		if v.erreurs > 0 {
			v.erreurs = 0
			v.garder()
		}
		return true, 0
	}
	v.erreurs++
	defer v.garder()
	if v.erreurs < 5 {
		return false, 0
	}
	a := min(time.Minute<<min(v.erreurs-5, 6), time.Hour)
	v.jusqua = v.maintenant().Add(a)
	return false, a
}
