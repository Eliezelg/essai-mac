package panneau

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"filtreweb/internal/alerte"
	"filtreweb/internal/etat"
	"filtreweb/internal/garde"
	"filtreweb/internal/journal"
)

type banc struct {
	t       *testing.T
	p       *Panneau
	h       http.Handler
	session string
	retire  bool
}

func nouveau(t *testing.T) *banc {
	m, _ := etat.Ouvrir(t.TempDir() + "/r.json")
	b := &banc{t: t}
	b.p = &Panneau{Moteur: m, Journal: journal.Ouvrir(""), JetonInstall: func() string { return EmpreinteJeton("jeton") },
		Verifier: func() []garde.Point { return nil }, Desinstaller: func() error { b.retire = true; return nil }}
	b.h = b.p.Gestionnaire()
	return b
}

func (b *banc) appel(methode, chemin string, corps any, modif ...func(*http.Request)) (int, map[string]any) {
	b.t.Helper()
	var c bytes.Buffer
	if corps != nil {
		_ = json.NewEncoder(&c).Encode(corps)
	}
	q := httptest.NewRequest(methode, "http://127.0.0.1:47811/api/"+chemin, &c)
	q.Header.Set("X-Filtre-Web", "1")
	q.Header.Set("X-Filtre-Session", b.session)
	for _, f := range modif {
		f(q)
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, q)
	var r map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	return w.Code, r
}

type o = map[string]any

func (b *banc) installer() string {
	b.t.Helper()
	c, r := b.appel("POST", "installation", o{"jeton": "jeton", "code": "Grenade-47", "modeles": []string{"claude"}, "sites": []string{"exemple.com", ""}})
	if c != 200 {
		b.t.Fatal(c, r)
	}
	b.session = r["session"].(string)
	if c, r := b.appel("POST", "activer", nil); c != 200 {
		b.t.Fatal(c, r)
	}
	return r["secours"].(string)
}

// Le profil se choisit à l'installation et se change avec le code ; chacun garde sa liste, et rien ne passe de l'un à l'autre.
func TestProfils(t *testing.T) {
	b := nouveau(t)
	b.installer() // sans profil demandé : Limoud, avec claude et exemple.com
	ouvert := func(h string) bool { return b.p.Moteur.Decider(h).Ouvert }
	etat := func() string { _, r := b.appel("GET", "etat", nil); return r["profil"].(string) }
	changer := func(id string, attendu int) {
		t.Helper()
		if c, r := b.appel("POST", "profil", o{"profil": id}); c != attendu {
			t.Fatal(id, c, r)
		}
	}
	if etat() != "limoud" || !ouvert("exemple.com") || ouvert("www.google.com") {
		t.Fatal("Limoud au départ")
	}
	b.appel("POST", "sites", o{"domaines": []string{"court.com"}, "duree": "1h"})
	changer("inconnu", 400)
	changer("", 400)
	changer("travail", 200)
	if etat() != "travail" || !ouvert("www.google.com") || !ouvert("encrypted-tbn0.gstatic.com") || !ouvert("claude.ai") || ouvert("exemple.com") || ouvert("court.com") || ouvert("youtube.com") {
		t.Fatal("Travail")
	}
	b.appel("POST", "sites", o{"domaines": []string{"boulot.com"}, "duree": "toujours"})
	changer("limoud", 200)
	if etat() != "limoud" || !ouvert("exemple.com") || ouvert("www.google.com") || ouvert("encrypted-tbn0.gstatic.com") || ouvert("boulot.com") || ouvert("court.com") {
		t.Fatal("retour à Limoud")
	}
	changer("travail", 200)
	if !ouvert("boulot.com") {
		t.Fatal("Travail a perdu sa liste")
	}
	changer("travail", 200) // déjà en service : rien ne bouge
	if !ouvert("boulot.com") || len(b.p.Moteur.Lire().Autres) != 1 {
		t.Fatal("changement sans effet attendu")
	}
}

