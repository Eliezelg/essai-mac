package etat

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"filtreweb/internal/coffre"
)

func TestEnregistrementEtReprise(t *testing.T) {
	f := filepath.Join(t.TempDir(), "r.json")
	m, err := Ouvrir(f)
	if err != nil {
		t.Fatal(err)
	}
	_ = m.Changer(func(c *Config) error { c.Actif, c.Code = true, coffre.Empreinte{Cle: []byte("x")}; return nil })
	if _, err := m.Autoriser("", []string{"a.com"}, nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Autoriser("", []string{"b.com"}, nil, "", nil); err != nil {
		t.Fatal(err)
	}
	m, err = Ouvrir(f)
	if err != nil || !m.Decider("www.b.com").Ouvert || m.Decider("c.com").Ouvert {
		t.Fatal(err, "relecture")
	}
	// fichier abîmé (coupure de courant) : la copie de sûreté garde le filtre en route
	for _, s := range []string{"", "{", "null", "[]", "{}"} {
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		m, _ = Ouvrir(f)
		if !m.Lire().Actif || m.Decider("c.com").Ouvert || !m.Decider("a.com").Ouvert {
			t.Fatalf("fichier %q : filtre perdu", s)
		}
	}
}

func TestEcheanceEtEntretien(t *testing.T) {
	m, _ := Ouvrir("")
	n := time.Now()
	m.Maintenant = func() time.Time { return n }
	_ = m.Changer(func(c *Config) error { c.Actif, c.Code = true, coffre.Empreinte{Cle: []byte("x")}; return nil })
	fin := n.Add(time.Hour)
	_, _ = m.Autoriser("", []string{"a.com"}, nil, "", &fin)
	if !m.Decider("a.com").Ouvert {
		t.Fatal("fermé trop tôt")
	}
	n = fin
	if m.Decider("a.com").Ouvert {
		t.Fatal("ouvert après l'échéance")
	}
	for _, h := range []string{"update.googleapis.com", "msedge.b.tlu.dl.delivery.mp.microsoft.com", "aus5.mozilla.org", "r3---sn.gvt1.com"} {
		if d := m.Decider(h); !d.Ouvert || d.Raison != ParEntretien {
			t.Errorf("%s : mise à jour bloquée", h)
		}
	}
	if m.Decider("microsoft.com").Ouvert || m.Decider("www.mozilla.org").Ouvert {
		t.Error("l'entretien ouvre des sites")
	}
}

func TestExclusionPuisOuverture(t *testing.T) {
	m, _ := Ouvrir("")
	_ = m.Changer(func(c *Config) error { c.Actif, c.Code = true, coffre.Empreinte{Cle: []byte("x")}; return nil })
	_, _ = m.Autoriser("Modèle", []string{"googleapis.com"}, []string{"storage.googleapis.com"}, "x", nil)
	if m.Decider("storage.googleapis.com").Ouvert {
		t.Fatal("exclusion ignorée")
	}
	_, _ = m.Autoriser("", []string{"=storage.googleapis.com"}, nil, "", nil)
	if !m.Decider("storage.googleapis.com").Ouvert {
		t.Fatal("l'administrateur ne peut pas ouvrir une exclusion")
	}
}

type temoin struct {
	e      []string
	actif  bool
	existe bool
}

func (t *temoin) Lire() ([]string, bool, bool) { return t.e, t.actif, t.existe }
func (t *temoin) Ecrire(e, p string, a bool) error {
	t.e, t.actif, t.existe = []string{e, p}, a, true
	return nil
}

// Un administrateur modifie ou efface les réglages, service arrêté : le filtre reprend sa bonne copie, ou se ferme.
func TestReglagesTouchesDeLExterieur(t *testing.T) {
	const pirate = `{"version":1,"actif":false,"sites":[{"id":"1","nom":"x","domaines":["youtube.com"]}]}`
	monter := func() (string, string, *temoin) {
		d := t.TempDir()
		f, c, te := filepath.Join(d, "r.json"), filepath.Join(d, "copie", "r.json"), &temoin{}
		m, err := OuvrirAvecTemoin(f, c, te)
		if err != nil || m.Clos() || m.Altere() {
			t.Fatal(err)
		}
		_ = m.Changer(func(c *Config) error { c.Code = coffre.Empreinte{Cle: []byte("x")}; c.Actif = true; return nil })
		_, _ = m.Autoriser("", []string{"a.com"}, nil, "", nil)
		_, _ = m.Autoriser("", []string{"b.com"}, nil, "", nil)
		return f, c, te
	}
	verifier := func(nom string, m *Moteur, sites, clos, altere bool) {
		t.Helper()
		if m.Decider("youtube.com").Ouvert {
			t.Errorf("%s : filtre ouvert", nom)
		}
		if m.Decider("a.com").Ouvert != sites || m.Clos() != clos || m.Altere() != altere {
			t.Errorf("%s : sites %v, clos %v, altéré %v", nom, m.Decider("a.com").Ouvert, m.Clos(), m.Altere())
		}
		if !m.Decider("update.googleapis.com").Ouvert {
			t.Errorf("%s : mises à jour coupées", nom)
		}
	}
	f, c, te := monter()
	m, _ := OuvrirAvecTemoin(f, c, te)
	verifier("rien touché", m, true, false, false)

	_ = os.WriteFile(f, []byte(pirate), 0o600)
	m, _ = OuvrirAvecTemoin(f, c, te)
	verifier("principal modifié", m, true, false, true)
	m, _ = OuvrirAvecTemoin(f, c, te)
	verifier("après réparation", m, true, false, false)

	os.Remove(f)
	os.Remove(f + ".bak")
	m, _ = OuvrirAvecTemoin(f, c, te)
	verifier("dossier effacé", m, true, false, true)
	if !m.Decider("b.com").Ouvert {
		t.Error("le troisième exemplaire doit être à jour")
	}

	_ = os.WriteFile(f, []byte(pirate), 0o600)
	os.Remove(f + ".bak")
	*te = temoin{}
	m, _ = OuvrirAvecTemoin(f, c, te)
	verifier("témoin effacé et principal modifié", m, true, false, true)

	for _, x := range []string{f, f + ".bak", c} {
		_ = os.WriteFile(x, []byte(pirate), 0o600)
	}
	m, _ = OuvrirAvecTemoin(f, c, te)
	verifier("tout modifié", m, false, true, true)
	fin := time.Now().Add(time.Hour)
	_ = m.Changer(func(c *Config) error { c.PauseFin = &fin; return nil })
	m, _ = OuvrirAvecTemoin(f, c, te)
	verifier("clos, relancé", m, false, true, false)
	_ = m.Changer(func(c *Config) error { c.Code = coffre.Empreinte{Cle: []byte("y")}; c.PauseFin = nil; return nil })
	_, _ = m.Autoriser("", []string{"a.com"}, nil, "", nil)
	verifier("réinstallé", m, true, false, false)

	// pendant que le service tourne
	_ = os.WriteFile(f, []byte(pirate), 0o600)
	if !m.Controler() || m.Controler() {
		t.Error("modification à chaud non réparée")
	}
	os.Remove(c)
	if !m.Controler() {
		t.Error("copie effacée non remise")
	}
}

// La première version n'avait pas de témoin : ses réglages sont repris tels quels.
func TestRepriseDeLaPremiereVersion(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "r.json")
	m, _ := Ouvrir(f)
	_ = m.Changer(func(c *Config) error { c.Code = coffre.Empreinte{Cle: []byte("x")}; c.Actif = true; return nil })
	_, _ = m.Autoriser("", []string{"a.com"}, nil, "", nil)
	te := &temoin{}
	m, err := OuvrirAvecTemoin(f, filepath.Join(d, "copie", "r.json"), te)
	if err != nil || m.Altere() || m.Clos() || !m.Decider("a.com").Ouvert || m.Lire().Code.Vide() || !te.existe || !te.actif {
		t.Fatal(err, m.Altere(), m.Clos(), te)
	}
}

// Un site ajouté par une version d'avant garde les exclusions de l'époque : celles d'aujourd'hui valent aussi.
func TestExclusionsNouvellesDuModele(t *testing.T) {
	m, _ := Ouvrir("")
	_ = m.Changer(func(c *Config) error { c.Actif, c.Code = true, coffre.Empreinte{Cle: []byte("x")}; return nil })
	_, _ = m.Autoriser("Gmail", []string{"mail.google.com", "googleusercontent.com", "googleapis.com"}, []string{"translate.googleusercontent.com"}, "gmail", nil)
	for h, veut := range map[string]bool{"mail-attachment.googleusercontent.com": true, "4.3.2.1.bc.googleusercontent.com": false, "us-east1-storage.googleapis.com": false, "translate.googleusercontent.com": false} {
		if m.Decider(h).Ouvert != veut {
			t.Errorf("%s : ouvert=%v", h, !veut)
		}
	}
	// l'administrateur garde le dernier mot
	_, _ = m.Autoriser("", []string{"=4.3.2.1.bc.googleusercontent.com"}, nil, "", nil)
	if !m.Decider("4.3.2.1.bc.googleusercontent.com").Ouvert {
		t.Error("ouverture de l'administrateur refusée")
	}
}
