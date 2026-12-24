//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"filtreweb/internal/journal"

	"golang.org/x/sys/windows"
)

// L'icône près de l'horloge fait afficher la fenêtre d'autorisation (win_fenetre.go) quand un site vient d'être bloqué,
// et une bulle quand la page bloquée n'est pas à l'écran.

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	registerClassEx     = user32.NewProc("RegisterClassExW")
	createWindowEx      = user32.NewProc("CreateWindowExW")
	defWindowProc       = user32.NewProc("DefWindowProcW")
	getMessage          = user32.NewProc("GetMessageW")
	translateMessage    = user32.NewProc("TranslateMessage")
	dispatchMessage     = user32.NewProc("DispatchMessageW")
	postMessage         = user32.NewProc("PostMessageW")
	postQuitMessage     = user32.NewProc("PostQuitMessage")
	loadIcon            = user32.NewProc("LoadIconW")
	createPopupMenu     = user32.NewProc("CreatePopupMenu")
	appendMenu          = user32.NewProc("AppendMenuW")
	trackPopupMenu      = user32.NewProc("TrackPopupMenu")
	destroyMenu         = user32.NewProc("DestroyMenu")
	getCursorPos        = user32.NewProc("GetCursorPos")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")
	registerWindowMsg   = user32.NewProc("RegisterWindowMessageW")
	enumWindows         = user32.NewProc("EnumWindows")
	isWindowVisible     = user32.NewProc("IsWindowVisible")
	getWindowText       = user32.NewProc("GetWindowTextW")
	isDialogMessage     = user32.NewProc("IsDialogMessageW")
	shellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
)

const (
	msgIcone   = 0x8001 // WM_APP + 1
	msgAvis    = 0x8002
	msgSite    = 0x8003 // un site bloqué est à l'écran : montrer la fenêtre
	msgReponse = 0x8004 // le filtre a répondu à la demande d'autorisation
	nimAjouter = 0
	nimChanger = 1
	nimRetirer = 2
)

type donneesIcone struct {
	taille       uint32
	fenetre      windows.Handle
	id           uint32
	drapeaux     uint32
	message      uint32
	icone        windows.Handle
	bulle        [128]uint16
	etat, masque uint32
	texte        [256]uint16
	version      uint32
	titre        [64]uint16
	genre        uint32
	guid         windows.GUID
	iconeBulle   windows.Handle
}

type classeFenetre struct {
	taille, style            uint32
	proc                     uintptr
	extraClasse, extraFen    int32
	instance, icone, curseur windows.Handle
	fond                     windows.Handle
	menu, nom                *uint16
	petite                   windows.Handle
}

type messageFenetre struct {
	fenetre windows.Handle
	message uint32
	w, l    uintptr
	heure   uint32
	x, y    int32
	_       uint32
}

type avis struct{ hote string }

var icone struct {
	sync.Mutex
	d        donneesIcone
	attente  []avis
	dernier  string // dernier site bloqué annoncé, proposé dans le menu et au clic sur la bulle
	aMontrer string
	recreer  uint32
}

func poser(d []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(d) {
		u = append(u[:len(d)-1:len(d)-1], 0)
	}
	copy(d, u)
}

