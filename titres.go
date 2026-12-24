package main

import (
	"strings"
	"time"

	"filtreweb/internal/journal"
	"filtreweb/internal/regles"
)

// Un navigateur ne peut pas montrer notre page à la place d'une adresse https bloquée : il faudrait déchiffrer les
// connexions. C'est donc une fenêtre du programme qui s'affiche. Pour ne pas l'afficher à chaque image ou script
// bloqué, on regarde les titres des fenêtres ouvertes : quand une page ne s'ouvre pas, Chrome, Edge et Brave mettent son
// adresse dans le titre. Firefox n'y met qu'une phrase, reconnue ci-dessous.

// titreMontre dit si une fenêtre qui porte ce titre montre cette adresse, bloquée.
func titreMontre(titre, hote string) bool {
	mot, _, _ := strings.Cut(strings.TrimSpace(titre), " ")
	mot, _, _ = strings.Cut(mot, "/")
	return mot != "" && strings.Contains(mot, ".") && sansWWW(regles.NormaliserHote(mot)) == sansWWW(hote)
}

// sansWWW : pour une adresse http, Chrome et Edge retirent « www. » du titre.
func sansWWW(h string) string {
	if r, ok := strings.CutPrefix(h, "www."); ok && strings.Contains(r, ".") {
		return r
	}
	return h
}

// Titres des pages d'erreur de Firefox, dans les langues les plus probables ici.
var erreursFirefox = []string{"problem loading page", "problème de chargement de la page", "problème de chargement de page", "échec du chargement de la page",
	"בעיה בטעינת הדף", "בעיה בטעינת דף", "page load error", "server not found", "proxy server refusing connections"}

func titreErreurFirefox(titre string) bool {
	t := strings.ToLower(titre)
	if !strings.Contains(t, "firefox") {
		return false
	}
	for _, e := range erreursFirefox {
		if strings.HasPrefix(t, e) {
			return true
		}
	}
	return false
}

const (
	attenteTitre  = 5 * time.Second  // le titre change un instant après le blocage
	attenteLente  = 20 * time.Second // un navigateur qui démarre peut mettre plus longtemps à afficher la page
	attenteRappel = 10 * time.Minute // un site refermé par la personne n'est pas reproposé avant, sauf si elle y revient
)

type suspect struct {
	journal.Evenement
	vu      time.Time
	annonce bool // une bulle a été choisie, ou écartée, pour lui
}

// tri choisit, parmi ce qui vient d'être bloqué, le site que la personne essaie d'ouvrir.
type tri struct {
	suspects []suspect
	proposes map[string]time.Time // sites déjà proposés dont la page est encore à l'écran
	bulles   map[string]time.Time
	bulle    time.Time
}

func (t *tri) ajouter(l []journal.Evenement, n time.Time) {
	for _, e := range l {
		t.suspects = append(t.suspects, suspect{Evenement: e, vu: n})
	}
	if len(t.suspects) > 200 {
		t.suspects = t.suspects[len(t.suspects)-200:]
	}
}

// examiner rend le site à proposer dans la fenêtre, ou celui à annoncer dans une bulle, ou rien.
func (t *tri) examiner(titres []string, n time.Time) (fenetre, bulle string) {
	if t.proposes == nil {
		t.proposes, t.bulles = map[string]time.Time{}, map[string]time.Time{}
	}
	// La phrase de Firefox ne nomme pas le site : elle ne compte que pour un blocage tout récent.
	montre := func(e journal.Evenement, age time.Duration) bool {
		for _, x := range titres {
			if titreMontre(x, e.Hote) || age < attenteTitre+3*time.Second && strings.EqualFold(e.Navigateur, "Firefox") && e.Genre == journal.Site && titreErreurFirefox(x) {
				return true
			}
		}
		return false
	}
	for h, d := range t.proposes {
		if n.Sub(d) > attenteRappel || !montre(journal.Evenement{Hote: h, Navigateur: "Firefox", Genre: journal.Site}, 0) {
			delete(t.proposes, h)
		}
	}
	var reste []suspect                         // une autre liste : celle-ci se lit par la fin, y écrire effacerait ce qui n'est pas encore lu
	for i := len(t.suspects) - 1; i >= 0; i-- { // le plus récent d'abord
		s := t.suspects[i]
		switch {
		case fenetre != "" && s.Hote == fenetre:
		case montre(s.Evenement, n.Sub(s.vu)):
			if _, deja := t.proposes[s.Hote]; !deja && fenetre == "" {
				fenetre = s.Hote
				t.proposes[s.Hote] = n
			}
		case n.Sub(s.vu) < attenteLente:
			if !s.annonce && n.Sub(s.vu) >= attenteTitre {
				s.annonce = true
				if s.Genre == journal.Site && !s.Pendant && bulle == "" && n.Sub(t.bulles[s.Hote]) > attenteRappel && n.Sub(t.bulle) > 4*time.Second {
					bulle = s.Hote
					t.bulles[s.Hote], t.bulle = n, n
				}
			}
			reste = append(reste, s)
		}
	}
	for i, j := 0, len(reste)-1; i < j; i, j = i+1, j-1 {
		reste[i], reste[j] = reste[j], reste[i]
	}
	t.suspects = reste
	if len(t.bulles) > 500 {
		t.bulles = map[string]time.Time{}
	}
	return fenetre, bulle
}

// occupe dit s'il faut regarder les titres sans attendre un nouveau blocage.
func (t *tri) occupe() bool { return len(t.suspects) > 0 || len(t.proposes) > 0 }
