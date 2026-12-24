package main

import (
	"testing"
	"time"

	"filtreweb/internal/journal"
)

func TestTitres(t *testing.T) {
	for _, c := range []struct {
		titre, hote string
		veut        bool
	}{
		{"www.youtube.com - Google Chrome", "www.youtube.com", true}, {"www.youtube.com et 3 pages de plus - Profil 1 - Microsoft\u200b Edge", "www.youtube.com", true},
		{"fr.wikipedia.org – Google Chrome", "fr.wikipedia.org", true}, {"exemple.com est fermé - Mozilla Firefox", "exemple.com", true},
		{"YouTube - Google Chrome", "www.youtube.com", false}, {"Boîte de réception - mail.google.com", "mail.google.com", false}, {"", "a.com", false},
		{"Filtre web", "a.com", false}, {"w3.org - Google Chrome", "www.w3.org", true}, {"autre.w3.org - Google Chrome", "www.w3.org", false}, {"www.youtube.com.pirate.net - Google Chrome", "www.youtube.com", false},
	} {
		if titreMontre(c.titre, c.hote) != c.veut {
			t.Errorf("%q / %s", c.titre, c.hote)
		}
	}
	if !titreErreurFirefox("Problem loading page — Mozilla Firefox") || titreErreurFirefox("Problem loading page - Chrome") {
		t.Error("Firefox")
	}
}

func TestQuandProposer(t *testing.T) {
	n := time.Now()
	ev := func(h, nav string, g journal.Genre, pendant bool) []journal.Evenement {
		return []journal.Evenement{{Hote: h, Navigateur: nav, Genre: g, Pendant: pendant}}
	}
	var x tri
	verifier := func(quoi string, titres []string, f, b string) {
		t.Helper()
		if ff, bb := x.examiner(titres, n); ff != f || bb != b {
			t.Fatalf("%s : fenêtre %q, bulle %q", quoi, ff, bb)
		}
	}
	const chrome = "fr.wikipedia.org - Google Chrome"
	x.ajouter(ev("fr.wikipedia.org", "Chrome", journal.Element, true), n)
	verifier("titre pas encore changé", []string{"Nouvel onglet - Google Chrome"}, "", "")
	n = n.Add(time.Second)
	verifier("page bloquée, même un sous-domaine pendant l'usage d'un autre site", []string{chrome}, "fr.wikipedia.org", "")
	n = n.Add(5 * time.Second)
	x.ajouter(ev("fr.wikipedia.org", "Chrome", journal.Element, false), n)
	verifier("le navigateur réessaie tout seul", []string{chrome}, "", "")
	verifier("la personne est allée ailleurs", []string{"Claude - Google Chrome"}, "", "")
	x.ajouter(ev("fr.wikipedia.org", "Chrome", journal.Element, false), n)
	verifier("elle y revient", []string{chrome}, "fr.wikipedia.org", "")

	x = tri{}
	x.ajouter(ev("cdn.images.net", "Chrome", journal.Element, true), n)
	x.ajouter(ev("www.google.com", "Chrome", journal.Site, true), n)
	n = n.Add(6 * time.Second)
	verifier("morceaux d'une page ouverte : ni fenêtre ni bulle", []string{"Gmail - Google Chrome"}, "", "")
	x.ajouter(ev("www.lemonde.fr", "Chrome", journal.Site, false), n)
	n = n.Add(6 * time.Second)
	verifier("site ouvert dans un onglet caché", []string{"Nouvel onglet - Google Chrome"}, "", "www.lemonde.fr")

	x = tri{}
	x.ajouter(ev("lent.fr", "Chrome", journal.Site, false), n)
	n = n.Add(8 * time.Second)
	verifier("navigateur lent : une bulle d'abord", nil, "", "lent.fr")
	n = n.Add(8 * time.Second)
	verifier("puis la fenêtre quand la page se montre", []string{"lent.fr - Google Chrome"}, "lent.fr", "")
	x.ajouter(ev("vieux.fr", "Chrome", journal.Site, false), n)
	n = n.Add(25 * time.Second)
	verifier("trop tard", []string{"lent.fr - Google Chrome"}, "", "")

	x = tri{}
	x.ajouter(ev("www.lemonde.fr", "Firefox", journal.Site, false), n)
	verifier("Firefox", []string{"Problem loading page — Mozilla Firefox"}, "www.lemonde.fr", "")
	x.ajouter(append(ev("a.com", "Chrome", journal.Site, false), ev("b.com", "Chrome", journal.Site, false)...), n)
	verifier("deux à la fois", []string{"b.com - Google Chrome", "a.com - Google Chrome"}, "b.com", "")

	// Le site arrive au milieu de ce que le navigateur appelle de lui-même.
	x = tri{}
	for _, h := range []string{"a.gstatic.com", "exemple.net", "b.gstatic.com", "c.gstatic.com", "d.gstatic.com"} {
		x.ajouter(ev(h, "Chrome", journal.GenreDe(h), true), n)
	}
	verifier("au milieu des autres", []string{"exemple.net - Google Chrome"}, "exemple.net", "")
	if len(x.suspects) != 4 || x.suspects[0].Hote != "a.gstatic.com" || x.suspects[3].Hote != "d.gstatic.com" {
		t.Fatal(x.suspects)
	}
}
