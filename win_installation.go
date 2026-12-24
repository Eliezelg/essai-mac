//go:build windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"filtreweb/internal/alerte"
	"filtreweb/internal/etat"
	"filtreweb/internal/panneau"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/mgr"
)

var (
	shell32          = windows.NewLazySystemDLL("shell32.dll")
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	shellExecuteEx   = shell32.NewProc("ShellExecuteExW")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
)

func u16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func dire(texte string, genre uint32) int32 {
	r, _ := windows.MessageBox(0, u16(texte), u16(nomAffiche), genre|windows.MB_SETFOREGROUND)
	return r
}

// accueil : ce qui se passe quand on double-clique sur l'installateur, sans droits particuliers.
func accueil() {
	c := "Installer le filtre web sur cet ordinateur ?\n\nWindows va demander l'autorisation. Rien ne sera bloqué avant que tu aies choisi ton code et tes sites, dans la page qui va s'ouvrir."
	if dire(c, windows.MB_OKCANCEL|windows.MB_ICONQUESTION) != 1 {
		return
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		dire("L'installation n'a pas pu commencer : "+err.Error(), windows.MB_ICONERROR)
		return
	}
	jeton := hex.EncodeToString(b)
	moi, err := os.Executable()
	if err == nil {
		err = lancerAdministrateur(moi, "installer "+jeton)
	}
	if errors.Is(err, windows.ERROR_CANCELLED) {
		dire("Rien n'a été installé : l'autorisation de Windows a été refusée.", windows.MB_ICONINFORMATION)
		return
	}
	if err != nil {
		dire("L'installation n'a pas abouti.\n\n"+err.Error(), windows.MB_ICONERROR)
		return
	}
	// Page et icône sont lancées d'ici, avec les droits ordinaires de la personne.
	_ = exec.Command(filepath.Join(dossierProgramme(), nomProgramme), "icone").Start()
	ouvrirInterface("installation=" + jeton)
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

// lancerAdministrateur relance le programme avec l'accord de Windows et attend la fin.
func lancerAdministrateur(exe, args string) error {
	i := infosShell{masque: 0x40 /* garder le processus */, verbe: u16("runas"), fichier: u16(exe), parametres: u16(args), montrer: windows.SW_SHOWNORMAL}
	i.taille = uint32(unsafe.Sizeof(i))
	if r, _, err := shellExecuteEx.Call(uintptr(unsafe.Pointer(&i))); r == 0 {
		return err
	}
	if i.processus == 0 {
		return errors.New("Windows n'a pas lancé l'installation")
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
		b, _ := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "Temp", "FiltreWeb-installation.txt"))
		if len(b) > 0 {
			return errors.New(string(b))
		}
		return fmt.Errorf("code %d", code)
	}
	return nil
}

