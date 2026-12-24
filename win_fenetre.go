//go:build windows

package main

import (
	"net/url"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// La fenêtre d'autorisation : elle s'affiche quand un site bloqué est à l'écran, et l'ouvre pour une heure, pour 24
// heures ou pour toujours, avec le code administrateur. Le code n'est ni gardé ni écrit : il part au service, sur cet
// ordinateur, et le champ est vidé.

var (
	gdi32               = windows.NewLazySystemDLL("gdi32.dll")
	createFont          = gdi32.NewProc("CreateFontW")
	setTextColor        = gdi32.NewProc("SetTextColor")
	setBkMode           = gdi32.NewProc("SetBkMode")
	getStockObject      = gdi32.NewProc("GetStockObject")
	getDpiForSystem     = user32.NewProc("GetDpiForSystem")
	getSystemMetrics    = user32.NewProc("GetSystemMetrics")
	adjustWindowRectEx  = user32.NewProc("AdjustWindowRectEx")
	setWindowPos        = user32.NewProc("SetWindowPos")
	showWindow          = user32.NewProc("ShowWindow")
	destroyWindow       = user32.NewProc("DestroyWindow")
	sendMessage         = user32.NewProc("SendMessageW")
	setWindowText       = user32.NewProc("SetWindowTextW")
	enableWindow        = user32.NewProc("EnableWindow")
	setFocus            = user32.NewProc("SetFocus")
	setTimer            = user32.NewProc("SetTimer")
	loadCursor          = user32.NewProc("LoadCursorW")
	flashWindow         = user32.NewProc("FlashWindow")
	getWindowTextLength = user32.NewProc("GetWindowTextLengthW")
)

const (
	idHeure, idJour, idToujours = 1, 101, 102 // 1 : bouton par défaut, choisi par Entrée
	idFermer                    = 2           // aussi Échap
	idCode, idTitre, idTexte    = 110, 111, 112
	idErreur, idEtiquette       = 113, 114
	largeur, hauteur            = 456, 268
	rouge, encre                = 0x1f32a5, 0x262b1b // couleurs Windows : bleu, vert, rouge
)

var fen struct {
	f        windows.Handle
	hote     string
	suivant  string
	enCours  bool
	fini     bool
	classe   bool
	controle map[int]windows.Handle

	sync.Mutex // protège reponse
	reponse    struct {
		hote, titre, texte string
		ok                 bool
	}
}

var polices = map[[2]uintptr]uintptr{}

func ecrire(id int, s string) {
	setWindowText.Call(uintptr(fen.controle[id]), uintptr(unsafe.Pointer(u16(s))))
}

// montrerFenetre propose d'ouvrir ce site. À appeler depuis le fil des fenêtres.
func montrerFenetre(hote string) {
	tracer("montrer %s, en place %v %s fini %v", hote, fen.f, fen.hote, fen.fini)
	if hote == "" {
		return
	}
	if fen.f != 0 {
		n, _, _ := getWindowTextLength.Call(uintptr(fen.controle[idCode]))
		if fen.hote != hote && !fen.fini && (n > 0 || fen.enCours) {
			fen.suivant = hote // la personne est en train de taper : ne pas changer le site sous ses doigts
			return
		}
		if fen.hote == hote && !fen.fini {
			return
		}
		destroyWindow.Call(uintptr(fen.f))
	}
	var p struct {
		Nom            string
		Entier, Ouvert bool
	}
	if err := demanderAuFiltre("GET", "portee?hote="+url.QueryEscape(hote), nil, &p); err != nil || p.Ouvert {
		tracer("rien à montrer : %v %+v", err, p)
		return
	}
	creerFenetre(hote, p.Nom, p.Entier)
}

func creerFenetre(hote, nom string, entier bool) {
	inst := uintptr(0)
	_ = windows.GetModuleHandleEx(0, nil, (*windows.Handle)(unsafe.Pointer(&inst)))
	if !fen.classe {
		cur, _, _ := loadCursor.Call(0, 32512)
		blanc, _, _ := getStockObject.Call(0)
		c := classeFenetre{proc: windows.NewCallback(fenetreSite), instance: windows.Handle(inst), nom: u16("FiltreWebSite"), icone: icone.d.icone, petite: icone.d.icone,
			curseur: windows.Handle(cur), fond: windows.Handle(blanc)}
		c.taille = uint32(unsafe.Sizeof(c))
		if r, _, _ := registerClassEx.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
			return
		}
		fen.classe = true
	}
	ppp := uintptr(96)
	if getDpiForSystem.Find() == nil {
		if r, _, _ := getDpiForSystem.Call(); r >= 96 {
			ppp = r
		}
	}
	e := func(x int) uintptr { return uintptr(x) * ppp / 96 }
	const style, etendu = 0x80000000 | 0x00C00000 | 0x00080000, 0x8 | 0x10000 // fenêtre avec titre, au premier plan
	r := [4]int32{0, 0, int32(e(largeur)), int32(e(hauteur))}
	adjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), style, 0, etendu)
	l, h := uintptr(r[2]-r[0]), uintptr(r[3]-r[1])
	ecranL, _, _ := getSystemMetrics.Call(0)
	ecranH, _, _ := getSystemMetrics.Call(1)
	x, y := (ecranL-min(l, ecranL))/2, (ecranH-min(h, ecranH))/3
	f, _, err := createWindowEx.Call(etendu, uintptr(unsafe.Pointer(u16("FiltreWebSite"))), uintptr(unsafe.Pointer(u16("Filtre web : site fermé"))), style, x, y, l, h, 0, 0, inst, 0)
	tracer("fenêtre créée : %v %v", f, err)
	if f == 0 {
		return
	}
	fen.f, fen.hote, fen.enCours, fen.fini, fen.controle = windows.Handle(f), hote, false, false, map[int]windows.Handle{}
	police := func(taille int, gras uintptr) uintptr {
		k := [2]uintptr{e(taille), gras}
		if p, ok := polices[k]; ok {
			return p
		}
		p, _, _ := createFont.Call(-e(taille), 0, 0, 0, gras, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u16("Segoe UI"))))
		polices[k] = p
		return p
	}
	titre, normale, grasse := police(21, 600), police(15, 400), police(15, 600)
	poserControle := func(id int, classe, texte string, style uintptr, x, y, l, h int, police uintptr) {
		bord := uintptr(0)
		if classe == "EDIT" {
			bord = 0x200
		}
		c, _, _ := createWindowEx.Call(bord, uintptr(unsafe.Pointer(u16(classe))), uintptr(unsafe.Pointer(u16(texte))), 0x40000000|0x10000000|style, e(x), e(y), e(l), e(h), f, uintptr(id), inst, 0)
		sendMessage.Call(c, 0x30, police, 1)
		fen.controle[id] = windows.Handle(c)
	}
	const points, sansPrefixe, tab = 0x4000, 0x80, 0x10000
	quoi := "Ce site n'est pas dans la liste. Avec le code, tu ouvres tout " + nom + "."
	if !entier {
		quoi = "Ce site n'est pas dans la liste. Avec le code, tu ouvres seulement cette adresse."
	}
	poserControle(idTitre, "STATIC", hote+" est fermé", points|sansPrefixe, 24, 18, 408, 30, titre)
	poserControle(idTexte, "STATIC", quoi, sansPrefixe, 24, 52, 408, 42, normale)
	poserControle(idEtiquette, "STATIC", "Code administrateur", 0, 24, 100, 408, 20, grasse)
	poserControle(idCode, "EDIT", "", tab|0x20|0x80, 24, 122, 408, 30, normale) // ES_PASSWORD, ES_AUTOHSCROLL
	sendMessage.Call(uintptr(fen.controle[idCode]), 0xC5, 200, 0)
	poserControle(idErreur, "STATIC", "", sansPrefixe, 24, 158, 408, 20, normale)
	poserControle(idHeure, "BUTTON", "1 heure", tab|1, 24, 184, 128, 34, grasse)
	poserControle(idJour, "BUTTON", "24 heures", tab, 164, 184, 128, 34, grasse)
	poserControle(idToujours, "BUTTON", "Toujours", tab, 304, 184, 128, 34, grasse)
	poserControle(idFermer, "BUTTON", "Laisser fermé", tab, 304, 226, 128, 30, normale)
	showWindow.Call(f, 5)
	setForegroundWindow.Call(f)
	setFocus.Call(uintptr(fen.controle[idCode]))
	flashWindow.Call(f, 1)
}

