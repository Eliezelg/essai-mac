package main

import (
	"os"
	"testing"

	"filtreweb/internal/alerte"
)

func TestLireRegle(t *testing.T) {
	const chrome = `C:\Program Files\Google\Chrome\Application\chrome.exe`
	r, ok := lireRegle(`v2.33|Action=Block|Active=TRUE|Dir=Out|RA42=IntErnet|App=` + chrome + `|Name=` + nomDeRegle(chrome) + `|EmbedCtxt=Filtre web|`)
	if !ok || !r.enVigueur || r.programme != chrome || r.nom != nomDeRegle(chrome) {
		t.Fatal(r, ok)
	}
	for _, s := range []string{ // à nous, mais sans effet : à remplacer
		`v2.33|Action=Block|Active=FALSE|Dir=Out|App=C:\a.exe|Name=FiltreWeb : c:\a.exe|`, `v2.33|Action=Allow|Active=TRUE|Dir=Out|App=C:\a.exe|Name=FiltreWeb : c:\a.exe|`,
		`v2.33|Action=Block|Active=TRUE|Dir=In|App=C:\a.exe|Name=FiltreWeb : c:\a.exe|`, `v2.33|Action=Block|Active=TRUE|Dir=Out|Name=FiltreWeb : c:\a.exe|`,
	} {
		if r, ok := lireRegle(s); !ok || r.enVigueur {
			t.Error(s)
		}
	}
	for _, s := range []string{`v2.33|Action=Block|Active=TRUE|Dir=Out|App=C:\a.exe|Name=FiltreWebEssai|`, `v2.33|Action=Block|Active=TRUE|Dir=Out|App=C:\a.exe|Name=Autre|`, ``} {
		if _, ok := lireRegle(s); ok {
			t.Error(s)
		}
	}
}

func TestSignalAuDemarrage(t *testing.T) {
	d := t.TempDir()
	attendre := func(quand string, actif bool, g alerte.Genre) {
		t.Helper()
		if r := signalAuDemarrage(d, actif); r != g {
			t.Errorf("%s : %q, attendu %q", quand, r, g)
		}
	}
	arreter := func() { _ = os.WriteFile(fichierArret(d), nil, 0o600) }
	attendre("première fois", true, "")
	attendre("redémarrage simple", true, "")
	arreter()
	attendre("arrêté pendant une autre installation", true, alerte.Arret)
	attendre("signalé une seule fois", true, "")
	arreter()
	_ = os.WriteFile(d+"/version.txt", []byte("3.9.9"), 0o600)
	attendre("mise à jour", true, alerte.MiseAJour)
	arreter()
	attendre("filtre pas en route", false, "")
}
