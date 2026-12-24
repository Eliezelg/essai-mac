package journal

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestJournal(t *testing.T) {
	f := filepath.Join(t.TempDir(), "j.json")
	j := Ouvrir(f)
	n := time.Now()
	j.Maintenant = func() time.Time { return n }
	j.Noter("vieux.com", "", "")
	n = n.Add(31 * 24 * time.Hour)
	for i := 0; i < 3; i++ {
		n = n.Add(time.Second)
		j.Noter("www.a.com", "Chrome", "")
	}
	j.Noter("www.a.com", "Edge", "")
	if err := j.Enregistrer(); err != nil {
		t.Fatal(err)
	}
	l := Ouvrir(f).Lignes()
	if len(l) != 1 || l[0].Fois != 4 || len(l[0].Navigateurs) != 2 || l[0].Genre != Site {
		t.Fatalf("%+v", l)
	}
	e, d := j.Depuis(4)
	if len(e) != 1 || d != 5 {
		t.Fatal(e, d)
	}
	if e, _ := j.Depuis(999); len(e) != 4 {
		t.Fatal("numéro d'un service précédent, ou blocage ancien montré sans le code")
	}
	for i := 0; i < maxLignes+50; i++ {
		n = n.Add(time.Millisecond)
		j.Noter(fmt.Sprintf("x%d.com", i), "", "")
	}
	if len(j.Lignes()) > maxLignes {
		t.Fatal("journal sans limite")
	}
}

func TestAttendre(t *testing.T) {
	j := Ouvrir("")
	j.Attendre(context.Background(), 5) // numéro d'un autre service : réponse immédiate
	go func() { time.Sleep(20 * time.Millisecond); j.Noter("a.com", "", "") }()
	ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	defer fin()
	j.Attendre(ctx, 0)
	if e, _ := j.Depuis(0); len(e) != 1 || ctx.Err() != nil {
		t.Fatal("blocage non annoncé")
	}
}

func TestAppelsDuNavigateur(t *testing.T) {
	for h, g := range map[string]Genre{"www.google.com": Element, "www.bing.com": Element, "www.lemonde.fr": Site, "cdn.exemple.fr": Element} {
		if GenreDe(h) != g {
			t.Errorf("%s : %s", h, GenreDe(h))
		}
	}
}