func fenetreSite(f, m, w, l uintptr) uintptr {
	switch uint32(m) {
	case 0x0111: // bouton
		switch int(w & 0xffff) {
		case idHeure:
			demanderOuverture("1h")
		case idJour:
			demanderOuverture("24h")
		case idToujours:
			demanderOuverture("toujours")
		case idFermer:
			destroyWindow.Call(f)
		}
		return 0
	case 0x0138: // couleur d'un texte
		c := uintptr(encre)
		if windows.Handle(l) == fen.controle[idErreur] {
			c = rouge
		}
		setTextColor.Call(w, c)
		setBkMode.Call(w, 1)
		r, _, _ := getStockObject.Call(0)
		return r
	case msgReponse:
		repondreFenetre(f)
		return 0
	case 0x0113: // fin de l'affichage du succès
		destroyWindow.Call(f)
		return 0
	case 0x0010:
		destroyWindow.Call(f)
		return 0
	case 0x0002:
		if windows.Handle(f) == fen.f {
			fen.f = 0
			if s := fen.suivant; s != "" {
				fen.suivant = ""
				icone.Lock()
				icone.aMontrer = s
				icone.Unlock()
				postMessage.Call(uintptr(icone.d.fenetre), msgSite, 0, 0)
			}
		}
		return 0
	}
	r, _, _ := defWindowProc.Call(f, m, w, l)
	return r
}

