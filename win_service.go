//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"filtreweb/internal/alerte"
	"filtreweb/internal/garde"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
)

const (
	nomService   = "FiltreWeb"
	nomAffiche   = "Filtre web"
	cleFiltre    = `SOFTWARE\FiltreWeb`
	nomProgramme = "FiltreWeb.exe"
	nomSonde     = "verification.exe"
)

func dossierProgramme() string {
	return filepath.Join(dossierConnu(windows.FOLDERID_ProgramFiles, `C:\Program Files`), "FiltreWeb")
}
func dossierDonnees() string {
	return filepath.Join(dossierConnu(windows.FOLDERID_ProgramData, `C:\ProgramData`), "FiltreWeb")
}

func dossierConnu(id *windows.KNOWNFOLDERID, repli string) string {
	if d, err := windows.KnownFolderPath(id, 0); err == nil && d != "" {
		return d
	}
	return repli
}

func ecrirePort(_ string, port int, noter func(string, ...any)) {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, cleFiltre, registry.SET_VALUE)
	if err == nil {
		err = k.SetDWordValue("Port", uint32(port))
		k.Close()
	}
	if err != nil {
		noter("port : %v", err)
	}
}

// portInterface rend le port où répond l'interface.
func portInterface() int {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cleFiltre, registry.QUERY_VALUE)
	if err != nil {
		return 47811
	}
	defer k.Close()
	if n, _, err := k.GetIntegerValue("Port"); err == nil && n > 0 && n < 65536 {
		return int(n)
	}
	return 47811
}

// Annonces de Windows : PBT_APMSUSPEND et PBT_APMRESUMEAUTOMATIC.
const miseEnVeille, sortieDeVeille = 0x4, 0x12

type service struct{}

func (service) Execute(_ []string, demandes <-chan svc.ChangeRequest, etat chan<- svc.Status) (bool, uint32) {
	etat <- svc.Status{State: svc.StartPending}
	noter, fermer := carnet(dossierDonnees())
	defer fermer()
	ctx, arreter := context.WithCancelCause(context.Background())
	defer arreter(arretOrdinaire)
	fin := make(chan error, 1)
	signes := make(chan alerte.Genre, 4)
	go func() { fin <- executer(ctx, dossierDonnees(), surWindows(noter, signes), noter) }()
	const accepte = svc.AcceptStop | svc.AcceptShutdown | svc.AcceptPowerEvent
	etat <- svc.Status{State: svc.Running, Accepts: accepte}
	for {
		select {
		case d := <-demandes:
			switch d.Cmd {
			case svc.Interrogate:
				etat <- d.CurrentStatus
			case svc.PowerEvent:
				g := alerte.Genre("")
				switch d.EventType {
				case miseEnVeille:
					g = alerte.Extinction
				case sortieDeVeille:
					g = alerte.Presence
				}
				if g != "" {
					select {
					case signes <- g:
					default:
					}
				}
			case svc.Stop, svc.Shutdown:
				etat <- svc.Status{State: svc.StopPending, WaitHint: 10000}
				if d.Cmd == svc.Stop && !travauxEnCours() {
					arreter(arretALaMain)
				} else {
					arreter(arretOrdinaire)
				}
				select {
				case <-fin:
				case <-time.After(8 * time.Second):
				}
				return false, 0
			}
		case err := <-fin:
			noter("arrêt inattendu : %v", err)
			return true, 1 // Windows relance le service
		}
	}
}

