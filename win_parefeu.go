//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"filtreweb/internal/garde"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	cleRegles  = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\FirewallRules`
	cleProfils = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy`
	// Tout internet et le réseau local, sauf cet ordinateur lui-même (127.0.0.0/8 et ::1), où se trouve le relais.
	partout  = "1.0.0.0-126.255.255.255,128.0.0.0-255.255.255.255,2000::/3,64:ff9b::/96,fc00::/7,fe80::/10"
	nomEssai = "FiltreWebEssai"
)

type parefeuWindows struct{}

func systeme32(f string) string {
	d, err := windows.GetSystemDirectory()
	if err != nil {
		d = `C:\Windows\System32`
	}
	return filepath.Join(d, f)
}

// netsh lance la commande documentée de Windows pour les règles du pare-feu. Les guillemets sont posés à la main :
// netsh lit sa ligne de commande à sa façon (name="..." et non "name=...").
func netsh(ligne string) error {
	ctx, fin := context.WithTimeout(context.Background(), 20*time.Second)
	defer fin()
	exe := systeme32("netsh.exe")
	c := exec.CommandContext(ctx, exe)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `"` + exe + `" advfirewall firewall ` + ligne}
	b, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("netsh : %w (%s)", err, strings.Join(strings.Fields(string(b)), " "))
	}
	return nil
}

func ajouterRegle(nom, programme string) error {
	if strings.ContainsAny(programme, "\"\r\n") || !filepath.IsAbs(programme) {
		return errors.New("chemin de programme inattendu")
	}
	base := fmt.Sprintf(`add rule name="%s" dir=out action=block profile=any enable=yes program="%s"`, nom, programme)
	if err := netsh(base + " remoteip=" + partout); err == nil {
		return nil
	}
	// Windows ne soumet pas au pare-feu les connexions d'un ordinateur vers lui-même : la règle simple convient aussi.
	return netsh(base)
}

func (parefeuWindows) Bloquer(programme string) error { return ajouterRegle(garde.NomRegle, programme) }

func (parefeuWindows) Debloquer(programme string) error {
	if strings.ContainsAny(programme, "\"\r\n") {
		return errors.New("chemin de programme inattendu")
	}
	return netsh(`delete rule name="` + garde.NomRegle + `" program="` + programme + `"`)
}

func (parefeuWindows) Bloques() (map[string]bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cleRegles, registry.READ)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	noms, err := k.ReadValueNames(-1)
	if err != nil {
		return nil, err
	}
	r := map[string]bool{}
	for _, n := range noms {
		s, _, err := k.GetStringValue(n)
		if err != nil {
			continue
		}
		if p, ok := lireRegle(s); ok {
			if e, err := registry.ExpandString(p); err == nil {
				p = e
			}
			r[strings.ToLower(p)] = true
		}
	}
	return r, nil
}

func (p parefeuWindows) ToutRetirer() error {
	if b, err := p.Bloques(); err == nil && len(b) == 0 {
		return nil
	}
	err := netsh(`delete rule name="` + garde.NomRegle + `"`)
	if b, e := p.Bloques(); e == nil && len(b) == 0 {
		return nil // netsh rend une erreur quand il ne reste rien à retirer
	}
	return err
}

func (parefeuWindows) Actif() bool {
	for _, p := range []string{"DomainProfile", "StandardProfile", "PublicProfile"} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, cleProfils+`\`+p, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		n, _, err := k.GetIntegerValue("EnableFirewall")
		k.Close()
		if err == nil && n == 0 {
			return false
		}
	}
	return true
}
