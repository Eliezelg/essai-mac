//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	cleDemarrage = `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`
	cleRetrait   = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\FiltreWeb`
)

func raccourcis() []string {
	return []string{
		filepath.Join(dossierConnu(windows.FOLDERID_PublicDesktop, `C:\Users\Public\Desktop`), nomAffiche+".lnk"),
		filepath.Join(dossierConnu(windows.FOLDERID_CommonPrograms, `C:\ProgramData\Microsoft\Windows\Start Menu\Programs`), nomAffiche+".lnk"),
	}
}

// lancerNettoyage est appelé par le service : il ne peut pas s'effacer lui-même, une copie s'en charge depuis un
// dossier où seul un administrateur peut écrire.
func lancerNettoyage() error {
	d := dossierProgramme() + "-retrait"
	_ = os.RemoveAll(d)
	if err := os.Mkdir(d, 0o700); err != nil {
		return err
	}
	exe := filepath.Join(d, "retrait.exe")
	if err := copier(filepath.Join(dossierProgramme(), nomProgramme), exe); err != nil {
		return err
	}
	annoncerTravaux(true)
	c := exec.Command(exe, "nettoyer")
	c.Dir = d
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func nettoyer() {
	time.Sleep(1500 * time.Millisecond) // le temps que l'interface reçoive sa réponse
	annoncerTravaux(true)
	retirerTache()
	_ = retirerService()
	terminerNosProgrammes()
	_ = parefeuWindows{}.ToutRetirer()
	_ = registreWindows{}.Supprimer(cleDemarrage, nomService)
	_ = registry.DeleteKey(registry.LOCAL_MACHINE, cleRetrait)
	_ = registry.DeleteKey(registry.LOCAL_MACHINE, cleFiltre)
	for _, r := range raccourcis() {
		_ = os.Remove(r)
	}
	for _, d := range []string{dossierProgramme(), dossierCopie(), dossierDonnees()} {
		for i := 0; i < 20; i++ {
			if err := os.RemoveAll(d); err == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	// Cette copie est encore en marche : Windows l'effacera au prochain démarrage.
	if moi, err := os.Executable(); err == nil && strings.EqualFold(filepath.Base(filepath.Dir(moi)), "FiltreWeb-retrait") {
		for _, c := range []string{moi, filepath.Dir(moi)} {
			if p, err := windows.UTF16PtrFromString(c); err == nil {
				_ = windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
			}
		}
	}
}

// terminerNosProgrammes ferme l'icône et les copies en marche depuis notre dossier, jamais le programme appelant.
func terminerNosProgrammes() {
	d := strings.ToLower(dossierProgramme()) + `\`
	for pid, c := range processus() {
		if strings.HasPrefix(strings.ToLower(c), d) && int(pid) != os.Getpid() {
			if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid); err == nil {
				_ = windows.TerminateProcess(h, 0)
				_, _ = windows.WaitForSingleObject(h, 3000)
				windows.CloseHandle(h)
			}
		}
	}
}

func arreterService(s *mgr.Service) error {
	e, err := s.Control(svc.Stop)
	for i := 0; i < 40 && errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL); i++ { // il démarre ou s'arrête déjà
		time.Sleep(250 * time.Millisecond)
		e, err = s.Control(svc.Stop)
	}
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return nil
		}
		return err
	}
	for i := 0; i < 60 && e.State != svc.Stopped; i++ {
		time.Sleep(250 * time.Millisecond)
		if e, err = s.Query(); err != nil {
			return err
		}
	}
	if e.State != svc.Stopped {
		return errors.New("le service ne s'arrête pas")
	}
	return nil
}

func retirerService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomService)
	if err != nil {
		return nil // déjà absent
	}
	defer s.Close()
	return errors.Join(arreterService(s), s.Delete())
}

func copier(de, vers string) error {
	b, err := os.ReadFile(de)
	if err != nil {
		return err
	}
	tmp := vers + ".nouveau"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return err
	}
	for i := 0; ; i++ {
		if err = os.Rename(tmp, vers); err == nil || i == 20 {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
}
