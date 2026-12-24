package garde

import (
	"encoding/json"
	"errors"
	"testing"
)

type faux struct {
	v       map[string]Valeur
	regles  map[string]bool
	poses   int
	enCours []string
	infos   map[string]Infos
	avant   Avant
	refuse  bool
	muet    bool
}

func (f *faux) Lire(c, n string) (Valeur, bool, error) { v, ok := f.v[c+"|"+n]; return v, ok, nil }
func (f *faux) Ecrire(c, n string, v Valeur) error     { f.v[c+"|"+n] = v; return nil }
func (f *faux) Supprimer(c, n string) error            { delete(f.v, c+"|"+n); return nil }
func (f *faux) SupprimerSiVide(string) error           { return nil }
func (f *faux) Bloquer(p string) error {
	f.poses++
	if f.refuse {
		return errors.New("refusé")
	}
	f.regles[cleChemin(p)] = true
	return nil
}
func (f *faux) Debloquer(p string) error { delete(f.regles, cleChemin(p)); return nil }
func (f *faux) Bloques() (map[string]bool, error) {
	if f.muet {
		return map[string]bool{}, nil
	}
	return f.regles, nil
}
func (f *faux) ToutRetirer() error { f.regles = map[string]bool{}; return nil }
func (f *faux) Actif() bool        { return true }
func (f *faux) Installes() []string {
	return []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`}
}
func (f *faux) EnCours() []string    { return f.enCours }
func (f *faux) Infos(p string) Infos { return f.infos[p] }

func monter() (*faux, *Garde) {
	f := &faux{v: map[string]Valeur{}, regles: map[string]bool{}, infos: map[string]Infos{}, avant: Avant{}}
	return f, &Garde{Registre: f, Parefeu: f, Machine: f, Port: func() int { return 47812 }, Voulu: func() bool { return true },
		LireAvant: func() Avant { return f.avant }, GarderAvant: func(a Avant) error { f.avant = a; return nil }}
}

func TestPolitiquesPoseesPuisRendues(t *testing.T) {
	f, g := monter()
	perso := Valeur{Texte: `{"ProxyMode":"direct"}`}
	f.v[`SOFTWARE\Policies\Microsoft\Edge|ProxySettings`] = perso
	g.Tour()
	var r map[string]string
	if json.Unmarshal([]byte(f.v[`SOFTWARE\Policies\Google\Chrome|ProxySettings`].Texte), &r) != nil || r["ProxyMode"] != "fixed_servers" || r["ProxyServer"] != "127.0.0.1:47812" {
		t.Fatal(f.v)
	}
	if v := f.v[`SOFTWARE\Policies\Mozilla\Firefox\Proxy|Locked`]; !v.Entier || v.Nombre != 1 {
		t.Fatal(v)
	}
	// quelqu'un efface le réglage : il revient
	delete(f.v, `SOFTWARE\Policies\Google\Chrome|ProxySettings`)
	if g.Verifier()[0].Etat != "echec" {
		t.Fatal("absence non vue")
	}
	g.Tour()
	if g.Verifier()[0].Etat != "ok" {
		t.Fatal("réglage non remis")
	}
	if err := g.Retirer(); err != nil {
		t.Fatal(err)
	}
	if len(f.v) != 1 || f.v[`SOFTWARE\Policies\Microsoft\Edge|ProxySettings`] != perso || len(f.regles) != 0 {
		t.Fatalf("reste : %v %v", f.v, f.regles)
	}
}

func TestSeulsLesNavigateursSontBloques(t *testing.T) {
	f, g := monter()
	laisser := map[string]Infos{
		`C:\Windows\System32\svchost.exe`:                                     {},
		`C:\Program Files (x86)\Microsoft\EdgeUpdate\MicrosoftEdgeUpdate.exe`: {"Microsoft Edge Update", "msedgeupdate.exe"},
		`C:\Program Files (x86)\Microsoft\EdgeWebView\msedgewebview2.exe`:     {"Microsoft Edge WebView2", "msedgewebview2.exe"},
		`C:\Program Files\Mozilla Firefox\updater.exe`:                        {"Firefox Software Updater", "updater.exe"},
		`C:\Program Files (x86)\Google\GoogleUpdater\updater.exe`:             {"Google Updater", "updater.exe"},
		`C:\Users\x\AppData\Local\Programs\Microsoft VS Code\Code.exe`:        {"Visual Studio Code", "electron.exe"},
		`C:\Program Files\Windows Defender\MsMpEng.exe`:                       {"Antimalware Service Executable", "MsMpEng.exe"},
		`C:\Users\x\AppData\Local\Microsoft\OneDrive\OneDrive.exe`:            {"Microsoft OneDrive", "OneDrive.exe"},
	}
	fermer := map[string]Infos{
		`E:\FirefoxPortable\App\Firefox64\firefox.exe`:       {},
		`C:\Users\x\Desktop\Tor Browser\Browser\firefox.exe`: {"Tor Browser", "firefox.exe"},
		`D:\outils\calculette.exe`:                           {"Google Chrome", "chrome.exe"}, // renommé
		`C:\Users\x\AppData\Local\Programs\Opera\opera.exe`:  {"Opera Internet Browser", "opera.exe"},
		`C:\Users\x\AppData\Local\Yandex\browser.exe`:        {"Yandex", "browser.exe"},
	}
	for _, m := range []map[string]Infos{laisser, fermer} {
		for p, i := range m {
			f.enCours = append(f.enCours, p)
			f.infos[p] = i
		}
	}
	g.Guetter()
	for p := range laisser {
		if f.regles[cleChemin(p)] {
			t.Errorf("%s ne doit pas être bloqué", p)
		}
	}
	for p := range fermer {
		if !f.regles[cleChemin(p)] {
			t.Errorf("%s doit être bloqué", p)
		}
	}
	n := f.poses
	for i := 0; i < 10; i++ {
		g.Guetter()
	}
	if f.poses != n {
		t.Error("règles posées en double")
	}
	// une règle effacée à la main revient au tour suivant, et cela se sait
	var su []string
	g.Altere = func(q string) { su = append(su, q) }
	g.Tour()
	delete(f.regles, cleChemin(`D:\outils\calculette.exe`))
	g.Tour()
	g.Tour()
	if len(su) != 1 || su[0] != "parefeu" {
		t.Error("retrait de règle signalé : ", su)
	}
	if !f.regles[cleChemin(`D:\outils\calculette.exe`)] {
		t.Error("règle non remise")
	}
}

func TestParefeuIllisibleOuRefus(t *testing.T) {
	f, g := monter()
	f.muet = true
	for i := 0; i < 5; i++ {
		g.Tour()
	}
	if f.poses != 1 {
		t.Fatalf("%d règles empilées", f.poses)
	}
	f, g = monter()
	f.refuse = true
	g.Tour()
	p := g.Verifier()
	if p[len(p)-1].Etat != "echec" {
		t.Fatal(p)
	}
}

func TestRienSiNonVoulu(t *testing.T) {
	f, g := monter()
	g.Voulu = func() bool { return false }
	g.Tour()
	g.Guetter()
	if len(f.v)+f.poses != 0 {
		t.Fatal("la garde agit alors que le filtre n'est pas en route")
	}
}

func TestParefeuQuiCoupeLeLocal(t *testing.T) {
	f, g := monter()
	g.EssaiLocal = func() bool { return false }
	g.Remettre()
	if f.poses != 0 || len(f.v) == 0 || g.Verifier()[1].Etat != "attention" {
		t.Fatal(f.poses, len(f.v), g.Verifier())
	}
}

// Service relancé : ce qui a été retiré pendant l'arrêt est remis et signalé ; ce qui est en place n'est jamais ôté.
func TestReprise(t *testing.T) {
	f, g := monter()
	g.Tour()
	var su []string
	neuf := func() *Garde {
		_, n := monter()
		n.Registre, n.Parefeu, n.Machine, n.LireAvant, n.GarderAvant = f, f, f, g.LireAvant, g.GarderAvant
		su, n.Altere = nil, func(q string) { su = append(su, q) }
		return n
	}
	p := f.poses
	neuf().reprendre()
	if len(su) != 0 || f.poses != p {
		t.Fatal("reprise simple : ", su, f.poses-p)
	}
	delete(f.v, `SOFTWARE\Policies\Google\Chrome|ProxySettings`)
	f.regles = map[string]bool{}
	neuf().reprendre()
	if len(su) != 2 || len(f.regles) == 0 || !PolitiquesEnPlace(f, 47812)["Chrome"] {
		t.Fatal("altération : ", su, f.regles)
	}
}

// Réglages perdus alors que nos politiques sont encore là, puis réinstallation : la désinstallation doit tout enlever.
func TestNosPropresPolitiquesNeReviennentPas(t *testing.T) {
	f, g := monter()
	g.Tour()
	posees := len(f.v)
	f.avant = Avant{}
	g.Tour()
	if err := RetirerPolitiques(f, f.avant); err != nil || posees != 7 || len(f.v) != 0 {
		t.Fatal(err, posees, f.v)
	}
	// des réglages déjà enregistrés avec cette erreur sont corrigés aussi
	g.Tour()
	for _, p := range politiques(47812) {
		b, _ := json.Marshal(p.valeur)
		f.avant[repere(p)] = b
	}
	if err := RetirerPolitiques(f, f.avant); err != nil || len(f.v) != 0 {
		t.Fatal(err, f.v)
	}
	// un autre proxy local, choisi par la personne, lui est rendu
	perso := Valeur{Texte: `{"ProxyMode":"fixed_servers","ProxyServer":"127.0.0.1:8888"}`}
	f.v[`SOFTWARE\Policies\Google\Chrome|ProxySettings`], f.avant = perso, Avant{}
	g.Tour()
	if err := RetirerPolitiques(f, f.avant); err != nil || len(f.v) != 1 || f.v[`SOFTWARE\Policies\Google\Chrome|ProxySettings`] != perso {
		t.Fatal(err, f.v)
	}
}

func TestProgrammePermis(t *testing.T) {
	f, g := monter()
	const o = `C:\Opera\opera.exe`
	f.enCours = []string{o, `C:\Program Files\Google\Chrome\Application\chrome.exe`}
	permis, alteres := false, 0
	g.Permis = func(string) bool { return permis }
	g.Altere = func(string) { alteres++ }
	g.Tour()
	g.Tour()
	c, _ := g.Coupes()
	if !f.regles[cleChemin(o)] || len(c) != 1 || !c[0].EnCours {
		t.Fatal(f.regles, c)
	}
	permis = true
	g.Tour()
	g.Tour()
	if f.regles[cleChemin(o)] || len(f.regles) != 1 {
		t.Fatal("seul le programme permis doit être libéré", f.regles)
	}
	permis = false
	g.Guetter()
	if !f.regles[cleChemin(o)] || alteres != 0 {
		t.Fatal("pas refermé à l'échéance, ou fausse alerte", alteres)
	}
}

// Un navigateur coupé puis fermé doit pouvoir être libéré, et recoupé, sans être relancé.
func TestProgrammePermisArrete(t *testing.T) {
	f, g := monter()
	const o = `C:\Opera\opera.exe`
	permis := false
	g.Permis = func(string) bool { return permis }
	f.enCours = []string{o}
	g.Tour()
	f.enCours = nil
	permis = true
	g.Tour()
	if f.regles[cleChemin(o)] {
		t.Fatal("programme arrêté : toujours coupé")
	}
	permis = false
	g.Tour()
	if !f.regles[cleChemin(o)] {
		t.Fatal("programme arrêté : pas recoupé")
	}
}
