//go:build windows

package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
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
	case "ouvrir":
		ouvrir("")
	case "desinstaller":
		ouvrir("reglages")
	case "veiller":
		veiller()
	case "signaler":
		signalerSecours()
	case "nettoyer":
		nettoyer()
	case "sonde":
		os.Exit(sonde(os.Args[2:]))
	case "installer":
		jeton := ""
		if len(os.Args) > 2 {
			jeton = os.Args[2]
		}
		trace := filepath.Join(dossierConnu(windows.FOLDERID_Windows, `C:\Windows`), "Temp", "FiltreWeb-installation.txt")
		_ = os.Remove(trace)
		if err := installer(jeton); err != nil {
			_ = os.WriteFile(trace, []byte(err.Error()), 0o644)
			os.Exit(1)
		}
	default:
		if moi, err := os.Executable(); err == nil && strings.EqualFold(moi, filepath.Join(dossierProgramme(), nomProgramme)) {
			ouvrir("")
			return
		}
		accueil()
	}
}

// sonde essaie de joindre internet et le relais ; la réponse est dans le code de sortie (10 + 1 : internet, + 2 : local).
func sonde(args []string) int {
	if len(args) != 2 {
		return 1
	}
	r := 10
	joint := func(a string) bool {
		c, err := net.DialTimeout("tcp", a, 5*time.Second)
		if err != nil {
			return false
		}
		c.Close()
		return true
	}
	if joint("127.0.0.1:" + args[0]) {
		r += joinsLocal
	}
	// Adresse que Windows utilise lui-même pour savoir s'il est connecté.
	if args[1] == "tout" && (joint("www.msftconnecttest.com:80") || joint("www.msftconnecttest.com:443")) {
		r += joinsInternet
	}
	return r
}
