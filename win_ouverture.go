//go:build windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"filtreweb/internal/panneau"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	shell32        = windows.NewLazySystemDLL("shell32.dll")
	shellExecuteEx = shell32.NewProc("ShellExecuteExW")
)

func u16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func dire(texte string, genre uint32) int32 {
	r, _ := windows.MessageBox(0, u16(texte), u16(nomAffiche), genre|windows.MB_SETFOREGROUND)
	return r
}

// ouvrir montre l'interface, avec les droits ordinaires de la personne. C'est aussi ce que lance la fin de l'installation.
func ouvrir(fragment string) {
	if moi, err := os.Executable(); err == nil {
		_ = exec.Command(moi, "icone").Start() // sans effet si l'icône est déjà là
	}
	for i := 0; i < 20; i++ {
		var e struct{ Installe, Clos bool }
		if demanderAuFiltre("GET", "etat", nil, &e) == nil {
			if e.Installe && !e.Clos {
				ouvrirInterface(fragment)
			} else {
				choisirPremierCode()
			}
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	dire("Le filtre ne répond pas. Redémarre l'ordinateur, puis réessaie.\n\nSi cela continue, le fichier Secours.cmd livré avec l'installateur retire le filtre.", windows.MB_ICONWARNING)
}

// choisirPremierCode ouvre la page où se choisit le code. Il faut l'accord d'un administrateur, et la page présente un
// jeton que lui seul a fait accepter : une autre page ou un autre compte ne peut pas choisir le code à sa place.
func choisirPremierCode() {
	if dire("Choisir le code administrateur et les sites ouverts ?\n\nWindows va demander l'autorisation, puis une page va s'ouvrir.", windows.MB_OKCANCEL|windows.MB_ICONQUESTION) != 1 {
		return
	}
	b := make([]byte, 24)
	_, err := rand.Read(b)
	jeton := hex.EncodeToString(b)
	moi, e := os.Executable()
	if err = errors.Join(err, e); err == nil {
		err = lancerAdministrateur(moi, "premier-code "+panneau.EmpreinteJeton(jeton))
	}
	switch {
	case errors.Is(err, windows.ERROR_CANCELLED):
		dire("Le code n'a pas été choisi : l'autorisation de Windows a été refusée.\n\nPour recommencer, ouvre Filtre web depuis le bureau.", windows.MB_ICONINFORMATION)
	case err != nil:
		dire("Le code n'a pas pu être choisi.\n\n"+err.Error(), windows.MB_ICONERROR)
	default:
		ouvrirInterface("installation=" + jeton)
	}
}

// permettrePremierCode dépose l'empreinte du jeton là où seul un administrateur peut écrire. Le service refuse de s'en
// servir si un code existe déjà.
func permettrePremierCode(empreinte string) error {
	if b, err := hex.DecodeString(empreinte); err != nil || len(b) != 32 {
		return errors.New("demande incomplète")
	}
	return os.WriteFile(filepath.Join(dossierDonnees(), "installation.txt"), []byte(empreinte), 0o600)
}

type infosShell struct {
	taille                                 uint32
	masque                                 uint32
	fenetre                                uintptr
	verbe, fichier, parametres, repertoire *uint16
	montrer                                int32
	instance                               uintptr
	liste                                  uintptr
	classe                                 *uint16
	cleClasse                              uintptr
	touche                                 uint32
	icone                                  uintptr
	processus                              windows.Handle
}

// lancerAdministrateur lance le programme avec l'accord de Windows et attend la fin.
func lancerAdministrateur(exe, args string) error {
	i := infosShell{masque: 0x40 /* garder le processus */, verbe: u16("runas"), fichier: u16(exe), parametres: u16(args), montrer: windows.SW_SHOWNORMAL}
	i.taille = uint32(unsafe.Sizeof(i))
	if r, _, err := shellExecuteEx.Call(uintptr(unsafe.Pointer(&i))); r == 0 {
		return err
	}
	if i.processus == 0 {
		return errors.New("Windows n'a pas lancé le programme")
	}
	defer windows.CloseHandle(i.processus)
	if _, err := windows.WaitForSingleObject(i.processus, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(i.processus, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf(`code %d, détail dans C:\Windows\Temp\FiltreWeb.txt`, code)
	}
	return nil
}

// ouvrirInterface montre la page, dans une fenêtre Edge sans barre d'adresse si Edge est là, sinon dans le navigateur.
func ouvrirInterface(fragment string) {
	a := fmt.Sprintf("http://127.0.0.1:%d/", portInterface())
	if fragment != "" {
		a += "#" + fragment
	}
	for _, r := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(r, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\msedge.exe`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		s, _, err := k.GetStringValue("")
		k.Close()
		if err == nil {
			if exec.Command(strings.Trim(s, `"`), "--app="+a).Start() == nil {
				return
			}
		}
	}
	if err := windows.ShellExecute(0, u16("open"), u16(a), nil, nil, windows.SW_SHOWNORMAL); err != nil {
		dire("Ouvre cette adresse dans ton navigateur :\n"+a, windows.MB_ICONINFORMATION)
	}
}
