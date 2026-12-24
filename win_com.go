//go:build windows

package main

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Appels aux objets COM de Windows, sans dépendance.

var (
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	oleaut32         = windows.NewLazySystemDLL("oleaut32.dll")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	sysAllocString   = oleaut32.NewProc("SysAllocString")
	sysFreeString    = oleaut32.NewProc("SysFreeString")
)

type objetCOM struct{ methodes *[64]uintptr }

// appeler lance la méthode de ce rang dans la table de l'objet. Les pointeurs passés en argument restent valables
// pendant l'appel grâce à la directive.
//
//go:uintptrescapes
func (o *objetCOM) appeler(rang int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methodes[rang], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return resultatCOM(r)
}

func (o *objetCOM) liberer() { _ = o.appeler(2) }

// avecTexte appelle une méthode qui reçoit une chaîne de Windows (BSTR).
func (o *objetCOM) avecTexte(rang int, s string) error {
	b, _, _ := sysAllocString.Call(uintptr(unsafe.Pointer(u16(s))))
	if b == 0 {
		return windows.ERROR_NOT_ENOUGH_MEMORY
	}
	defer sysFreeString.Call(b)
	return o.appeler(rang, b)
}

func resultatCOM(r uintptr) error {
	if int32(r) < 0 {
		return syscall.Errno(uint32(r))
	}
	return nil
}

func creerCOM(classe, genre *windows.GUID) (*objetCOM, error) {
	const dansLeProgramme = 1
	var o *objetCOM
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(classe)), 0, dansLeProgramme, uintptr(unsafe.Pointer(genre)), uintptr(unsafe.Pointer(&o)))
	return o, resultatCOM(r)
}

// avecCOM prépare COM pour la durée de f, sur un même fil de Windows.
func avecCOM(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const dejaPret = syscall.Errno(1) // S_FALSE : prêt, mais à rendre quand même
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || err == dejaPret {
		defer windows.CoUninitialize()
	}
	return f()
}