func TestInstallationAvecUnProfil(t *testing.T) {
	b := nouveau(t)
	if c, _ := b.appel("POST", "installation", o{"jeton": "jeton", "code": "Grenade-47", "profil": "autre"}); c != 400 {
		t.Fatal(c)
	}
	if c, r := b.appel("POST", "installation", o{"jeton": "jeton", "code": "Grenade-47", "profil": "travail", "modeles": []string{"recherche"}}); c != 200 {
		t.Fatal(c, r)
	}
	if c := b.p.Moteur.Lire(); c.Profil != "travail" || len(c.Sites) != 1 {
		t.Fatal(c.Profil, c.Sites)
	}
}

func TestInstallationReserveeALInstallateur(t *testing.T) {
	b := nouveau(t)
	if c, _ := b.appel("POST", "installation", o{"jeton": "autre", "code": "Grenade-47"}); c != 403 {
		t.Fatal(c)
	}
	if c, _ := b.appel("POST", "installation", o{"code": "Grenade-47"}); c != 403 {
		t.Fatal(c)
	}
	b.installer()
	if c, _ := b.appel("POST", "installation", o{"jeton": "jeton", "code": "Voleur-99"}); c != 400 {
		t.Fatal("réinstallation permise : ", c)
	}
}

// Chaque action qui ouvre quelque chose ou change un réglage doit être refusée sans le code.
func TestToutEstProtege(t *testing.T) {
	b := nouveau(t)
	b.installer()
	id := b.p.Moteur.Lire().Sites[0].ID
	avant, _ := json.Marshal(b.p.Moteur.Lire())
	bonne := b.session
	for _, s := range []string{"", "x", strings.Repeat("0", 64)} {
		b.session = s
		for _, a := range []struct {
			m, c string
			d    any
		}{
			{"POST", "activer", nil}, {"POST", "sites", o{"domaines": []string{"youtube.com"}, "duree": "toujours"}}, {"PUT", "sites/" + id, o{"domaines": []string{"youtube.com"}}},
			{"DELETE", "sites/" + id, nil}, {"DELETE", "journal", nil}, {"POST", "masques", o{"hote": "a.com", "masque": true}}, {"POST", "pause", o{"minutes": 5}},
			{"POST", "apprentissage", o{"nom": "x", "minutes": 5}}, {"POST", "apprentissage/garder", o{"nom": "x", "domaines": []string{"a.com"}}}, {"DELETE", "apprentissage?oublier=1", nil},
			{"POST", "code", o{"ancien": "Grenade-47", "nouveau": "Autre-code-1"}}, {"POST", "secours", nil}, {"POST", "profil", o{"profil": "travail"}}, {"POST", "desinstallation", o{"code": "Grenade-47"}},
			{"POST", "alerte/demande", o{"relais": "https://exemple.com/#x", "destinataire": "a@exemple.com", "pc": "x"}}, {"POST", "alerte/confirmation", o{"code": "x"}},
			{"POST", "alerte/essai", nil}, {"DELETE", "alerte", nil},
			{"GET", "journal", nil}, {"GET", "programmes", nil}, {"POST", "programmes", o{"chemin": `c:\opera\opera.exe`, "duree": "1h"}},
		} {
			if c, r := b.appel(a.m, a.c, a.d); c != 401 || r["quoi"] != "session" {
				t.Errorf("%s %s : %d", a.m, a.c, c)
			}
		}
	}
	if apres, _ := json.Marshal(b.p.Moteur.Lire()); !bytes.Equal(avant, apres) || b.retire {
		t.Error("un réglage a changé sans le code")
	}
	// même avec une session ouverte, désinstaller et changer le code redemandent le code
	b.session = bonne
	if c, _ := b.appel("POST", "desinstallation", o{"code": "faux"}); c != 403 || b.retire {
		t.Error("désinstallation sans le code")
	}
	if c, _ := b.appel("POST", "code", o{"ancien": "faux", "nouveau": "Autre-code-1"}); c != 403 {
		t.Error("code changé sans l'ancien")
	}
	if c, _ := b.appel("POST", "desinstallation", o{"code": "Grenade-47"}); c != 200 || !b.retire {
		t.Error("désinstallation refusée")
	}
}

