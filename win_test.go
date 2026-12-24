//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ces essais lisent le pare-feu et préparent une règle en mémoire. Ils ne changent rien dans Windows.

func (o *objetCOM) lireTexte(t *testing.T, rang int) string {
	t.Helper()
	var p *uint16
	if err := o.appeler(rang, uintptr(unsafe.Pointer(&p))); err != nil {
		t.Fatal(rang, err)
	}
	defer sysFreeString.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p)
}

func (o *objetCOM) lireNombre(t *testing.T, rang int) int32 {
	t.Helper()
	var n int32
	if err := o.appeler(rang, uintptr(unsafe.Pointer(&n))); err != nil {
		t.Fatal(rang, err)
	}
	return n
}

func TestRegleEnMemoire(t *testing.T) {
	const opera = `C:\Opera é\opera.exe`
	err := avecCOM(func() error {
		r, err := decrireRegle(opera)
		if err != nil {
			return err
		}
		defer r.liberer()
		// La lecture d'un réglage est juste avant son écriture dans la table.
		if n, p, g := r.lireTexte(t, ecrireNom-1), r.lireTexte(t, ecrireProgramme-1), r.lireTexte(t, ecrireGroupe-1); n != nomDeRegle(opera) || p != opera || g != nomAffiche {
			t.Error(n, p, g)
		}
		if s, a, p, e := r.lireNombre(t, ecrireSens-1), r.lireNombre(t, ecrireAction-1), r.lireNombre(t, ecrireProfils-1), int16(r.lireNombre(t, ecrireEnVigueur-1)); s != sensSortant || a != actionBloquer || p != tousProfils || e != -1 {
			t.Error(s, a, p, e)
		}
		t.Log(r.lireTexte(t, ecrireAdresses-1))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLectureDuParefeu(t *testing.T) {
	const compter, chercher = 7, 10
	err := avecRegles(func(r *objetCOM) error {
		if n := r.lireNombre(t, compter); n < 1 {
			t.Error("aucune règle lue :", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nosRegles(); err != nil {
		t.Fatal(err)
	}
	t.Log("pare-feu en marche :", parefeuWindows{}.Actif())
}

func TestDossierDeConfiance(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if dossierDeConfiance(filepath.Join(d, "x")) || dossierDeConfiance(filepath.Join(d, "absent")) {
		t.Error("fichier ou dossier absent accepté")
	}
	if !dossierDeConfiance(dossierConnu(windows.FOLDERID_ProgramData, `C:\ProgramData`)) {
		t.Error("dossier du système refusé")
	}
	if !windows.GetCurrentProcessToken().IsElevated() && dossierDeConfiance(d) {
		t.Error("dossier d'un compte ordinaire accepté")
	}
}

func TestPremierCodeRefuse(t *testing.T) {
	for _, e := range []string{"", "abc", "zz"} {
		if permettrePremierCode(e) == nil {
			t.Error(e)
		}
	}
	if resultatCOM(0x80070002) != syscall.Errno(0x80070002) || resultatCOM(1) != nil {
		t.Error("résultat COM mal lu")
	}
}
