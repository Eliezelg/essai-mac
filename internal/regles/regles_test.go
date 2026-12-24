package regles

import (
	"strings"
	"testing"
)

func jeu(ids ...string) *Jeu {
	j := NouveauJeu()
	for _, id := range ids {
		m, ok := ModeleParID(id)
		if !ok {
			panic(id)
		}
		for _, d := range m.Domaines {
			j.Ouvrir(d, m.Nom)
		}
		for _, d := range m.Exclusions {
			j.Exclure(d)
		}
	}
	return j
}

func TestLire(t *testing.T) {
	for _, c := range []struct{ in, out string }{
		{"exemple.com", "exemple.com"}, {" HTTPS://WWW.Exemple.com/page?a=1#b ", "www.exemple.com"},
		{"*.exemple.com", "exemple.com"}, {"=mail.exemple.com", "=mail.exemple.com"}, {"exemple.com:8443", "exemple.com"},
		{"http://192.168.1.1/admin", "=192.168.1.1"}, {"[::1]", "=::1"}, {"www.exemple.com.", "www.exemple.com"},
		{"élève.fr", "xn--lve-6lad.fr"}, {"monsite.github.io", "monsite.github.io"},
	} {
		r, err := Lire(c.in)
		if c.in == "élève.fr" {
			if err != nil || len(r) < 10 || r[:4] != "xn--" {
				t.Errorf("%q → %q %v", c.in, r, err)
			}
			continue
		}
		if err != nil || r != c.out {
			t.Errorf("%q → %q %v, attendu %q", c.in, r, err, c.out)
		}
	}
	for _, s := range []string{"", "  ", "com", "co.il", ".com", "localhost", "a b.com", "http://", "exemple..com", "*", "*.*", "javascript:alert(1)", "org.uk", "<script>.com"} {
		if r, err := Lire(s); err == nil {
			t.Errorf("%q accepté : %q", s, r)
		}
	}
}

func TestPrecision(t *testing.T) {
	j := NouveauJeu()
	j.Ouvrir("exemple.com", "a")
	j.Exclure("prive.exemple.com")
	j.Ouvrir("=ok.prive.exemple.com", "b")
	for h, veut := range map[string]bool{
		"exemple.com": true, "www.exemple.com": true, "a.b.exemple.com": true, "prive.exemple.com": false,
		"x.prive.exemple.com": false, "ok.prive.exemple.com": true, "x.ok.prive.exemple.com": false,
		"mauvaisexemple.com": false, "exemple.com.pirate.net": false, "com": false, "": false,
	} {
		if _, ok := j.Chercher(h); ok != veut {
			t.Errorf("%s : %v", h, ok)
		}
	}
	j.Ouvrir("prive.exemple.com", "admin")
	if _, ok := j.Chercher("x.prive.exemple.com"); !ok {
		t.Error("l'ouverture de l'administrateur doit l'emporter à précision égale")
	}
	j.Exclure("prive.exemple.com")
	if _, ok := j.Chercher("x.prive.exemple.com"); !ok {
		t.Error("une exclusion ne doit pas remplacer une ouverture")
	}
}

func TestModeles(t *testing.T) {
	j := jeu("claude", "gmail", "drive")
	for _, h := range []string{
		"claude.ai", "bridge.claudeusercontent.com", "api.anthropic.com", "platform.claude.com", "assets-proxy.anthropic.com", "newassets.hcaptcha.com",
		"mail.google.com", "accounts.google.com", "drive.google.com", "docs.google.com", "drive.usercontent.google.com",
		"ssl.gstatic.com", "lh3.googleusercontent.com", "mail-attachment.googleusercontent.com", "people-pa.clients6.google.com",
		"doc-0k-1c-docs.googleusercontent.com", "lh7-rt.googleusercontent.com", "ci3.googleusercontent.com", "drive-thirdparty.googleusercontent.com",
		"www.googleapis.com", "content.googleapis.com", "drive.googleapis.com", "gmail.googleapis.com", "clients6.google.com",
		"0.client-channel.google.com", "content-people-pa.googleapis.com", "ogs.google.com",
	} {
		if _, ok := j.Chercher(h); !ok {
			t.Errorf("%s devrait être ouvert", h)
		}
	}
	for _, h := range []string{
		"google.com", "www.google.com", "news.google.com", "images.google.com", "translate.google.com", "maps.google.com",
		"play.google.com", "meet.google.com", "sites.google.com", "gemini.google.com", "youtube.com", "www.youtube.com",
		"youtube.googleapis.com", "storage.googleapis.com", "x.storage.googleapis.com", "encrypted-tbn0.gstatic.com",
		"bc.googleusercontent.com", "4.3.2.1.bc.googleusercontent.com",
		"us-east1-storage.googleapis.com", "seau.us-central1-storage.googleapis.com", "storage.europe-west4.rep.googleapis.com",
		"seau.storage.eu.rep.googleapis.com", "x-dot-us-west1.notebooks.googleusercontent.com", "x.dataproc.googleusercontent.com",
		"translate.googleusercontent.com", "webcache.googleusercontent.com", "youtubei.googleapis.com", "i.ytimg.com",
		"googlevideo.com", "www.apple.com", "stripe.com", "dashboard.stripe.com", "cloudflare.com",
		"wikipedia.org", "claude.ai.exemple.com", "notclaude.ai",
	} {
		if par, ok := j.Chercher(h); ok {
			t.Errorf("%s devrait être fermé (ouvert par %s)", h, par)
		}
	}
}