func TestAutresSites(t *testing.T) {
	b := nouveau(t)
	b.installer()
	if c, _ := b.appel("GET", "etat", nil, func(q *http.Request) { q.Host = "pirate.com" }); c != 403 {
		t.Error("nom étranger accepté")
	}
	if c, _ := b.appel("GET", "etat", nil, func(q *http.Request) { q.Host = "127.0.0.1.pirate.com:47811" }); c != 403 {
		t.Error("nom étranger accepté")
	}
	if c, _ := b.appel("GET", "journal", nil, func(q *http.Request) { q.Header.Del("X-Filtre-Web") }); c != 403 {
		t.Error("demande sans en-tête acceptée")
	}
	if c, _ := b.appel("OPTIONS", "etat", nil); c == 200 {
		t.Error("permission donnée à un autre site")
	}
}

func TestEssaisLimites(t *testing.T) {
	b := nouveau(t)
	b.installer()
	for i := 0; i < 5; i++ {
		b.appel("POST", "session", o{"code": "faux"})
	}
	if c, r := b.appel("POST", "session", o{"code": "Grenade-47"}); c != 429 || r["attente"].(float64) < 50 {
		t.Fatal(c, r)
	}
}

func TestCodeOublie(t *testing.T) {
	b := nouveau(t)
	s := b.installer()
	vieille := b.session
	if c, _ := b.appel("POST", "oubli", o{"secours": "AAAAA-AAAAA-AAAAA-AAAAA", "nouveau": "Figue-3301"}); c != 403 {
		t.Fatal(c)
	}
	c, r := b.appel("POST", "oubli", o{"secours": strings.ToLower(s), "nouveau": "Figue-3301"})
	if c != 200 || r["secours"] == s {
		t.Fatal(c, r)
	}
	b.session = vieille
	if c, _ := b.appel("POST", "secours", nil); c != 401 {
		t.Error("les anciennes sessions doivent être fermées")
	}
	if c, _ := b.appel("POST", "oubli", o{"secours": s, "nouveau": "Encore-4402"}); c != 403 {
		t.Error("le code de secours a servi deux fois")
	}
	if c, _ := b.appel("POST", "session", o{"code": "Figue-3301"}); c != 200 {
		t.Error("nouveau code refusé")
	}
	if c, _ := b.appel("POST", "session", o{"code": "Grenade-47"}); c != 403 {
		t.Error("ancien code accepté")
	}
}

func TestSessionQuiExpire(t *testing.T) {
	b := nouveau(t)
	b.installer()
	b.p.mu.Lock()
	b.p.jetons[b.session] = time.Now().Add(-time.Second)
	b.p.mu.Unlock()
	if c, _ := b.appel("POST", "secours", nil); c != 401 {
		t.Fatal(c)
	}
	b.installerDeNouveau()
	f := b.p.jetons[b.session]
	b.appel("GET", "etat", nil) // la page se rafraîchit toute seule : cela ne doit pas garder la session ouverte
	if !b.p.jetons[b.session].Equal(f) {
		t.Error("session prolongée par un simple rafraîchissement")
	}
}

func (b *banc) installerDeNouveau() {
	_, r := b.appel("POST", "session", o{"code": "Grenade-47"})
	b.session = r["session"].(string)
}

func TestDuree(t *testing.T) {
	f, err := duree("jour")
	if err != nil || f.Hour() != 0 || f.Before(time.Now()) || f.Sub(time.Now()) > 25*time.Hour {
		t.Fatal(f, err)
	}
	if _, err := duree(""); err == nil {
		t.Fatal("durée vide")
	}
}

