package alerte

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type recu struct{ Jeton, Genre, ID string }

func relais(t *testing.T, code *int) (*httptest.Server, *[]recu) {
	var r []recu
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if *code != 200 {
			w.WriteHeader(*code)
			return
		}
		var x recu
		_ = json.NewDecoder(q.Body).Decode(&x)
		r = append(r, x)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(s.Close)
	return s, &r
}

func TestSignauxGardesPuisEnvoyesUneFois(t *testing.T) {
	code := 502
	s, r := relais(t, &code)
	b, l, ctx := &Boite{Dossier: t.TempDir() + "/alertes"}, &Lien{Relais: s.URL, Jeton: "id.secret"}, context.Background()
	for _, g := range []Genre{Arret, Secours} {
		if _, err := b.Deposer(g); err != nil {
			t.Fatal(err)
		}
	}
	if b.Vider(ctx, l) == nil || b.EnAttente() != 2 || len(b.Historique()) != 0 {
		t.Fatal("un signal non parti doit rester en attente")
	}
	code = 200
	if err := b.Vider(ctx, l); err != nil || b.EnAttente() != 0 {
		t.Fatal(err)
	}
	_ = b.Vider(ctx, l)
	if len(*r) != 2 || (*r)[0].Genre != "arret" || (*r)[1].Genre != "secours" || (*r)[0].Jeton != "id.secret" || (*r)[0].ID == "" {
		t.Fatal(*r)
	}
	if h := b.Historique(); len(h) != 2 || h[0].Genre != Secours {
		t.Fatal(h)
	}
	code = http.StatusGone
	_, _ = b.Deposer(Arret)
	if b.Vider(ctx, l) != ErrPlusInscrit {
		t.Fatal("retrait de la personne non vu")
	}
}

func TestSansPersonneRienNePart(t *testing.T) {
	code := 200
	s, r := relais(t, &code)
	b := &Boite{Dossier: t.TempDir()}
	for _, l := range []*Lien{nil, {Relais: s.URL}, {Relais: s.URL, Jeton: "x.y", Perdu: true}} {
		_, _ = b.Deposer(Coupure)
		if err := b.Vider(context.Background(), l); err != nil || b.EnAttente() != 0 {
			t.Fatal(err)
		}
	}
	if len(*r) != 0 || len(b.Historique()) != 3 {
		t.Fatal(*r, b.Historique())
	}
}

func TestLireRelais(t *testing.T) {
	if a, c, err := LireRelais(" https://exemple.com/#cle "); a != "https://exemple.com" || c != "cle" || err != nil {
		t.Fatal(a, c, err)
	}
	for _, s := range []string{"", "exemple.com", "https://exemple.com", "http://exemple.com/#cle", "https://moi:secret@exemple.com/#cle"} {
		if _, _, err := LireRelais(s); err == nil {
			t.Error(s)
		}
	}
}
