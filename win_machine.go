//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"filtreweb/internal/garde"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type machineWindows struct{}

func cheminProcessus(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 1024)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(h, 0, &b[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(b[:n])
}

func processus() map[uint32]string {
	r := map[uint32]string{}
	s, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return r
	}
	defer windows.CloseHandle(s)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(s, &e); err == nil; err = windows.Process32Next(s, &e) {
		if c := cheminProcessus(e.ProcessID); c != "" {
			r[e.ProcessID] = c
		}
	}
	return r
}

func (machineWindows) EnCours() []string {
	vu := map[string]bool{}
	var l []string
	for _, c := range processus() {
		if k := strings.ToLower(c); !vu[k] {
			vu[k] = true
			l = append(l, c)
		}
	}
	return l
}

// Installes cherche les navigateurs là où Windows les déclare, et aux emplacements habituels de chaque compte.
func (machineWindows) Installes() []string {
	vu := map[string]bool{}
	var l []string
	ajouter := func(c string) {
		c = strings.Trim(strings.TrimSpace(c), `"`)
		k := strings.ToLower(c)
		if !strings.HasSuffix(k, ".exe") || vu[k] {
			return
		}
		if i, err := os.Stat(c); err != nil || i.IsDir() {
			return
		}
		vu[k] = true
		l = append(l, c)
	}
	exe := []string{"chrome.exe", "msedge.exe", "firefox.exe", "brave.exe", "opera.exe", "vivaldi.exe", "chromium.exe", "iexplore.exe"}
	lireCle := func(racine registry.Key, prefixe string) {
		for _, base := range []string{`SOFTWARE\`, `SOFTWARE\WOW6432Node\`} {
			for _, e := range exe {
				if k, err := registry.OpenKey(racine, prefixe+base+`Microsoft\Windows\CurrentVersion\App Paths\`+e, registry.QUERY_VALUE); err == nil {
					if s, _, err := k.GetStringValue(""); err == nil {
						ajouter(s)
					}
					k.Close()
				}
			}
			c := prefixe + base + `Clients\StartMenuInternet`
			k, err := registry.OpenKey(racine, c, registry.READ)
			if err != nil {
				continue
			}
			noms, _ := k.ReadSubKeyNames(-1)
			k.Close()
			for _, n := range noms {
				if k, err := registry.OpenKey(racine, c+`\`+n+`\shell\open\command`, registry.QUERY_VALUE); err == nil {
					if s, _, err := k.GetStringValue(""); err == nil {
						if strings.HasPrefix(s, `"`) {
							s, _, _ = strings.Cut(s[1:], `"`)
						}
						ajouter(s)
					}
					k.Close()
				}
			}
		}
	}
	lireCle(registry.LOCAL_MACHINE, "")
	if noms, err := registry.USERS.ReadSubKeyNames(-1); err == nil {
		for _, n := range noms {
			lireCle(registry.USERS, n+`\`)
		}
	}
	comptes := filepath.Join(filepath.VolumeName(os.Getenv("SystemRoot"))+`\`, "Users", "*", "AppData", "Local")
	var modeles []string
	for _, r := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), comptes, filepath.Join(comptes, "Programs")} {
		if r == "" {
			continue
		}
		for _, s := range []string{`Google\Chrome*\Application\chrome.exe`, `Microsoft\Edge*\Application\msedge.exe`, `BraveSoftware\Brave-Browser*\Application\brave.exe`,
			`Mozilla Firefox*\firefox.exe`, `Firefox*\firefox.exe`, `Opera*\opera.exe`, `Vivaldi\Application\vivaldi.exe`, `Chromium\Application\chrome.exe`, `Yandex\YandexBrowser\Application\browser.exe`} {
			modeles = append(modeles, filepath.Join(r, s))
		}
	}
	for _, m := range modeles {
		f, _ := filepath.Glob(m)
		for _, c := range f {
			ajouter(c)
		}
	}
	return l
}

// Infos lit la description et le nom d'origine inscrits dans le programme.
func (machineWindows) Infos(programme string) (i garde.Infos) {
	n, err := windows.GetFileVersionInfoSize(programme, nil)
	if err != nil || n == 0 || n > 1<<20 {
		return i
	}
	b := make([]byte, n)
	if windows.GetFileVersionInfo(programme, 0, n, unsafe.Pointer(&b[0])) != nil {
		return i
	}
	var p unsafe.Pointer
	var t uint32
	langues := []string{"040904B0", "040904E4", "000004B0"}
	if windows.VerQueryValue(unsafe.Pointer(&b[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&p), &t) == nil && t >= 4 {
		x := unsafe.Slice((*uint16)(p), 2)
		langues = append([]string{hexa4(x[0]) + hexa4(x[1])}, langues...)
	}
	lire := func(champ string) string {
		for _, l := range langues {
			var p unsafe.Pointer
			var t uint32
			if windows.VerQueryValue(unsafe.Pointer(&b[0]), `\StringFileInfo\`+l+`\`+champ, unsafe.Pointer(&p), &t) == nil && t > 0 && t < 4096 {
				return windows.UTF16ToString(unsafe.Slice((*uint16)(p), t))
			}
		}
		return ""
	}
	i.Description, i.Origine = lire("FileDescription"), lire("OriginalFilename")
	return i
}

func hexa4(v uint16) string {
	const h = "0123456789ABCDEF"
	return string([]byte{h[v>>12], h[v>>8&15], h[v>>4&15], h[v&15]})
}

// ---- quel programme a ouvert cette connexion ? ----

var getExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

type ligneTCP struct{ etat, adrL, portL, adrD, portD, pid uint32 }

var noms struct {
	sync.Mutex
	parPid map[uint32]nomPid
}

type nomPid struct {
	nom  string
	vieu time.Time
}

func programmeDuPort(port int) string {
	const toutesAvecPid, ipv4 = 5, 2 // TCP_TABLE_OWNER_PID_ALL, AF_INET
	t := uint32(64 << 10)
	var b []byte
	for i := 0; i < 4; i++ {
		b = make([]byte, t)
		r, _, _ := getExtendedTcpTable.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&t)), 0, ipv4, toutesAvecPid, 0)
		if r == 0 {
			break
		}
		if r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return ""
		}
		b = nil
		t += 16 << 10
	}
	if len(b) < 4 {
		return ""
	}
	n := *(*uint32)(unsafe.Pointer(&b[0]))
	if uint64(n)*uint64(unsafe.Sizeof(ligneTCP{}))+4 > uint64(len(b)) {
		return ""
	}
	for i := uint32(0); i < n; i++ {
		l := (*ligneTCP)(unsafe.Pointer(&b[4+uintptr(i)*unsafe.Sizeof(ligneTCP{})]))
		p := int(l.portL>>8&0xff | l.portL&0xff<<8)
		if p != port || l.adrL != 0x0100007f || int(l.pid) == os.Getpid() {
			continue
		}
		noms.Lock()
		defer noms.Unlock()
		if x, ok := noms.parPid[l.pid]; ok && time.Since(x.vieu) < 30*time.Second {
			return x.nom
		}
		if noms.parPid == nil || len(noms.parPid) > 500 {
			noms.parPid = map[uint32]nomPid{}
		}
		s := ""
		if c := cheminProcessus(l.pid); c != "" {
			s = garde.NomAffiche(c)
		}
		noms.parPid[l.pid] = nomPid{s, time.Now()}
		return s
	}
	return ""
}
