//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"filtreweb/internal/etat"
	"filtreweb/internal/garde"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Le paquet .msi n'accepte le retrait que si cette valeur est là : le service l'écrit une fois le code donné.
const valeurRetrait = "RetraitAutorise"

var codeProduit = regexp.MustCompile(`^\{[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}\}$`)

func systeme32(f string) string {
	d, err := windows.GetSystemDirectory()
	if err != nil {
		d = `C:\Windows\System32`
	}
	return filepath.Join(d, f)
}

// installationEnCours dit si Windows Installer est en train d'installer ou de retirer quelque chose, par le verrou qu'il
// documente (learn.microsoft.com/windows/win32/msi/-msiexecute-mutex).
func installationEnCours() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, u16(`Global\_MSIExecute`))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	r, err := windows.WaitForSingleObject(h, 0)
	if err == nil && (r == windows.WAIT_OBJECT_0 || r == windows.WAIT_ABANDONED) {
		_ = windows.ReleaseMutex(h)
		return false
	}
	return r == uint32(windows.WAIT_TIMEOUT)
}

// retraitPossible est demandé avant de toucher à quoi que ce soit : Windows Installer ne fait qu'une chose à la fois.
func retraitPossible() error {
	if installationEnCours() {
		return errors.New("Windows est en train d'installer un autre programme. Réessaie dans quelques minutes.")
	}
	_, err := produitInstalle()
	return err
}

func produitInstalle() (string, error) {
	v, ok, err := registreWindows{}.Lire(cleFiltre, "Produit")
	if err != nil || !ok || !codeProduit.MatchString(v.Texte) {
		return "", errors.New("Windows ne retrouve pas l'installation du filtre. Utilise Secours.cmd pour le retirer.")
	}
	return v.Texte, nil
}

func interdireRetrait() { _ = registreWindows{}.Supprimer(cleFiltre, valeurRetrait) }

// lancerRetrait demande à Windows Installer de retirer le filtre, comme pour n'importe quel programme.
func lancerRetrait(noter func(string, ...any)) func() error {
	return func() error {
		produit, err := produitInstalle()
		if err != nil {
			return err
		}
		if err := (registreWindows{}).Ecrire(cleFiltre, valeurRetrait, garde.Valeur{Nombre: 1, Entier: true}); err != nil {
			return err
		}
		c := exec.Command(systeme32("msiexec.exe"), "/x", produit, "/qn", "/norestart")
		if err := c.Start(); err != nil {
			interdireRetrait()
			return err
		}
		go func() { // si tout va bien, Windows arrête ce service avant la fin de l'attente
			if err := c.Wait(); err != nil {
				noter("retrait par Windows : %v", err)
				interdireRetrait()
			}
		}()
		return nil
	}
}

// nettoyer est lancé par Windows Installer pendant le retrait, une fois le service arrêté : il rend aux navigateurs
// leurs réglages et enlève ce que le filtre a créé lui-même. Les fichiers installés sont retirés par Windows.
func nettoyer() error {
	m, _ := etat.OuvrirAvecTemoin(fichierReglages(), fichierCopie(), temoinWindows{})
	err := errors.Join(garde.RetirerPolitiques(registreWindows{}, m.Lire().Avant), parefeuWindows{}.ToutRetirer())
	if e := registry.DeleteKey(registry.LOCAL_MACHINE, cleFiltre); e != nil && !errors.Is(e, registry.ErrNotExist) {
		err = errors.Join(err, e)
	}
	err = errors.Join(err, os.RemoveAll(dossierDonnees()), os.RemoveAll(dossierCopie()))
	// Sans cette clé, l'icône se ferme d'elle-même : lui laisser le temps, pour que son fichier puisse être retiré.
	for i := 0; i < 24 && autreExemplaire(); i++ {
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

func autreExemplaire() bool {
	d := strings.ToLower(dossierProgramme()) + `\`
	for pid, c := range processus() {
		if int(pid) != os.Getpid() && strings.HasPrefix(strings.ToLower(c), d) {
			return true
		}
	}
	return false
}

// encoreInstalle est regardé par l'icône quand le service ne répond plus.
func encoreInstalle() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cleFiltre, registry.QUERY_VALUE)
	if err == nil {
		k.Close()
	}
	return !errors.Is(err, registry.ErrNotExist)
}

// direErreur laisse une trace lisible à Windows Installer et à l'administrateur.
func direErreur(quoi string, err error) {
	f := filepath.Join(dossierConnu(windows.FOLDERID_Windows, `C:\Windows`), "Temp", "FiltreWeb.txt")
	_ = os.WriteFile(f, []byte(fmt.Sprintf("%s : %v\r\n", quoi, err)), 0o644)
}
