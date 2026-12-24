//go:build windows

package main

import (
	"errors"

	"filtreweb/internal/garde"

	"golang.org/x/sys/windows/registry"
)

// registreWindows écrit dans HKEY_LOCAL_MACHINE.
type registreWindows struct{}

func (registreWindows) Lire(cle, nom string) (garde.Valeur, bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cle, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return garde.Valeur{}, false, nil
	}
	if err != nil {
		return garde.Valeur{}, false, err
	}
	defer k.Close()
	_, genre, err := k.GetValue(nom, nil)
	if errors.Is(err, registry.ErrNotExist) {
		return garde.Valeur{}, false, nil
	}
	if err != nil && !errors.Is(err, registry.ErrShortBuffer) {
		return garde.Valeur{}, false, err
	}
	switch genre {
	case registry.DWORD, registry.QWORD:
		n, _, err := k.GetIntegerValue(nom)
		return garde.Valeur{Nombre: uint32(n), Entier: true}, true, err
	case registry.SZ, registry.EXPAND_SZ:
		s, _, err := k.GetStringValue(nom)
		return garde.Valeur{Texte: s}, true, err
	}
	return garde.Valeur{}, true, nil
}

func (registreWindows) Ecrire(cle, nom string, v garde.Valeur) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, cle, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if v.Entier {
		return k.SetDWordValue(nom, v.Nombre)
	}
	return k.SetStringValue(nom, v.Texte)
}

func (registreWindows) Supprimer(cle, nom string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cle, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(nom); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func (registreWindows) SupprimerSiVide(cle string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cle, registry.READ)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	i, err := k.Stat()
	k.Close()
	if err != nil || i.SubKeyCount > 0 || i.ValueCount > 0 {
		return err
	}
	return registry.DeleteKey(registry.LOCAL_MACHINE, cle)
}
