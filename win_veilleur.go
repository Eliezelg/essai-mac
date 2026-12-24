//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"filtreweb/internal/alerte"
	"filtreweb/internal/etat"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Deux programmes se surveillent : le service, et un veilleur lancé par une tâche planifiée de Windows, visible sous son
// nom dans le Planificateur de tâches. L'un relance l'autre. Rien n'est caché, et rien n'agit en mode sans échec.
const (
	nomTache = "Filtre web - veille"
	// Pendant une mise à jour ou un retrait, le veilleur laisse faire.
	valeurTravaux = "Travaux"
	dureeTravaux  = 3 * time.Minute
)

func fichierTache() string { return systeme32(filepath.Join("Tasks", nomTache)) }

func descriptionTache(exe string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Relance le filtre web s'il est arrêté. Se retire avec le filtre : Filtre web, Réglages, Désinstaller.</Description></RegistrationInfo>
  <Triggers>
    <BootTrigger><Enabled>true</Enabled></BootTrigger>
    <TimeTrigger><Repetition><Interval>PT1M</Interval><StopAtDurationEnd>false</StopAtDurationEnd></Repetition><StartBoundary>2026-01-01T00:00:00</StartBoundary><Enabled>true</Enabled></TimeTrigger>
  </Triggers>
  <Principals><Principal id="Author"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + exe + `</Command><Arguments>veiller</Arguments></Exec></Actions>
</Task>
`
}

func schtasks(args string) error {
	ctx, fin := context.WithTimeout(context.Background(), 20*time.Second)
	defer fin()
	exe := systeme32("schtasks.exe")
	c := exec.CommandContext(ctx, exe)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `"` + exe + `" ` + args}
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks : %w (%s)", err, strings.Join(strings.Fields(string(b)), " "))
	}
	return nil
}

func creerTache() error {
	exe := filepath.Join(dossierProgramme(), nomProgramme)
	u := utf16.Encode([]rune("\ufeff" + strings.ReplaceAll(descriptionTache(exe), "\n", "\r\n")))
	b := make([]byte, 0, 2*len(u))
	for _, x := range u {
		b = append(b, byte(x), byte(x>>8))
	}
	f := filepath.Join(dossierDonnees(), "tache.xml")
	if err := os.WriteFile(f, b, 0o600); err != nil {
		return err
	}
	defer os.Remove(f)
	return errors.Join(schtasks(`/create /tn "`+nomTache+`" /xml "`+f+`" /f`), schtasks(`/run /tn "`+nomTache+`"`))
}

func retirerTache() {
	_ = schtasks(`/end /tn "` + nomTache + `"`)
	_ = schtasks(`/delete /tn "` + nomTache + `" /f`)
}

// etatTache lit le fichier où Windows range la tâche : elle doit exister et n'être pas désactivée.
func tacheEnPlace() bool {
	b, err := os.ReadFile(fichierTache())
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return true // illisible un instant : ne pas conclure
	}
	t := string(b)
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		t = string(utf16.Decode(u))
	}
	return strings.Contains(t, "veiller") && !strings.Contains(t, "<Enabled>false</Enabled>")
}

func garderTache(noter func(string, ...any)) func() bool {
	var dernier time.Time
	return func() bool {
		if travauxEnCours() || tacheEnPlace() || time.Since(dernier) < 5*time.Minute {
			return false
		}
		if err := creerTache(); err != nil {
			dernier = time.Now()
			noter("veille : %v", err)
			return false
		}
		if !tacheEnPlace() {
			dernier = time.Now()
		}
		return true
	}
}

// ---- travaux ----

func annoncerTravaux(oui bool) {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, cleFiltre, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if oui {
		_ = k.SetQWordValue(valeurTravaux, uint64(time.Now().Unix()))
	} else {
		_ = k.DeleteValue(valeurTravaux)
	}
}

func travauxEnCours() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cleFiltre, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	n, _, err := k.GetIntegerValue(valeurTravaux)
	d := time.Since(time.Unix(int64(n), 0))
	return err == nil && d < dureeTravaux && d > -time.Minute
}

// ---- témoin ----

// temoinWindows garde l'empreinte des bons réglages dans le registre. Une empreinte ne révèle rien des réglages.
type temoinWindows struct{}

