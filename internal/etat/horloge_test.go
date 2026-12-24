package etat

import (
	"path/filepath"
	"testing"
	"time"

	"filtreweb/internal/coffre"
)

func TestReculerLHeureNeProlongeRien(t *testing.T) {
	d := t.TempDir()
	mur, ecoule := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC), time.Duration(0)
	ouvrir := func() *Moteur {
		m, _ := Ouvrir(filepath.Join(d, "r.json"))
		m.Horloge = filepath.Join(d, "horloge.txt")
		m.Maintenant, m.Ecoule = func() time.Time { return mur }, func() time.Duration { return ecoule }
		m.SurveillerHorloge()
		return m
	}
	passer := func(m *Moteur, x time.Duration) {
		mur, ecoule = mur.Add(x), ecoule+x
		m.SurveillerHorloge()
	}
	m := ouvrir()
	_ = m.Changer(func(c *Config) error { c.Actif, c.Code = true, coffre.Empreinte{Cle: []byte("x")}; return nil })
	ouvert := func() bool { return m.Decider("a.com").Ouvert }
	une := func() { f := mur.Add(time.Hour); _, _ = m.Autoriser("", []string{"a.com"}, nil, "", &f) }

	une()
	passer(m, 50*time.Minute)
	mur = mur.Add(-10 * time.Hour) // heure reculée à la main
	if m.SurveillerHorloge() == 0 || !ouvert() {
		t.Fatal("recul non vu, ou fermé trop tôt")
	}
	passer(m, 9*time.Minute)
	if !ouvert() {
		t.Fatal("la durée restante a changé")
	}
	passer(m, 2*time.Minute)
	if ouvert() {
		t.Fatal("ouverture prolongée en reculant l'heure")
	}
	// beaucoup de petits reculs
	une()
	for i := 0; i < 130; i++ {
		passer(m, 30*time.Second)
		mur = mur.Add(-25 * time.Second)
		m.SurveillerHorloge()
	}
	if ouvert() {
		t.Fatal("ouverture prolongée par petits reculs")
	}
	// ordinateur éteint, heure reculée, puis redémarré
	une()
	passer(m, 50*time.Minute)
	mur, ecoule = mur.Add(-5*time.Hour), 0
	m = ouvrir()
	passer(m, 9*time.Minute)
	if !ouvert() {
		t.Fatal("ouverture perdue au redémarrage")
	}
	passer(m, 3*time.Minute)
	if ouvert() {
		t.Fatal("ouverture prolongée par un redémarrage")
	}
	// redémarrage ordinaire : l'heure de fin ne bouge pas
	une()
	passer(m, 30*time.Minute)
	mur, ecoule = mur.Add(10*time.Minute), 0
	if m = ouvrir(); !ouvert() {
		t.Fatal("ouverture perdue")
	}
	passer(m, 21*time.Minute)
	if ouvert() {
		t.Fatal("le temps d'arrêt doit compter")
	}
}

func TestProgrammePermis(t *testing.T) {
	m, _ := Ouvrir("")
	n := time.Now()
	m.Maintenant = func() time.Time { return n }
	_ = m.Changer(func(c *Config) error { c.Code = coffre.Empreinte{Cle: []byte("x")}; return nil })
	f := n.Add(time.Hour)
	_ = m.PermettreProgramme(`C:\X\Opera.exe`, true, &f)
	if !m.ProgrammePermis(`c:\x\opera.exe`) || m.ProgrammePermis(`c:\y\opera.exe`) {
		t.Fatal()
	}
	n = f
	if m.ProgrammePermis(`c:\x\opera.exe`) {
		t.Fatal("échéance")
	}
	if m.Menage(); len(m.Lire().Programmes) != 0 {
		t.Fatal("ménage")
	}
}
