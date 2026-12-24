package main

import (
	"strings"

	"filtreweb/internal/garde"
)

// lireRegle lit une règle telle que Windows l'enregistre
// (« v2.33|Action=Block|Active=TRUE|Dir=Out|App=C:\...\chrome.exe|Name=FiltreWeb| ») et rend le programme bloqué si
// c'est une des nôtres, en vigueur.
func lireRegle(s string) (programme string, notre bool) {
	c := map[string]string{}
	for _, m := range strings.Split(s, "|") {
		if k, v, ok := strings.Cut(m, "="); ok {
			c[k] = v
		}
	}
	if c["Name"] != garde.NomRegle || !strings.EqualFold(c["Active"], "TRUE") || !strings.EqualFold(c["Action"], "Block") || !strings.EqualFold(c["Dir"], "Out") {
		return "", false
	}
	return c["App"], c["App"] != ""
}