func TestAdresseDeLaPersonneCachee(t *testing.T) {
	b := nouveau(t)
	b.installer()
	_ = b.p.Moteur.Changer(func(c *etat.Config) error {
		c.Alerte = &alerte.Lien{Relais: "https://exemple.com", Destinataire: "ami@exemple.com", PC: "PC", Jeton: "jeton-secret"}
		return nil
	})
	voir := func() string { _, r := b.appel("GET", "etat", nil); j, _ := json.Marshal(r); return string(j) }
	if s := voir(); !strings.Contains(s, "ami@exemple.com") || strings.Contains(s, "jeton-secret") {
		t.Error(s)
	}
	b.session = ""
	if s := voir(); strings.Contains(s, "ami@exemple.com") || !strings.Contains(s, "@exemple.com") || strings.Contains(s, "jeton-secret") {
		t.Error(s)
	}
}

func TestAutoriserAvecLeCode(t *testing.T) {
	b := nouveau(t)
	b.installer()
	_, _ = b.appel("POST", "activer", nil)
	b.session = ""
	n := len(b.p.Moteur.Lire().Sites)
	for _, x := range []o{{"hote": "www.youtube.com", "duree": "1h"}, {"hote": "www.youtube.com", "duree": "1h", "code": "Mauvais-1"},
		{"hote": "", "duree": "1h", "code": "Grenade-47"}, {"hote": "www.youtube.com", "duree": "15min", "code": "Grenade-47"}} {
		if c, r := b.appel("POST", "autoriser", x); c == 200 {
			t.Error(x, r)
		}
	}
	if len(b.p.Moteur.Lire().Sites) != n || b.p.Moteur.Decider("www.youtube.com").Ouvert {
		t.Fatal("ouvert sans le bon code")
	}
	for d, veut := range map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "toujours": 0} {
		c, r := b.appel("POST", "autoriser", o{"hote": "www.youtube.com", "duree": d, "code": "Grenade-47"})
		if c != 200 || r["nom"] != "youtube.com" || r["session"] != nil || !b.p.Moteur.Decider("m.youtube.com").Ouvert || b.p.Moteur.Decider("youtube.net").Ouvert {
			t.Fatal(d, c, r)
		}
		s := b.p.Moteur.Lire().Sites
		f := s[len(s)-1].Fin
		if len(s) != n+1 || (veut == 0) != (f == nil) || f != nil && (time.Until(*f) > veut || time.Until(*f) < veut-time.Minute) {
			t.Fatal(d, s)
		}
	}
	// un domaine très vaste : seulement l'adresse demandée
	if c, _ := b.appel("POST", "autoriser", o{"hote": "www.google.com", "duree": "1h", "code": "Grenade-47"}); c != 200 || !b.p.Moteur.Decider("www.google.com").Ouvert || b.p.Moteur.Decider("maps.google.com").Ouvert {
		t.Fatal("portée")
	}
	if c, _ := b.appel("GET", "journal", nil); c != 401 {
		t.Fatal("autoriser ne doit pas ouvrir de session")
	}
}

func TestProgrammesCoupes(t *testing.T) {
	b := nouveau(t)
	b.installer()
	const opera = `c:\opera\opera.exe`
	b.p.Coupes = func() ([]garde.Coupe, error) { return []garde.Coupe{{Chemin: opera, Nom: "Opera"}}, nil }
	applique := 0
	b.p.Appliquer = func() { applique++ }
	for _, x := range []string{`c:\chrome\chrome.exe`, `c:\inconnu.exe`, `c:\"x.exe`, ""} {
		if c, _ := b.appel("POST", "programmes", o{"chemin": x, "duree": "toujours"}); c != 400 {
			t.Error(x, c)
		}
	}
	if c, r := b.appel("POST", "programmes", o{"chemin": opera, "duree": "1h"}); c != 200 || !b.p.Moteur.ProgrammePermis(opera) || applique != 1 {
		t.Fatal(c, r)
	}
	if c, _ := b.appel("POST", "programmes", o{"chemin": opera, "fermer": true}); c != 200 || b.p.Moteur.ProgrammePermis(opera) {
		t.Fatal(c)
	}
}
