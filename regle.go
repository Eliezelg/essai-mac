package main

import (
	"strings"

	"filtreweb/internal/garde"
)

// nomDeRegle donne à chaque programme sa propre règle : l'API du pare-feu retire les règles par leur nom.
func nomDeRegle(programme string) string {
	return garde.NomRegle + " : " + strings.ToLower(programme)
}

// regle est une règle telle que Windows l'enregistre
// (« v2.33|Action=Block|Active=TRUE|Dir=Out|App=C:\...\chrome.exe|Name=FiltreWeb : c:\...\chrome.exe| »).
type regle struct {
	nom, programme string
	enVigueur      bool
}

// lireRegle rend la règle si c'est une des nôtres.
func lireRegle(s string) (r regle, notre bool) {
	c := map[string]string{}
	for _, m := range strings.Split(s, "|") {
		if k, v, ok := strings.Cut(m, "="); ok {
			c[k] = v
		}
	}
	r = regle{nom: c["Name"], programme: c["App"]}
	r.enVigueur = r.programme != "" && strings.EqualFold(c["Active"], "TRUE") && strings.EqualFold(c["Action"], "Block") && strings.EqualFold(c["Dir"], "Out")
	return r, strings.HasPrefix(r.nom, garde.NomRegle+" : ")
}
