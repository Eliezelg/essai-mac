//go:build windows

package main

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"filtreweb/internal/alerte"
	"filtreweb/internal/etat"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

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
