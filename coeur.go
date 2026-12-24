package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"filtreweb/internal/alerte"
	"filtreweb/internal/distance"
	"filtreweb/internal/etat"
	"filtreweb/internal/garde"
	"filtreweb/internal/journal"
	"filtreweb/internal/panneau"
	"filtreweb/internal/relais"
)

const version = "4.0.0"

// systeme est ce qui dépend de Windows.
type systeme struct {
	registre  garde.Registre
	parefeu   garde.Parefeu
	machine   garde.Machine
	programme func(port int) string
	// retraitPossible est demandé avant tout retrait, desinstaller le lance.
	retraitPossible func() error
	desinstaller    func() error
	// copie est le troisième exemplaire des réglages, temoin leur empreinte gardée ailleurs.
	copie  string
	temoin etat.Temoin
	// demarrage rend l'heure de démarrage de l'ordinateur, 0 si elle est inconnue.
	demarrage func() int64
	// signes annonce la mise en veille ou l'extinction de l'ordinateur (alerte.Extinction, alerte.Presence).
	signes <-chan alerte.Genre
}

// Causes d'arrêt, données par le service.
var (
	arretALaMain      = errors.New("arrêt à la main")
	arretInstallation = errors.New("arrêt pendant une installation de Windows Installer")
	arretOrdinaire    = errors.New("arrêt de l'ordinateur")
)

func fichierArret(dossier string) string { return filepath.Join(dossier, "arret-installation.txt") }

// signalAuDemarrage compare la version à celle de la dernière fois. Un service arrêté pendant une installation l'a sans
// doute été pour une mise à jour ; si la version n'a pas changé, c'était un arrêt à la main.
func signalAuDemarrage(dossier string, actif bool) alerte.Genre {
	f := filepath.Join(dossier, "version.txt")
	b, _ := os.ReadFile(f)
	_, err := os.Stat(fichierArret(dossier))
	arrete, avant := err == nil, string(b)
	_ = os.Remove(fichierArret(dossier))
	if avant != version {
		_ = os.WriteFile(f, []byte(version), 0o600)
	}
	switch {
	case !actif || avant == "":
		return ""
	case avant != version:
		return alerte.MiseAJour
	case arrete:
		return alerte.Arret
	}
	return ""
}

