//go:build windows

package main

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Seuls le système et les administrateurs lisent et écrivent dans nos dossiers.
const droitsDossier = "O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// preparerDossier crée le dossier avec ces droits, ou les remet. N'importe quel compte peut créer un dossier dans
// ProgramData : celui qui n'appartient ni au système ni aux administrateurs n'est pas digne de confiance, il est refait.
func preparerDossier(d string) error {
	sd, err := windows.SecurityDescriptorFromString(droitsDossier)
	if err != nil {
		return err
	}
	creer := func() error {
		sa := windows.SecurityAttributes{SecurityDescriptor: sd}
		sa.Length = uint32(unsafe.Sizeof(sa))
		return windows.CreateDirectory(u16(d), &sa)
	}
	if err := creer(); !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	if !dossierDeConfiance(d) {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
		return creer()
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(d, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func dossierDeConfiance(d string) bool {
	a, err := windows.GetFileAttributes(u16(d))
	if err != nil || a&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false
	}
	sd, err := windows.GetNamedSecurityInfo(d, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	p, _, err := sd.Owner()
	return err == nil && (p.IsWellKnown(windows.WinLocalSystemSid) || p.IsWellKnown(windows.WinBuiltinAdministratorsSid))
}
