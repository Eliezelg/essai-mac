package panneau

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"filtreweb/internal/distance"
)

// telephone parle à la porte comme le fait la page web, une fois la boîte ouverte.
type telephone struct {
	*banc
	porte *distance.Porte
	faits []distance.Action
}

func (t *telephone) dire(m o) (int, o) {
	t.t.Helper()
	b, _ := json.Marshal(m)
	var r struct {
		Statut int
		Corps  o
	}
	if err := json.Unmarshal(t.porte.Traiter(b), &r); err != nil {
		t.t.Fatal(err)
	}
	return r.Statut, r.Corps
}

func (t *telephone) entrer(code string) (int, o) {
	t.t.Helper()
	_, r := t.dire(o{"t": "bonjour"})
	return t.dire(o{"t": "entrer", "defi": r["defi"], "code": code, "appareil": "Téléphone\n d'essai"})
}

func relie(t *testing.T) *telephone {
	b := nouveau(t)
	b.installer()
	x := &telephone{banc: b}
	x.porte = &distance.Porte{Interface: b.h, Nom: "PC", Consigner: func(a distance.Action) { x.faits = append(x.faits, a) }}
	return x
}

func TestDistanceOuvrirEtFermer(t *testing.T) {
	x := relie(t)
	s, r := x.entrer("Grenade-47")
	if s != 200 {
		t.Fatal(s, r)
	}
	v := r["visite"]
	n := 0
	faire := func(geste string, corps o) (int, o) {
		n++
		return x.dire(o{"t": "faire", "visite": v, "numero": n, "geste": geste, "corps": corps})
	}
	if s, r = faire("ouvrir", o{"adresse": "https://www.nouveau.fr/page?a=1", "duree": "24h"}); s != 200 || r["fin"] == nil {
		t.Fatal(s, r)
	}
	if s, r = faire("voir", nil); s != 200 {
		t.Fatal(s, r)
	}
	var id any
	for _, y := range r["sites"].([]any) {
		if z := y.(o); strings.Contains(z["nom"].(string), "nouveau.fr") {
			id = z["id"]
		}
	}
	if id == nil {
		t.Fatal("site ouvert à distance absent", r)
	}
	if s, r = faire("fermer", o{"id": id}); s != 200 {
		t.Fatal(s, r)
	}
	_, r = faire("voir", nil)
	if b, _ := json.Marshal(r["sites"]); strings.Contains(string(b), "nouveau.fr") {
		t.Fatal("site toujours ouvert", string(b))
	}
	if s, _ = faire("ouvrir", o{"adresse": "autre.fr", "duree": "2 ans"}); s != 400 {
		t.Fatal("durée libre acceptée")
	}
	quoi := ""
	for _, a := range x.faits {
		quoi += a.Quoi + "|"
		if a.Appareil != "Téléphone d'essai" {
			t.Fatalf("appareil %q", a.Appareil)
		}
	}
	if quoi != "Entrée avec le code|Ouvert pour 24 heures : nouveau.fr|Fermé : nouveau.fr|" {
		t.Fatal(quoi)
	}
}

// Ce qui ne se fait que sur place : le code, les réglages, tout ouvrir, retirer le filtre.
func TestDistanceListeFermee(t *testing.T) {
	x := relie(t)
	_, r := x.entrer("Grenade-47")
	for i, g := range []string{"code", "pause", "desinstallation", "reglages", "distance", "session", "../desinstallation", ""} {
		if s, c := x.dire(o{"t": "faire", "visite": r["visite"], "numero": i + 1, "geste": g, "corps": o{"code": "x"}}); s != 400 {
			t.Fatal(g, s, c)
		}
	}
	for i, id := range []string{"../desinstallation", "..%2Fpause", "x/../../code"} {
		x.dire(o{"t": "faire", "visite": r["visite"], "numero": 100 + i, "geste": "fermer", "corps": o{"id": id}})
	}
	if x.retire {
		t.Fatal("désinstallé à distance")
	}
}

func TestDistanceRejeu(t *testing.T) {
	x := relie(t)
	_, b := x.dire(o{"t": "bonjour"})
	m := o{"t": "entrer", "defi": b["defi"], "code": "Grenade-47"}
	s, r := x.dire(m)
	if s != 200 {
		t.Fatal(s, r)
	}
	if s, _ := x.dire(m); s != 409 {
		t.Fatal("entrée rejouée acceptée", s)
	}
	g := o{"t": "faire", "visite": r["visite"], "numero": 5, "geste": "voir"}
	if s, _ := x.dire(g); s != 200 {
		t.Fatal(s)
	}
	if s, _ := x.dire(g); s != 409 {
		t.Fatal("geste rejoué accepté", s)
	}
	g["numero"] = 6
	g["geste"] = "quitter"
	x.dire(g)
	g["numero"], g["geste"] = 7, "voir"
	if s, _ := x.dire(g); s != 401 {
		t.Fatal("visite encore ouverte après la sortie", s)
	}
	if s, _ := x.dire(o{"t": "faire", "visite": "", "numero": 1, "geste": "voir"}); s != 401 {
		t.Fatal("sans visite", s)
	}
}

// Les essais de code à distance comptent avec ceux faits sur place.
func TestDistanceEssais(t *testing.T) {
	x := relie(t)
	bloque := false
	for range 12 {
		s, r := x.entrer("faux")
		if s == 200 {
			t.Fatal("mauvais code accepté")
		}
		if r["attente"] != nil && r["attente"].(float64) > 0 {
			bloque = true
		}
	}
	if !bloque {
		t.Fatal("aucune attente après 12 essais")
	}
	if s, _ := x.entrer("Grenade-47"); s == 200 {
		t.Fatal("le bon code passe pendant l'attente")
	}
	if c, _ := x.appel("POST", "session", o{"code": "Grenade-47"}); c == 200 {
		t.Fatal("les essais à distance ne comptent pas sur place")
	}
}

func TestDistanceSession(t *testing.T) {
	b := nouveau(t)
	b.p.Distance = &distance.Service{Lire: func() *distance.Lien { return b.p.Moteur.Lire().Distance }, Porte: &distance.Porte{}, Fichier: filepath.Join(t.TempDir(), "d.json")}
	b.h = b.p.Gestionnaire()
	b.installer()
	b.session = ""
	for _, m := range []string{"GET", "POST", "DELETE"} {
		if c, _ := b.appel(m, "distance", o{}); c != 401 {
			t.Fatal(m, c)
		}
	}
	_, r := b.appel("GET", "etat", nil)
	if j, _ := json.Marshal(r["distance"]); strings.Contains(string(j), "cle") || strings.Contains(string(j), "http") {
		t.Fatal("le lien fuit", string(j))
	}
}
