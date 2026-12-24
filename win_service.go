//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"filtreweb/internal/alerte"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	nomService   = "FiltreWeb"
	nomAffiche   = "Filtre web"
	cleFiltre    = `SOFTWARE\FiltreWeb`
	nomProgramme = "FiltreWeb.exe"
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
	for _, d := range []string{dossierDonnees(), dossierCopie()} {
		if err := preparerDossier(d); err != nil {
			direErreur("dossier "+d, err)
			return true, 2
		}
	}
	noter, fermer := carnet(dossierDonnees())
	defer fermer()
	interdireRetrait() // une permission restée d'un retrait qui n'a pas abouti
	if err := reglerReprise(); err != nil {
		noter("reprise après une panne : %v", err)
	}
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
				switch {
				case d.Cmd == svc.Shutdown:
					arreter(arretOrdinaire)
				case installationEnCours():
					arreter(arretInstallation)
				default:
					arreter(arretALaMain)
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

// reglerReprise demande à Windows de relancer le service s'il tombe en panne, comme dans l'onglet Récupération de ses
// propriétés. Arrêté à la main, il reste arrêté.
func reglerReprise() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomService)
	if err != nil {
		return err
	}
	defer s.Close()
	relance := func(d time.Duration) mgr.RecoveryAction {
		return mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: d}
	}
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{relance(time.Second), relance(5 * time.Second), relance(30 * time.Second)}, 3600); err != nil {
		return err
	}
	return s.SetRecoveryActionsOnNonCrashFailures(true)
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
		retraitPossible: retraitPossible, desinstaller: lancerRetrait(noter),
		copie: fichierCopie(), temoin: temoinWindows{}, demarrage: demarrageOrdinateur, signes: signes,
	}
}
