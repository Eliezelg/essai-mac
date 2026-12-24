//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Le pare-feu se règle par son interface officielle, INetFwPolicy2
// (learn.microsoft.com/windows/win32/api/netfw). Les rangs sont ceux des tables de méthodes de netfw.h.
const (
	cleRegles = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\FirewallRules`
	// Tout internet et le réseau local, sauf :
	//   - cet ordinateur lui-même (127.0.0.0/8 et ::1), où se trouve le relais ;
	//   - les serveurs que Google réserve au son et à l'image de Meet (74.125.247.128, 74.125.250.0/24, 142.250.82.0/24),
	//     qu'un relais ralentirait. Aucune page web n'y est servie.
	partout = "1.0.0.0-74.125.247.127,74.125.247.129-74.125.249.255,74.125.251.0-126.255.255.255," +
		"128.0.0.0-142.250.81.255,142.250.83.0-255.255.255.255,2000::/3,64:ff9b::/96,fc00::/7,fe80::/10"

	politiqueActif, politiqueRegles = 8, 18
	reglesAjouter, reglesRetirer    = 8, 9

	ecrireNom, ecrireDescription, ecrireProgramme, ecrireAdresses = 8, 10, 12, 24
	ecrireSens, ecrireEnVigueur, ecrireGroupe, ecrireProfils      = 28, 34, 36, 38
	ecrireAction                                                  = 42

	sensSortant, actionBloquer = 2, 0
	tousProfils, vrai          = 0x7fffffff, 0xffff
)

var (
	classePolitique = windows.GUID{Data1: 0xE2B3C97F, Data2: 0x6AE1, Data3: 0x41AC, Data4: [8]byte{0x81, 0x7A, 0xF6, 0xF9, 0x21, 0x66, 0xD7, 0xDD}}
	genrePolitique  = windows.GUID{Data1: 0x98325047, Data2: 0xC671, Data3: 0x4174, Data4: [8]byte{0x8D, 0x81, 0xDE, 0xFC, 0xD3, 0xF0, 0x31, 0x86}}
	classeRegle     = windows.GUID{Data1: 0x2C5BC43E, Data2: 0x3369, Data3: 0x4C33, Data4: [8]byte{0xAB, 0x0C, 0xBE, 0x94, 0x69, 0x67, 0x7A, 0xF4}}
	genreRegle      = windows.GUID{Data1: 0xAF230D27, Data2: 0xBABA, Data3: 0x4E42, Data4: [8]byte{0xAC, 0xED, 0xF5, 0x24, 0xF2, 0x2C, 0xFC, 0xE2}}
)

type parefeuWindows struct{}

func avecPolitique(f func(*objetCOM) error) error {
	return avecCOM(func() error {
		p, err := creerCOM(&classePolitique, &genrePolitique)
		if err != nil {
			return fmt.Errorf("pare-feu de Windows injoignable : %w", err)
		}
		defer p.liberer()
		return f(p)
	})
}

func avecRegles(f func(*objetCOM) error) error {
	return avecPolitique(func(p *objetCOM) error {
		var r *objetCOM
		if err := p.appeler(politiqueRegles, uintptr(unsafe.Pointer(&r))); err != nil {
			return err
		}
		defer r.liberer()
		return f(r)
	})
}

// decrireRegle prépare une règle en mémoire. Elle n'agit qu'une fois ajoutée au pare-feu.
func decrireRegle(programme string) (*objetCOM, error) {
	r, err := creerCOM(&classeRegle, &genreRegle)
	if err != nil {
		return nil, err
	}
	err = errors.Join(
		r.avecTexte(ecrireNom, nomDeRegle(programme)),
		r.avecTexte(ecrireDescription, "Posée par Filtre web : ce navigateur ne sort que par le filtre. Se retire avec lui."),
		r.avecTexte(ecrireGroupe, nomAffiche),
		r.avecTexte(ecrireProgramme, programme),
		r.avecTexte(ecrireAdresses, partout),
		r.appeler(ecrireSens, sensSortant),
		r.appeler(ecrireProfils, tousProfils),
		r.appeler(ecrireAction, actionBloquer),
		r.appeler(ecrireEnVigueur, vrai),
	)
	if err != nil {
		r.liberer()
		return nil, err
	}
	return r, nil
}

func retirerRegle(regles *objetCOM, nom string) error {
	err := regles.avecTexte(reglesRetirer, nom)
	if err == syscall.Errno(0x80070002) { // elle n'y est pas
		return nil
	}
	return err
}

func (parefeuWindows) Bloquer(programme string) error {
	if strings.ContainsAny(programme, "\"|\r\n") || !filepath.IsAbs(programme) {
		return errors.New("chemin de programme inattendu")
	}
	return avecRegles(func(regles *objetCOM) error {
		r, err := decrireRegle(programme)
		if err != nil {
			return err
		}
		defer r.liberer()
		// Une règle du même nom peut rester, désactivée par quelqu'un : elle est remplacée.
		if err := retirerRegle(regles, nomDeRegle(programme)); err != nil {
			return err
		}
		return regles.appeler(reglesAjouter, uintptr(unsafe.Pointer(r)))
	})
}

func (parefeuWindows) Debloquer(programme string) error {
	return avecRegles(func(regles *objetCOM) error { return retirerRegle(regles, nomDeRegle(programme)) })
}

// nosRegles lit nos règles là où Windows les range.
func nosRegles() ([]regle, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, cleRegles, registry.READ)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	noms, err := k.ReadValueNames(-1)
	if err != nil {
		return nil, err
	}
	var l []regle
	for _, n := range noms {
		s, _, err := k.GetStringValue(n)
		if err != nil {
			continue // règle retirée pendant la lecture
		}
		if r, ok := lireRegle(s); ok {
			if e, err := registry.ExpandString(r.programme); err == nil {
				r.programme = e
			}
			l = append(l, r)
		}
	}
	return l, nil
}

func (parefeuWindows) Bloques() (map[string]bool, error) {
	l, err := nosRegles()
	if err != nil {
		return nil, err
	}
	b := map[string]bool{}
	for _, r := range l {
		if r.enVigueur {
			b[strings.ToLower(r.programme)] = true
		}
	}
	return b, nil
}

func (parefeuWindows) ToutRetirer() error {
	l, err := nosRegles()
	if err != nil || len(l) == 0 {
		return err
	}
	return avecRegles(func(regles *objetCOM) error {
		var err error
		for _, r := range l { // une entrée par règle : deux règles du même nom sont retirées l'une après l'autre
			err = errors.Join(err, retirerRegle(regles, r.nom))
		}
		return err
	})
}

func (parefeuWindows) Actif() bool {
	const domaine, prive, public = 1, 2, 4
	tous := true
	err := avecPolitique(func(p *objetCOM) error {
		for _, profil := range []uintptr{domaine, prive, public} {
			var oui int16
			if err := p.appeler(politiqueActif, profil, uintptr(unsafe.Pointer(&oui))); err != nil {
				return err
			}
			tous = tous && oui != 0
		}
		return nil
	})
	return err == nil && tous
}