// carnet écrit les notes techniques, 1 Mo au plus. Aucun site visité n'y figure.
func carnet(dossier string) (noter func(string, ...any), fermer func()) {
	c := filepath.Join(dossier, "service.log")
	if i, err := os.Stat(c); err == nil && i.Size() > 1<<20 {
		_ = os.Rename(c, c+".ancien")
	}
	f, err := os.OpenFile(c, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return func(string, ...any) {}, func() {}
	}
	var mu sync.Mutex
	return func(s string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(f, "%s  %s\r\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(s, a...))
	}, func() { f.Close() }
}

func surWindows(noter func(string, ...any), signes <-chan alerte.Genre) systeme {
	return systeme{
		registre: registreWindows{}, parefeu: parefeuWindows{}, machine: machineWindows{}, programme: programmeDuPort,
		essai:        func(port int) garde.Point { return essaiReel(port, noter) },
		essaiLocal:   func(port int) bool { return essaiLocal(port, noter) },
		desinstaller: lancerNettoyage,
		copie:        fichierCopie(), temoin: temoinWindows{}, miseAJour: travauxEnCours, demarrage: demarrageOrdinateur,
		veille: garderTache(noter), signes: signes,
	}
}

// ---- essai réel du pare-feu ----

const (
	joinsInternet = 1
	joinsLocal    = 2
)

// sonder lance la copie d'essai du programme, celle que vise la règle d'essai, et rend ce qu'elle a pu joindre.
func sonder(port int, quoi string) (int, error) {
	ctx, fin := context.WithTimeout(context.Background(), 20*time.Second)
	defer fin()
	c := exec.CommandContext(ctx, filepath.Join(dossierProgramme(), nomSonde), "sonde", fmt.Sprint(port), quoi)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	err := c.Run()
	if c.ProcessState == nil || c.ProcessState.ExitCode() < 10 || c.ProcessState.ExitCode() > 13 {
		return 0, fmt.Errorf("essai impossible : %v", err)
	}
	return c.ProcessState.ExitCode() - 10, nil
}

var unEssai sync.Mutex

func sousRegle(port int, quoi string) (int, error) {
	_ = netsh(`delete rule name="` + nomEssai + `"`)
	defer netsh(`delete rule name="` + nomEssai + `"`)
	if err := ajouterRegle(nomEssai, filepath.Join(dossierProgramme(), nomSonde)); err != nil {
		return 0, err
	}
	return sonder(port, quoi)
}

// essaiLocal répond vrai dans le doute : seule une preuve que la règle coupe le relais fait renoncer au pare-feu.
func essaiLocal(port int, noter func(string, ...any)) bool {
	unEssai.Lock()
	defer unEssai.Unlock()
	sans, err := sonder(port, "local")
	if err != nil || sans&joinsLocal == 0 {
		noter("essai local non concluant : %v (%d)", err, sans)
		return true
	}
	avec, err := sousRegle(port, "local")
	if err != nil {
		noter("essai local non concluant : %v", err)
		return true
	}
	return avec&joinsLocal != 0
}

func essaiReel(port int, noter func(string, ...any)) garde.Point {
	unEssai.Lock()
	defer unEssai.Unlock()
	p := garde.Point{Nom: "Essai réel du pare-feu", Etat: "attention"}
	sans, err := sonder(port, "tout")
	if err == nil && sans&joinsInternet == 0 {
		p.Detail = "Essai non concluant : l'ordinateur n'a pas l'air connecté à internet."
		return p
	}
	var avec int
	if err == nil {
		avec, err = sousRegle(port, "tout")
	}
	noter("essai réel : sans règle %d, avec règle %d, %v", sans, avec, err)
	switch {
	case err != nil:
		p.Detail = "L'essai n'a pas pu se faire : " + err.Error()
	case avec&joinsLocal == 0:
		p.Etat, p.Detail = "echec", "Une règle de pare-feu coupe aussi l'accès au filtre lui-même sur ce PC."
	case avec&joinsInternet != 0:
		p.Etat, p.Detail = "echec", "Un programme bloqué par une règle atteint quand même internet : un autre pare-feu a sans doute pris la place de celui de Windows. Chrome, Edge, Brave et Firefox restent filtrés, mais un autre navigateur ne le serait pas."
	default:
		p.Etat, p.Detail = "ok", "Un programme d'essai a été bloqué vers internet et a gardé l'accès au filtre, comme prévu."
	}
	return p
}