// executer lance le filtre et ne rend la main qu'à l'arrêt demandé par ctx, dont la cause dit s'il est normal.
func executer(ctx context.Context, dossier string, s systeme, noter func(string, ...any)) error {
	m, err := etat.OuvrirAvecTemoin(filepath.Join(dossier, "reglages.json"), s.copie, s.temoin)
	if err != nil {
		noter("réglages : %v", err)
	}
	m.Horloge = filepath.Join(dossier, "horloge.txt")
	if x := m.SurveillerHorloge(); x > 0 {
		noter("l'heure a reculé de %s pendant l'arrêt : les ouvertures temporaires gardent leur durée", x.Round(time.Second))
	}
	boite := &alerte.Boite{Dossier: filepath.Join(dossier, "alertes")}
	reveil := make(chan struct{}, 1)
	signaler := func(g alerte.Genre) {
		if _, err := boite.Deposer(g); err != nil {
			noter("signal %s : %v", g, err)
		}
		noter("signal : %s", g)
		select {
		case reveil <- struct{}{}:
		default:
		}
	}
	var contact atomic.Int64
	// vider envoie ce qui attend ; signe donne en plus un signe de vie.
	vider := func(ctx context.Context, signe alerte.Genre) error {
		l := m.Lire().Alerte
		err := boite.Vider(ctx, l)
		if err == nil && signe != "" && l != nil && !l.Perdu {
			err = alerte.Signe(ctx, *l, signe)
		}
		if errors.Is(err, alerte.ErrPlusInscrit) {
			_ = m.Changer(func(c *etat.Config) error {
				if c.Alerte != nil {
					c.Alerte.Perdu = true
				}
				return nil
			})
		}
		if err == nil && l != nil && !l.Perdu {
			contact.Store(time.Now().Unix())
		}
		return err
	}
	if m.Altere() {
		signaler(alerte.Reglages)
	}
	if g := signalAuDemarrage(dossier, m.Lire().Actif); g != "" {
		signaler(g)
	}
	if m.Clos() {
		noter("réglages effacés ou modifiés, aucune bonne copie : tout est fermé jusqu'à ce qu'un nouveau code soit choisi")
	}
	// Le fichier « en-marche » reste si le programme a été coupé de force. Il ne compte que pour le même démarrage :
	// une panne de courant n'est pas un signal.
	enMarche := filepath.Join(dossier, "en-marche.txt")
	if s.demarrage != nil {
		b, err := os.ReadFile(enMarche)
		if err == nil && m.Lire().Actif {
			var avant int64
			if _, err := fmt.Sscan(string(b), &avant); err == nil && avant-s.demarrage() < 60 && s.demarrage()-avant < 60 {
				signaler(alerte.Coupure)
			}
		}
		_ = os.WriteFile(enMarche, []byte(fmt.Sprint(s.demarrage())), 0o600)
	}
	j := journal.Ouvrir(filepath.Join(dossier, "journal.json"))

	c := m.Lire()
	ecouteUI, portUI, err := ecouter(c.PortUI)
	if err != nil {
		return fmt.Errorf("interface : %w", err)
	}
	ecouteRelais, portRelais, err := ecouter(c.PortMand)
	if err != nil {
		return fmt.Errorf("relais : %w", err)
	}
	if portUI != c.PortUI || portRelais != c.PortMand {
		if err := m.Changer(func(c *etat.Config) error { c.PortUI, c.PortMand = portUI, portRelais; return nil }); err != nil {
			noter("%v", err)
		}
	}
	// Le raccourci et l'icône lisent l'adresse ici, sans avoir accès aux réglages.
	ecrirePort(dossier, portUI, noter)

	r := &relais.Relais{Moteur: m, Journal: j, Programme: s.programme,
		AdresseUI: func() string { return fmt.Sprintf("http://127.0.0.1:%d/", portUI) }}

	var enRetrait atomic.Bool
	g := &garde.Garde{
		Registre: s.registre, Parefeu: s.parefeu, Machine: s.machine,
		Port:  func() int { return portRelais },
		Voulu: func() bool { return m.Lire().Actif && !enRetrait.Load() },
		LireAvant: func() garde.Avant {
			a := garde.Avant{}
			for k, v := range m.Lire().Avant {
				a[k] = v
			}
			return a
		},
		GarderAvant: func(a garde.Avant) error {
			return m.Changer(func(c *etat.Config) error { c.Avant = map[string]json.RawMessage(a); return nil })
		},
		Permis: m.ProgrammePermis,
		Noter:  noter,
		Altere: limiter(func(q string) { signaler(alerte.Genre(q)) }),
	}

	p := &panneau.Panneau{
		Moteur: m, Journal: j, Version: version,
		JetonInstall: func() string {
			b, _ := os.ReadFile(filepath.Join(dossier, "installation.txt"))
			return strings.TrimSpace(string(b))
		},
		Apres: func() { r.Couper() },
		Activer: func() {
			_ = os.Remove(filepath.Join(dossier, "installation.txt"))
			g.Remettre()
		},
		Verifier: func() []garde.Point {
			if !m.Lire().Actif {
				return []garde.Point{{Nom: "Filtre", Etat: "attention", Detail: "Le filtre n'est pas encore en route."}}
			}
			return g.Verifier()
		},
		Coupes: g.Coupes, Appliquer: g.Tour,
		Boite: boite,
		Envoyer: func() error {
			ctx, fin := context.WithTimeout(context.Background(), 20*time.Second)
			defer fin()
			return vider(ctx, "")
		},
		Contact: func() time.Time {
			if t := contact.Load(); t > 0 {
				return time.Unix(t, 0)
			}
			return time.Time{}
		},
		Desinstaller: func() error {
			if s.retraitPossible != nil {
				if err := s.retraitPossible(); err != nil {
					return err
				}
			}
			// Le code a été donné : la personne prévenue l'apprend, mais un avertisseur muet n'empêche pas de retirer le filtre.
			if m.Lire().Alerte != nil {
				_, _ = boite.Deposer(alerte.Desinstalle)
				ctx, fin := context.WithTimeout(context.Background(), 8*time.Second)
				if err := vider(ctx, ""); err != nil {
					noter("%v", err)
				}
				fin()
			}
			enRetrait.Store(true)
			if err := g.Retirer(); err != nil {
				noter("retrait : %v", err)
			}
			return s.desinstaller()
		},
	}

	// Les erreurs de code comptent encore après un redémarrage.
	type essais struct {
		Erreurs int       `json:"erreurs"`
		Jusqua  time.Time `json:"jusqua"`
	}
	fichierEssais := filepath.Join(dossier, "essais.json")
	if b, err := os.ReadFile(fichierEssais); err == nil {
		var e essais
		if json.Unmarshal(b, &e) == nil {
			p.Verrou.Reprendre(e.Erreurs, e.Jusqua)
		}
	}
	p.Verrou.Garder = func(n int, j time.Time) {
		b, _ := json.Marshal(essais{n, j})
		if err := os.WriteFile(fichierEssais, b, 0o600); err != nil {
			noter("essais de code : %v", err)
		}
	}

	nom, _ := os.Hostname()
	acces := &distance.Service{
		Lire: func() *distance.Lien { return m.Lire().Distance },
		Garder: func(l *distance.Lien) error {
			return m.Changer(func(c *etat.Config) error { c.Distance = l; return nil })
		},
		Porte: &distance.Porte{Nom: nom}, Fichier: filepath.Join(dossier, "distance.json"), Noter: noter,
	}
	acces.Porte.Consigner = acces.Consigner
	p.Distance = acces
	interfaceLocale := p.Gestionnaire()
	acces.Porte.Interface = interfaceLocale
	go acces.Demarrer(ctx)

	su := &http.Server{Handler: interfaceLocale, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, MaxHeaderBytes: 64 << 10}
	sr := r.Serveur()
	pannes := make(chan error, 2)
	go func() { pannes <- su.Serve(ecouteUI) }()
	go func() { pannes <- sr.Serve(ecouteRelais) }()
	go g.Demarrer(ctx)
	noter("version %s en route, interface %d, relais %d", version, portUI, portRelais)

	go func() { // courrier : tout de suite quand il se passe quelque chose, sinon un signe de vie toutes les six heures
		essai, vie := time.NewTicker(time.Minute), time.Time{}
		defer essai.Stop()
		for {
			signe := alerte.Genre("")
			if time.Since(vie) > 6*time.Hour {
				signe = alerte.Presence
			}
			if signe != "" || boite.EnAttente() > 0 {
				c, fin := context.WithTimeout(ctx, 30*time.Second)
				if vider(c, signe) == nil && signe != "" {
					vie = time.Now()
				}
				fin()
			}
			select {
			case <-ctx.Done():
				return
			case <-essai.C:
			case <-reveil:
			case g := <-s.signes:
				c, fin := context.WithTimeout(ctx, 5*time.Second)
				_ = vider(c, g)
				fin()
			}
		}
	}()
	signerReglages := limiter(func(string) { signaler(alerte.Reglages) })

	entretien := time.NewTicker(5 * time.Second)
	defer entretien.Stop()
	tours := 0
	for {
		select {
		case <-ctx.Done():
			_ = os.Remove(enMarche)
			fin, annuler := context.WithTimeout(context.Background(), 4*time.Second)
			defer annuler()
			if context.Cause(ctx) == arretALaMain && m.Lire().Actif && !enRetrait.Load() {
				signaler(alerte.Arret)
				_ = vider(fin, "")
			} else if !enRetrait.Load() {
				if context.Cause(ctx) == arretInstallation {
					_ = os.WriteFile(fichierArret(dossier), nil, 0o600)
				}
				_ = vider(fin, alerte.Extinction)
			}
			_ = su.Shutdown(fin)
			_ = sr.Close()
			return j.Enregistrer()
		case err := <-pannes:
			if !errors.Is(err, http.ErrServerClosed) {
				_ = j.Enregistrer()
				return err
			}
		case <-entretien.C:
			if x := m.SurveillerHorloge(); x > 0 {
				noter("l'heure a reculé de %s : les ouvertures temporaires gardent leur durée", x.Round(time.Second))
			}
			m.Menage()
			r.Couper()
			if m.Controler() {
				signerReglages("reglages")
			}
			if tours++; tours%6 == 0 {
				if err := j.Enregistrer(); err != nil {
					noter("journal : %v", err)
				}
			}
		}
	}
}

// limiter laisse passer un même signal une fois par heure : quelqu'un qui insiste ne doit pas noyer la personne prévenue.
func limiter(f func(string)) func(string) {
	var mu sync.Mutex
	dernier := map[string]time.Time{}
	return func(q string) {
		mu.Lock()
		passe := time.Since(dernier[q]) > time.Hour
		if passe {
			dernier[q] = time.Now()
		}
		mu.Unlock()
		if passe {
			f(q)
		}
	}
}

// ecouter prend le port voulu sur cet ordinateur seulement, ou un autre s'il est occupé.
func ecouter(port int) (net.Listener, int, error) {
	var l net.Listener
	var err error
	for i := 0; i < 5; i++ { // au redémarrage du service, l'ancien peut mettre un instant à rendre le port
		if l, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			return l, port, nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	for p := 47821; p < 47861; p++ {
		if l, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p)); err == nil {
			return l, p, nil
		}
	}
	return nil, 0, err
}