// installer fait le travail, avec les droits d'administrateur.
func installer(jeton string) (err error) {
	if len(jeton) != 48 {
		return errors.New("demande d'installation incomplète")
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("accès aux services refusé : %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomService)
	existait := err == nil
	_, _, connu := temoinWindows{}.Lire()
	deja := existait || connu // une installation passée, même si son service a été supprimé : ses réglages sont gardés
	defer func() {
		if err != nil && existait {
			refaireService() // ne pas laisser l'ancienne version arrêtée
		}
	}()
	if existait {
		// Le veilleur s'efface pendant le remplacement ; les navigateurs restent fermés, ils pointent toujours sur le filtre.
		annoncerTravaux(true)
		defer annoncerTravaux(false)
		_ = schtasks(`/end /tn "` + nomTache + `"`)
		if err := arreterService(s); err != nil {
			s.Close()
			return err
		}
	}
	terminerNosProgrammes()

	dp, dd := dossierProgramme(), dossierDonnees()
	if err := os.MkdirAll(dp, 0o755); err != nil {
		return err
	}
	moi, err := os.Executable()
	if err != nil {
		return err
	}
	for _, n := range []string{nomProgramme, nomSonde} {
		if err := copier(moi, filepath.Join(dp, n)); err != nil {
			return fmt.Errorf("copie du programme : %w", err)
		}
	}
	if err := preparerDonnees(dd, deja); err != nil {
		return fmt.Errorf("dossier des réglages : %w", err)
	}
	if err := preparerDonnees(dossierCopie(), deja); err != nil {
		return fmt.Errorf("copie des réglages : %w", err)
	}
	mo, _ := etat.OuvrirAvecTemoin(fichierReglages(), fichierCopie(), temoinWindows{})
	mise := mo.Lire().Actif
	if mo.Altere() {
		_, _ = (&alerte.Boite{Dossier: filepath.Join(dd, "alertes")}).Deposer(alerte.Reglages)
	}
	if mo.Lire().Code.Vide() {
		if err := os.WriteFile(filepath.Join(dd, "installation.txt"), []byte(panneau.EmpreinteJeton(jeton)), 0o600); err != nil {
			return err
		}
	}

	if mise {
		_, _ = (&alerte.Boite{Dossier: filepath.Join(dd, "alertes")}).Deposer(alerte.MiseAJour)
	}

	exe := filepath.Join(dp, nomProgramme)
	if !existait {
		if s, err = creerService(m); err != nil {
			return fmt.Errorf("création du service : %w", err)
		}
	}
	defer s.Close()
	reglerReprise(s)

	declarer(exe)
	for _, r := range raccourcis() {
		_ = os.MkdirAll(filepath.Dir(r), 0o755)
		if err := creerRaccourci(r, exe, "ouvrir", "Sites ouverts, journal et réglages du filtre web"); err != nil {
			return fmt.Errorf("raccourci : %w", err)
		}
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("démarrage du service : %w", err)
	}
	annoncerTravaux(false)
	if err := creerTache(); err != nil {
		return fmt.Errorf("tâche de veille : %w", err)
	}
	for i := 0; i < 60; i++ {
		if interfaceRepond() {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("le service est installé mais ne répond pas. Regarde C:\\ProgramData\\FiltreWeb\\service.log")
}

func declarer(exe string) {
	if k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, cleDemarrage, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue(nomService, `"`+exe+`" icone`)
		k.Close()
	}
	if k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, cleRetrait, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue("DisplayName", nomAffiche)
		_ = k.SetStringValue("DisplayVersion", version)
		_ = k.SetStringValue("DisplayIcon", exe)
		_ = k.SetStringValue("InstallLocation", filepath.Dir(exe))
		_ = k.SetStringValue("UninstallString", `"`+exe+`" desinstaller`)
		_ = k.SetDWordValue("NoModify", 1)
		_ = k.SetDWordValue("NoRepair", 1)
		k.Close()
	}
}

// preparerDonnees réserve le dossier des réglages au système et aux administrateurs. Lors d'une première installation,
// un dossier déjà présent n'est pas digne de confiance (n'importe quel compte peut en créer un là) : il est refait.
func preparerDonnees(d string, existait bool) error {
	if !existait {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	const droits = "O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	sd, err := windows.SecurityDescriptorFromString(droits)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(u16(d), &sa); err != nil {
		if existait && errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil
		}
		return err
	}
	return nil
}

func interfaceRepond() bool {
	c := http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	q, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/evenements", portInterface()), nil)
	q.Header.Set("X-Filtre-Web", "1")
	r, err := c.Do(q)
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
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

func ouvrir(fragment string) {
	for i := 0; i < 12; i++ {
		if interfaceRepond() {
			ouvrirInterface(fragment)
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	dire("Le filtre ne répond pas. Redémarre l'ordinateur, puis réessaie.\n\nSi cela continue, le fichier Secours.cmd livré avec l'installateur retire le filtre.", windows.MB_ICONWARNING)
}

// ---- raccourcis : interfaces IShellLinkW et IPersistFile de Windows ----

func com(objet uintptr, methode int, args ...uintptr) error {
	table := *(*uintptr)(unsafe.Pointer(objet))
	f := *(*uintptr)(unsafe.Pointer(table + uintptr(methode)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(f, append([]uintptr{objet}, args...)...)
	if int32(r) < 0 {
		return syscall.Errno(uint32(r))
	}
	return nil
}

func creerRaccourci(fichier, cible, args, infobulle string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	clsid := windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iLien := windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iFichier := windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	var lien, pf uintptr
	if r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iLien)), uintptr(unsafe.Pointer(&lien))); int32(r) < 0 {
		return syscall.Errno(uint32(r))
	}
	const release, setDescription, setDossier, setArguments, setIcone, setChemin = 2, 7, 9, 11, 17, 20
	defer com(lien, release)
	texte := func(s string) uintptr { return uintptr(unsafe.Pointer(u16(s))) }
	if err := errors.Join(com(lien, setChemin, texte(cible)), com(lien, setArguments, texte(args)), com(lien, setDescription, texte(infobulle)),
		com(lien, setDossier, texte(filepath.Dir(cible))), com(lien, setIcone, texte(cible), 0)); err != nil {
		return err
	}
	if err := com(lien, 0, uintptr(unsafe.Pointer(&iFichier)), uintptr(unsafe.Pointer(&pf))); err != nil {
		return err
	}
	defer com(pf, release)
	const save = 6
	return com(pf, save, texte(fichier), 1)
}
