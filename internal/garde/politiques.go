// Package garde branche les navigateurs sur le relais et ferme les autres chemins : politiques officielles des
// navigateurs, et règles du pare-feu Windows posées sur les seuls programmes de navigation. Rien d'autre n'est touché
// dans Windows : mises à jour, synchronisation et antivirus gardent leur accès direct.
package garde

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Valeur d'un registre : une chaîne ou un entier.
type Valeur struct {
	Texte  string `json:"texte,omitempty"`
	Nombre uint32 `json:"nombre,omitempty"`
	Entier bool   `json:"entier,omitempty"`
}

// Registre est ce que la garde demande au registre de Windows (HKEY_LOCAL_MACHINE).
type Registre interface {
	Lire(cle, nom string) (v Valeur, existe bool, err error)
	Ecrire(cle, nom string, v Valeur) error
	Supprimer(cle, nom string) error
	// SupprimerSiVide retire la clé si elle n'a plus ni valeur ni sous-clé.
	SupprimerSiVide(cle string) error
}

type politique struct {
	navigateur string
	cle, nom   string
	valeur     Valeur
}

// Politiques : une par navigateur pris en charge.
//   - Chrome, Edge, Brave : ProxySettings, qui remplace ProxyMode et ProxyServer
//     (learn.microsoft.com/deployedge/microsoft-edge-policies/proxysettings, même format chez Chrome).
//   - Firefox : clé Proxy (firefox-admin-docs.mozilla.org/reference/policies/proxy).
func politiques(port int) []politique {
	adresse := fmt.Sprintf("127.0.0.1:%d", port)
	reglage, _ := json.Marshal(map[string]string{"ProxyMode": "fixed_servers", "ProxyServer": adresse})
	chromium := Valeur{Texte: string(reglage)}
	const ff = `SOFTWARE\Policies\Mozilla\Firefox\Proxy`
	return []politique{
		{"Chrome", `SOFTWARE\Policies\Google\Chrome`, "ProxySettings", chromium},
		{"Edge", `SOFTWARE\Policies\Microsoft\Edge`, "ProxySettings", chromium},
		{"Brave", `SOFTWARE\Policies\BraveSoftware\Brave`, "ProxySettings", chromium},
		{"Firefox", ff, "Mode", Valeur{Texte: "manual"}},
		{"Firefox", ff, "HTTPProxy", Valeur{Texte: adresse}},
		{"Firefox", ff, "UseHTTPProxyForAllProtocols", Valeur{Nombre: 1, Entier: true}},
		{"Firefox", ff, "Locked", Valeur{Nombre: 1, Entier: true}},
	}
}

func repere(p politique) string { return p.cle + "|" + p.nom }

// Une valeur laissée par nous lors d'une installation dont les réglages ont été perdus. La prendre pour un réglage
// d'avant la remettrait à la désinstallation : les navigateurs resteraient sans internet.
var adresseANous = regexp.MustCompile(`^(\{"ProxyMode":"fixed_servers","ProxyServer":")?127\.0\.0\.1:478\d\d("\})?$`)

// aNous dit, par navigateur, si l'adresse de proxy lue est la nôtre. Chez Firefox, elle vaut pour ses quatre valeurs.
func aNous(lire func(politique) (Valeur, bool)) map[string]bool {
	m := map[string]bool{}
	for _, p := range politiques(0) {
		if v, ok := lire(p); ok && adresseANous.MatchString(v.Texte) {
			m[p.navigateur] = true
		}
	}
	return m
}

// Avant est ce qui se trouvait dans le registre avant nos politiques (null : rien).
type Avant map[string]json.RawMessage

// PoserPolitiques écrit les politiques manquantes ou modifiées. avant est complété avec ce qui est remplacé la
// première fois ; l'appelant doit l'enregistrer AVANT que les valeurs ne soient écrites, d'où la fonction garder.
func PoserPolitiques(r Registre, port int, avant Avant, garder func(Avant) error) (changees int, err error) {
	var aEcrire []politique
	nouveau := false
	laisse := aNous(func(p politique) (Valeur, bool) { v, ok, e := r.Lire(p.cle, p.nom); return v, ok && e == nil })
	for _, p := range politiques(port) {
		v, existe, e := r.Lire(p.cle, p.nom)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		if _, connu := avant[repere(p)]; !connu {
			b := json.RawMessage("null")
			if existe && !laisse[p.navigateur] {
				b, _ = json.Marshal(v)
			}
			avant[repere(p)] = b
			nouveau = true
		}
		if !existe || v != p.valeur {
			aEcrire = append(aEcrire, p)
		}
	}
	if nouveau && garder != nil {
		if e := garder(avant); e != nil {
			return 0, errors.Join(err, e)
		}
	}
	for _, p := range aEcrire {
		if e := r.Ecrire(p.cle, p.nom, p.valeur); e != nil {
			err = errors.Join(err, fmt.Errorf("%s : %w", p.navigateur, e))
			continue
		}
		changees++
	}
	return changees, err
}

// RetirerPolitiques remet ce qui se trouvait avant.
func RetirerPolitiques(r Registre, avant Avant) (err error) {
	laisse := aNous(func(p politique) (v Valeur, ok bool) {
		b := avant[repere(p)]
		return v, len(b) > 0 && string(b) != "null" && json.Unmarshal(b, &v) == nil
	})
	for _, p := range politiques(0) {
		remis := false
		if b, ok := avant[repere(p)]; ok && string(b) != "null" && !laisse[p.navigateur] {
			var v Valeur
			if json.Unmarshal(b, &v) == nil {
				err = errors.Join(err, r.Ecrire(p.cle, p.nom, v))
				remis = true
			}
		}
		if !remis {
			err = errors.Join(err, r.Supprimer(p.cle, p.nom))
			err = errors.Join(err, r.SupprimerSiVide(p.cle))
			// Les dossiers créés pour nous (Google\Chrome, Mozilla\Firefox\Proxy…) partent aussi, s'ils sont vides.
			for c := p.cle; ; {
				c = c[:strings.LastIndexByte(c, '\\')]
				if c == `SOFTWARE\Policies` || c == `SOFTWARE\Policies\Microsoft` {
					break
				}
				err = errors.Join(err, r.SupprimerSiVide(c))
			}
		}
	}
	return err
}

// PolitiquesEnPlace rend, par navigateur, si la politique attendue est bien là.
func PolitiquesEnPlace(r Registre, port int) map[string]bool {
	m := map[string]bool{}
	for _, p := range politiques(port) {
		v, existe, err := r.Lire(p.cle, p.nom)
		ok := err == nil && existe && v == p.valeur
		if deja, vu := m[p.navigateur]; vu {
			ok = ok && deja
		}
		m[p.navigateur] = ok
	}
	return m
}
