//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows/svc"
)

func main() {
	arg := ""
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}
	switch arg {
	case "service":
		if err := svc.Run(nomService, service{}); err != nil {
			os.Exit(1)
		}
	case "icone":
		lancerIcone()
	case "premier-code": // avec les droits d'administrateur
		empreinte := ""
		if len(os.Args) > 2 {
			empreinte = os.Args[2]
		}
		if err := permettrePremierCode(empreinte); err != nil {
			direErreur("premier code", err)
			os.Exit(1)
		}
	case "signaler":
		signalerSecours()
	case "nettoyer":
		if err := nettoyer(); err != nil {
			direErreur("retrait", err)
			os.Exit(1)
		}
	default:
		ouvrir("")
	}
}