func lancerIcone() {
	runtime.LockOSThread()
	if h, err := windows.CreateMutex(nil, false, u16(`Local\FiltreWebIcone`)); err == windows.ERROR_ALREADY_EXISTS || h == 0 {
		return
	}
	var inst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &inst)
	ic, _, _ := loadIcon.Call(uintptr(inst), 1)
	c := classeFenetre{proc: windows.NewCallback(fenetreIcone), instance: inst, nom: u16("FiltreWebIcone"), icone: windows.Handle(ic)}
	c.taille = uint32(unsafe.Sizeof(c))
	if r, _, _ := registerClassEx.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return
	}
	r, _, _ := registerWindowMsg.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated"))))
	icone.recreer = uint32(r)
	f, _, _ := createWindowEx.Call(0, uintptr(unsafe.Pointer(c.nom)), uintptr(unsafe.Pointer(u16(nomAffiche))), 0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	if f == 0 {
		return
	}
	icone.d = donneesIcone{fenetre: windows.Handle(f), id: 1, drapeaux: 1 | 2 | 4, message: msgIcone, icone: windows.Handle(ic)}
	icone.d.taille = uint32(unsafe.Sizeof(icone.d))
	poser(icone.d.bulle[:], nomAffiche)
	notifier(nimAjouter)
	go guetter(f)
	var m messageFenetre
	for {
		r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		if fen.f != 0 {
			if r, _, _ := isDialogMessage.Call(uintptr(fen.f), uintptr(unsafe.Pointer(&m))); r != 0 {
				continue
			}
		}
		translateMessage.Call(uintptr(unsafe.Pointer(&m)))
		dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func notifier(quoi uintptr) { shellNotifyIcon.Call(quoi, uintptr(unsafe.Pointer(&icone.d))) }

func fenetreIcone(f, m, w, l uintptr) uintptr {
	switch uint32(m) {
	case msgIcone:
		switch uint32(l) & 0xffff {
		case 0x0202, 0x0203: // clic gauche
			go ouvrir("journal")
		case 0x0205: // clic droit
			menuIcone(f)
		case 0x0405: // clic sur la bulle
			icone.Lock()
			h := icone.dernier
			icone.Unlock()
			montrerFenetre(h)
		}
		return 0
	case msgSite:
		icone.Lock()
		h := icone.aMontrer
		icone.dernier = h
		icone.Unlock()
		montrerFenetre(h)
		return 0
	case msgAvis:
		icone.Lock()
		if len(icone.attente) > 0 {
			a := icone.attente[0]
			icone.attente = icone.attente[1:]
			icone.dernier = a.hote
			icone.d.drapeaux = 1 | 2 | 4 | 0x10
			icone.d.genre = 4 | 0x10 | 0x80 // notre icône, sans son, sans déranger en heures calmes
			icone.d.iconeBulle = 0
			poser(icone.d.titre[:], a.hote+" est fermé")
			poser(icone.d.texte[:], "Clique ici pour l'ouvrir avec le code administrateur.")
			notifier(nimChanger)
			icone.d.drapeaux = 1 | 2 | 4
		}
		icone.Unlock()
		return 0
	case 0x0002: // fermeture
		notifier(nimRetirer)
		postQuitMessage.Call(0)
		return 0
	}
	if icone.recreer != 0 && uint32(m) == icone.recreer { // la barre des tâches a redémarré
		notifier(nimAjouter)
		return 0
	}
	r, _, _ := defWindowProc.Call(f, m, w, l)
	return r
}

func menuIcone(f uintptr) {
	m, _, _ := createPopupMenu.Call()
	if m == 0 {
		return
	}
	defer destroyMenu.Call(m)
	icone.Lock()
	h := icone.dernier
	icone.Unlock()
	if h != "" {
		appendMenu.Call(m, 0, 9, uintptr(unsafe.Pointer(u16("Autoriser "+h+"…"))))
		appendMenu.Call(m, 0x800, 0, 0)
	}
	for i, t := range []string{"Fenêtre administrateur", "Sites ouverts", "Réglages"} {
		appendMenu.Call(m, 0, uintptr(i+1), uintptr(unsafe.Pointer(u16(t))))
	}
	var p struct{ x, y int32 }
	getCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	setForegroundWindow.Call(f)
	r, _, _ := trackPopupMenu.Call(m, 0x0100|0x0002, uintptr(p.x), uintptr(p.y), 0, f, 0)
	if r >= 1 && r <= 3 {
		go ouvrir([]string{"journal", "sites", "reglages"}[r-1])
	} else if r == 9 {
		montrerFenetre(h)
	}
}

// guetter demande au service ce qui vient d'être bloqué, et regarde si c'est la page que la personne a sous les yeux.
func guetter(f uintptr) {
	var t tri
	dernier, premier := int64(0), true
	for {
		attendre := 25
		if premier {
			attendre = 0
		} else if t.occupe() {
			attendre = 1
		}
		var d struct {
			Evenements []journal.Evenement
			Dernier    int64
		}
		if err := demanderAuFiltre("GET", fmt.Sprintf("evenements?depuis=%d&attendre=%d", dernier, attendre), nil, &d); err != nil {
			tracer("guetter : %v", err)
			time.Sleep(2 * time.Second)
			continue
		}
		dernier = d.Dernier
		if premier { // ne pas annoncer ce qui date d'avant l'ouverture de la session
			premier = false
			continue
		}
		t.ajouter(d.Evenements, time.Now())
		titres := titresVisibles()
		fenetre, bulle := t.examiner(titres, time.Now())
		if len(d.Evenements) > 0 || fenetre != "" || bulle != "" {
			tracer("evenements %+v ; titres %q ; suspects %d ; fenetre %q ; bulle %q", d.Evenements, titres, len(t.suspects), fenetre, bulle)
		}
		if fenetre != "" {
			_ = demanderAuFiltre("POST", "demande", map[string]string{"hote": fenetre}, nil)
			icone.Lock()
			icone.aMontrer = fenetre
			icone.Unlock()
			postMessage.Call(f, msgSite, 0, 0)
		}
		if bulle != "" {
			icone.Lock()
			icone.attente = append(icone.attente, avis{bulle})
			icone.Unlock()
			postMessage.Call(f, msgAvis, 0, 0)
		}
		if len(t.suspects) > 0 {
			time.Sleep(200 * time.Millisecond)
		}
	}
}

// demanderAuFiltre parle au service, sur cet ordinateur.
func demanderAuFiltre(methode, chemin string, corps, reponse any) error {
	var b bytes.Buffer
	if corps != nil {
		_ = json.NewEncoder(&b).Encode(corps)
	}
	c := http.Client{Timeout: 40 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	q, err := http.NewRequest(methode, fmt.Sprintf("http://127.0.0.1:%d/api/%s", portInterface(), chemin), &b)
	if err != nil {
		return err
	}
	q.Header.Set("X-Filtre-Web", "1")
	r, err := c.Do(q)
	if err != nil {
		return errors.New("Le filtre ne répond pas. Réessaie dans quelques secondes.")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		var e refus
		if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&e) != nil || e.Erreur == "" {
			e.Erreur = "Le filtre a refusé la demande."
		}
		return &e
	}
	if reponse == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(reponse)
}

type refus struct {
	Erreur  string
	Attente int
}

func (e *refus) Error() string {
	if e.Attente <= 0 {
		return e.Erreur
	}
	if m := (e.Attente + 59) / 60; m > 1 {
		return fmt.Sprintf("%s Attends %d minutes.", e.Erreur, m)
	}
	return e.Erreur + " Attends une minute."
}

var tamponTitres struct {
	sync.Mutex
	l []string
}

var surFenetre = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(f, _ uintptr) uintptr {
		if r, _, _ := isWindowVisible.Call(f); r != 0 {
			b := make([]uint16, 512)
			if n, _, _ := getWindowText.Call(f, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))); n > 0 {
				tamponTitres.l = append(tamponTitres.l, windows.UTF16ToString(b[:n]))
			}
		}
		return 1
	})
})

// titresVisibles rend les titres des fenêtres ouvertes. Ils servent sur le moment et ne sont ni gardés ni envoyés.
func titresVisibles() []string {
	tamponTitres.Lock()
	defer tamponTitres.Unlock()
	tamponTitres.l = nil
	enumWindows.Call(surFenetre(), 0)
	return tamponTitres.l
}

// tracer écrit ce que fait le guetteur, seulement pendant un essai (FILTRE_TRACE).
func tracer(f string, a ...any) {
	n := os.Getenv("FILTRE_TRACE")
	if n == "" {
		return
	}
	if o, err := os.OpenFile(n, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintf(o, time.Now().Format("15:04:05.000 ")+f+"\n", a...)
		o.Close()
	}
}