func (temoinWindows) Lire() (e []string, actif, existe bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cleFiltre, registry.QUERY_VALUE)
	if err != nil {
		return nil, false, false
	}
	defer k.Close()
	s, _, err := k.GetStringValue("Empreinte")
	if err != nil || s == "" {
		return nil, false, false
	}
	e = append(e, s)
	if s, _, err := k.GetStringValue("EmpreinteAvant"); err == nil && s != "" {
		e = append(e, s)
	}
	n, _, _ := k.GetIntegerValue("Actif")
	return e, n == 1, true
}

func (temoinWindows) Ecrire(empreinte, precedente string, actif bool) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, cleFiltre, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	n := uint32(0)
	if actif {
		n = 1
	}
	// L'ordre compte : à tout moment, le fichier présent sur le disque figure parmi les empreintes acceptées.
	return errors.Join(k.SetStringValue("EmpreinteAvant", precedente), k.SetStringValue("Empreinte", empreinte), k.SetDWordValue("Actif", n))
}

func dossierCopie() string    { return dossierProgramme() + "-copie" }
func fichierCopie() string    { return filepath.Join(dossierCopie(), "reglages.json") }
func fichierReglages() string { return filepath.Join(dossierDonnees(), "reglages.json") }

func demarrageOrdinateur() int64 { return time.Now().Add(-windows.DurationSinceBoot()).Unix() }

// ---- veilleur ----

func veiller() {
	h, err := windows.CreateMutex(nil, false, u16(`Global\FiltreWebVeille`))
	if err == windows.ERROR_ALREADY_EXISTS || h == 0 {
		return
	}
	boite := &alerte.Boite{Dossier: filepath.Join(dossierDonnees(), "alertes")}
	var dernierSignal time.Time
	for ; ; time.Sleep(2 * time.Second) {
		if travauxEnCours() {
			return // la tâche relancera le veilleur dans la minute
		}
		if refaireService() && time.Since(dernierSignal) > time.Hour {
			dernierSignal = time.Now()
			_, _ = boite.Deposer(alerte.Service)
		}
	}
}

// refaireService relance le service s'il est arrêté, et le recrée s'il a été supprimé ou désactivé (touche est alors vrai).
func refaireService() (touche bool) {
	m, err := mgr.Connect()
	if err != nil {
		return false
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomService)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		if s, err = creerService(m); err != nil {
			return false
		}
		touche = true
	}
	if err != nil {
		return touche
	}
	defer s.Close()
	if c, err := s.Config(); err == nil && c.StartType != mgr.StartAutomatic {
		c.StartType = mgr.StartAutomatic
		touche = s.UpdateConfig(c) == nil || touche
	}
	if e, err := s.Query(); err == nil && e.State == svc.Stopped {
		_ = s.Start()
	}
	return touche
}

func creerService(m *mgr.Mgr) (*mgr.Service, error) {
	s, err := m.CreateService(nomService, filepath.Join(dossierProgramme(), nomProgramme), mgr.Config{
		StartType: mgr.StartAutomatic, ErrorControl: mgr.ErrorNormal, DisplayName: nomAffiche,
		Description: "N'ouvre que les sites choisis dans les navigateurs. Les mises à jour et les autres programmes ne passent pas par lui.",
	}, "service")
	if err != nil {
		return nil, err
	}
	reglerReprise(s)
	return s, nil
}

func reglerReprise(s *mgr.Service) {
	relance := func(d time.Duration) mgr.RecoveryAction {
		return mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: d}
	}
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{relance(time.Second), relance(time.Second), relance(5 * time.Second)}, 3600); err == nil {
		_ = s.SetRecoveryActionsOnNonCrashFailures(true)
	}
}

// signalerSecours est appelé par Secours.cmd avant tout retrait : la personne prévenue l'apprend. Le retrait a lieu dans
// tous les cas, que le mail parte ou non.
func signalerSecours() {
	m, _ := etat.OuvrirAvecTemoin(fichierReglages(), fichierCopie(), temoinWindows{})
	l := m.Lire().Alerte
	if l == nil {
		return
	}
	b := &alerte.Boite{Dossier: filepath.Join(dossierDonnees(), "alertes")}
	_, _ = b.Deposer(alerte.Secours)
	ctx, fin := context.WithTimeout(context.Background(), 10*time.Second)
	defer fin()
	_ = b.Vider(ctx, l)
}
