package main

import "testing"

func TestLireRegle(t *testing.T) {
	p, ok := lireRegle(`v2.33|Action=Block|Active=TRUE|Dir=Out|RA42=IntErnet|App=C:\Program Files\Google\Chrome\Application\chrome.exe|Name=FiltreWeb|`)
	if !ok || p != `C:\Program Files\Google\Chrome\Application\chrome.exe` {
		t.Fatal(p, ok)
	}
	for _, s := range []string{
		`v2.33|Action=Block|Active=FALSE|Dir=Out|App=C:\a.exe|Name=FiltreWeb|`, `v2.33|Action=Allow|Active=TRUE|Dir=Out|App=C:\a.exe|Name=FiltreWeb|`,
		`v2.33|Action=Block|Active=TRUE|Dir=In|App=C:\a.exe|Name=FiltreWeb|`, `v2.33|Action=Block|Active=TRUE|Dir=Out|App=C:\a.exe|Name=FiltreWebEssai|`, ``,
	} {
		if _, ok := lireRegle(s); ok {
			t.Error(s)
		}
	}
}