func demanderOuverture(duree string) {
	if fen.enCours || fen.fini {
		return
	}
	b := make([]uint16, 256)
	n, _, _ := getWindowText.Call(uintptr(fen.controle[idCode]), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	if n == 0 {
		ecrire(idErreur, "Entre d'abord le code.")
		setFocus.Call(uintptr(fen.controle[idCode]))
		return
	}
	code := windows.UTF16ToString(b[:n])
	clear(b)
	activer(false)
	ecrire(idErreur, "")
	fen.enCours = true
	hote, f := fen.hote, fen.f
	go func() {
		var r struct {
			Nom string
			Fin *time.Time
		}
		err := demanderAuFiltre("POST", "autoriser", map[string]string{"hote": hote, "duree": duree, "code": code}, &r)
		fen.Lock()
		fen.reponse.hote, fen.reponse.ok = hote, err == nil
		if err != nil {
			fen.reponse.texte = err.Error()
		} else if r.Fin == nil {
			fen.reponse.texte = "Pour toujours. "
		} else {
			fen.reponse.texte = "Jusqu'à " + r.Fin.Local().Format("15:04") + map[bool]string{true: "", false: " demain"}[r.Fin.Local().YearDay() == time.Now().YearDay()] + ". "
		}
		fen.reponse.titre = r.Nom + " est ouvert"
		fen.Unlock()
		postMessage.Call(uintptr(f), msgReponse, 0, 0)
	}()
}

func activer(oui bool) {
	v := uintptr(0)
	if oui {
		v = 1
	}
	for _, id := range []int{idCode, idHeure, idJour, idToujours} {
		enableWindow.Call(uintptr(fen.controle[id]), v)
	}
}

func repondreFenetre(f uintptr) {
	fen.enCours = false
	fen.Lock()
	r := fen.reponse
	fen.Unlock()
	if r.hote != fen.hote {
		return
	}
	ecrire(idCode, "")
	if !r.ok {
		activer(true)
		ecrire(idErreur, r.texte)
		setFocus.Call(uintptr(fen.controle[idCode]))
		return
	}
	fen.fini = true
	ecrire(idTitre, r.titre)
	ecrire(idTexte, r.texte+"Recharge la page (touche F5) pour la voir.")
	for _, id := range []int{idEtiquette, idCode, idErreur, idHeure, idJour, idToujours} {
		showWindow.Call(uintptr(fen.controle[id]), 0)
	}
	ecrire(idFermer, "Fermer")
	setFocus.Call(uintptr(fen.controle[idFermer]))
	setTimer.Call(f, 1, 6000, 0)
}
