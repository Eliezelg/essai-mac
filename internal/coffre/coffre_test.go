package coffre

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCode(t *testing.T) {
	e, err := Proteger("Grenade-47")
	if err != nil {
		t.Fatal(err)
	}
	if !e.Correspond("Grenade-47") || e.Correspond("grenade-47") || e.Correspond("") || (Empreinte{}).Correspond("") {
		t.Fatal("comparaison")
	}
	j, _ := json.Marshal(e)
	if strings.Contains(string(j), "Grenade") {
		t.Fatal("code en clair")
	}
	var r Empreinte
	if json.Unmarshal(j, &r) != nil || !r.Correspond("Grenade-47") {
		t.Fatal("relecture")
	}
	e2, _ := Proteger("Grenade-47")
	if string(e.Cle) == string(e2.Cle) {
		t.Fatal("sel réutilisé")
	}
}

func TestForme(t *testing.T) {
	for _, c := range []string{"", "12345", "123456", "987654", "aaaaaa", " abc1234", "abcdef"} {
		if VerifierForme(c) == nil {
			t.Errorf("%q accepté", c)
		}
	}
	for _, c := range []string{"482915", "שלום־47", "Grenade-47"} {
		if err := VerifierForme(c); err != nil {
			t.Errorf("%q refusé : %v", c, err)
		}
	}
}

func TestSecours(t *testing.T) {
	s, _ := NouveauSecours()
	if len(s) != 23 || len(NormaliserSecours(s)) != 20 {
		t.Fatal(s)
	}
	if NormaliserSecours(strings.ToLower(strings.ReplaceAll(s, "-", " "))) != NormaliserSecours(s) {
		t.Fatal("saisie libre")
	}
}

func TestVerrou(t *testing.T) {
	n := time.Unix(1000, 0)
	v := Verrou{Horloge: func() time.Time { return n }}
	non, oui := func() bool { return false }, func() bool { return true }
	for i := 0; i < 4; i++ {
		if _, a := v.Essayer(non); a != 0 {
			t.Fatal("trop tôt")
		}
	}
	if _, a := v.Essayer(non); a != time.Minute {
		t.Fatal(a)
	}
	if ok, a := v.Essayer(oui); ok || a == 0 {
		t.Fatal("le bon code ne doit pas passer pendant l'attente")
	}
	n = n.Add(61 * time.Second)
	if _, a := v.Essayer(non); a != 2*time.Minute {
		t.Fatal(a)
	}
	for i := 0; i < 20; i++ {
		n = n.Add(2 * time.Hour)
		if _, a := v.Essayer(non); a > time.Hour {
			t.Fatal(a)
		}
	}
	n = n.Add(2 * time.Hour)
	if ok, _ := v.Essayer(oui); !ok {
		t.Fatal("bon code refusé")
	}
}

func TestVerrouApresRedemarrage(t *testing.T) {
	n := time.Now()
	h := func() time.Time { return n }
	var e int
	var j time.Time
	neuf := func() *Verrou {
		v := &Verrou{Horloge: h, Garder: func(x int, y time.Time) { e, j = x, y }}
		v.Reprendre(e, j)
		return v
	}
	v := neuf()
	for i := 0; i < 4; i++ {
		v.Essayer(func() bool { return false })
	}
	v = neuf()
	if _, a := v.Essayer(func() bool { return false }); a == 0 {
		t.Fatal("cinquième erreur non comptée après un redémarrage")
	}
	if v = neuf(); v.Attente() == 0 {
		t.Fatal("attente oubliée au redémarrage")
	}
	n = n.Add(-1000 * time.Hour) // horloge reculée : jamais plus d'une heure d'attente
	if v = neuf(); v.Attente() > time.Hour {
		t.Fatal(v.Attente())
	}
	n = n.Add(2 * time.Hour)
	if ok, _ := v.Essayer(func() bool { return true }); !ok || e != 0 {
		t.Fatal("bon code refusé, ou compte non remis à zéro")
	}
}