func TestMeet(t *testing.T) {
	j := jeu("meet")
	for _, h := range []string{"meet.google.com", "stream.meet.google.com", "meetings.googleapis.com", "hangouts.googleapis.com", "hangouts.clients6.google.com",
		"accounts.google.com", "fonts.gstatic.com", "lh3.googleusercontent.com", "meet.turns.goog", "workspace.turns.goog"} {
		if _, ok := j.Chercher(h); !ok {
			t.Errorf("%s devrait être ouvert", h)
		}
	}
	for _, h := range []string{"www.google.com", "play.google.com", "mail.google.com", "chat.google.com", "www.youtube.com", "storage.googleapis.com", "turns.goog"} {
		if _, ok := j.Chercher(h); ok {
			t.Errorf("%s devrait être fermé", h)
		}
	}
}

func TestModelesValides(t *testing.T) {
	for _, m := range Modeles {
		for _, d := range append(append([]string{}, m.Domaines...), m.Exclusions...) {
			if strings.HasPrefix(d, "*-") {
				d = d[2:] // motif d'exclusion : le reste s'écrit comme un domaine
			}
			if r, err := Lire(d); err != nil || r != d {
				t.Errorf("%s : règle %q mal écrite (%q %v)", m.ID, d, r, err)
			}
		}
	}
	for _, d := range Entretien {
		if r, err := Lire(d); err != nil || r != d {
			t.Errorf("entretien : %q mal écrit (%q %v)", d, r, err)
		}
	}
}

func TestDomaineEntier(t *testing.T) {
	for in, out := range map[string]string{"cdn.a.co.il": "a.co.il", "d1.cloudfront.net": "d1.cloudfront.net", "x.d1.cloudfront.net": "d1.cloudfront.net", "www.youtube.com": "youtube.com", "10.0.0.1": "10.0.0.1"} {
		if r := DomaineEntier(in); r != out {
			t.Errorf("%s → %s", in, r)
		}
	}
	if !EstMesure("www.google-analytics.com") || EstMesure("exemple.com") || !EstMesure("o1.ingest.us.sentry.io") {
		t.Error("EstMesure")
	}
}

func TestPortee(t *testing.T) {
	for h, veut := range map[string]string{
		"www.youtube.com": "youtube.com", "fr.wikipedia.org": "wikipedia.org", "exemple.co.il": "exemple.co.il", "www.google.com": "=www.google.com",
		"d111.cloudfront.net": "d111.cloudfront.net", "192.168.1.1": "192.168.1.1", "2001:db8::1": "=2001:db8::1", "nas": "=nas", "moi.github.io": "moi.github.io",
	} {
		_, r := Portee(h)
		if x, err := Lire(r); r != veut || h != "nas" && err != nil {
			t.Errorf("%s → %s %s %v", h, r, x, err)
		}
	}
}

func TestEstPartage(t *testing.T) {
	for h, v := range map[string]bool{"accounts.google.com": true, "ssl.gstatic.com": true, "claude.ai": false, "mail.google.com": false, "drive.google.com": false} {
		if EstPartage(h) != v {
			t.Error(h)
		}
	}
}

func TestMotif(t *testing.T) {
	j := NouveauJeu()
	j.Ouvrir("exemple.com", "x")
	j.Exclure("*-depot.exemple.com")
	j.Ouvrir("=moi-depot.exemple.com", "admin")
	for h, veut := range map[string]bool{"a-depot.exemple.com": false, "b.a-depot.exemple.com": false, "a-depot.b.exemple.com": true,
		"depot.exemple.com": true, "-depot.exemple.com": true, "a-depot2.exemple.com": true, "moi-depot.exemple.com": true} {
		if _, ok := j.Chercher(h); ok != veut {
			t.Errorf("%s : ouvert=%v", h, ok)
		}
	}
}
