package distance

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

// Action faite par internet, gardée sur ce PC seulement.
type Action struct {
	Quand    time.Time `json:"quand"`
	Appareil string    `json:"appareil"`
	Quoi     string    `json:"quoi"`
	Refus    bool      `json:"refus,omitempty"`
}

// Service garde le contact avec le serveur et répond aux demandes.
type Service struct {
	Lire    func() *Lien
	Garder  func(*Lien) error
	Porte   *Porte
	Fichier string // liste des dernières actions
	Noter   func(string, ...any)

	mu      sync.Mutex
	contact time.Time
	panne   string
	reveil  chan struct{}
	arret   context.CancelFunc
	fichier sync.Mutex
}

// Etat pour l'interface.
type Etat struct {
	Contact time.Time
	Panne   string
}

func (s *Service) Etat() Etat {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Etat{s.contact, s.panne}
}

func (s *Service) noterContact(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.contact, s.panne = time.Now(), ""
		return
	}
	if s.panne == "" && s.Noter != nil {
		s.Noter("accès par internet : %v", err)
	}
	s.panne = err.Error()
}

// Activer relie ce PC au serveur, avec une clé neuve. Un ancien lien cesse aussitôt de marcher.
func (s *Service) Activer(ctx context.Context, serveur, cle string) error {
	l, err := Inscrire(ctx, serveur, cle)
	if err != nil {
		return err
	}
	ancien := s.Lire()
	if err := s.Garder(&l); err != nil {
		return err
	}
	s.Porte.Oublier()
	s.changer()
	s.noterContact(nil)
	if ancien != nil {
		_ = Retirer(ctx, *ancien)
	}
	return nil
}

// Couper ferme l'accès. Il est coupé ici même si le serveur ne répond pas.
func (s *Service) Couper(ctx context.Context) error {
	ancien := s.Lire()
	if err := s.Garder(nil); err != nil {
		return err
	}
	s.Porte.Oublier()
	s.changer()
	if ancien != nil {
		_ = Retirer(ctx, *ancien)
	}
	return nil
}

func (s *Service) canal() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reveil == nil {
		s.reveil = make(chan struct{}, 1)
	}
	return s.reveil
}

// changer interrompt l'attente en cours : le lien n'est plus le même.
func (s *Service) changer() {
	c := s.canal()
	s.mu.Lock()
	if s.arret != nil {
		s.arret()
	}
	s.contact, s.panne = time.Time{}, ""
	s.mu.Unlock()
	select {
	case c <- struct{}{}:
	default:
	}
}

type demande struct {
	RID   string `json:"rid"`
	Boite string `json:"boite"`
}

// Demarrer attend les demandes jusqu'à la fin de ctx. Rien d'autre dans le filtre n'en dépend : si le serveur tombe, le
// filtre continue avec ses réglages.
func (s *Service) Demarrer(ctx context.Context) {
	c := s.canal()
	pause := time.Second
	places := make(chan struct{}, 4)
	for ctx.Err() == nil {
		l := s.Lire()
		if l == nil {
			select {
			case <-ctx.Done():
				return
			case <-c:
			case <-time.After(time.Minute):
			}
			continue
		}
		tour, fin := context.WithCancel(ctx)
		s.mu.Lock()
		s.arret = fin
		s.mu.Unlock()
		var r struct{ Demandes []demande }
		err := appeler(tour, l.Serveur, "attendre", map[string]string{"id": l.ID, "jeton": l.Jeton}, &r)
		interrompu := tour.Err() != nil
		fin()
		if interrompu {
			continue
		}
		s.noterContact(err)
		if err != nil {
			client.CloseIdleConnections() // après une veille ou un changement de réseau, l'ancienne connexion est morte
			if errors.Is(err, errInconnu) {
				pause = 5 * time.Minute
			}
			select {
			case <-ctx.Done():
				return
			case <-c:
			case <-time.After(pause):
			}
			if !errors.Is(err, errInconnu) {
				pause = min(pause*2, time.Minute)
			}
			continue
		}
		pause = time.Second
		for _, d := range r.Demandes {
			places <- struct{}{}
			go func() {
				defer func() { <-places }()
				clair, err := ouvrir(*l, "demande", d.RID, d.Boite)
				if err != nil {
					return // pas de l'administrateur : pas de réponse
				}
				b := fermer(*l, "reponse", d.RID, s.Porte.Traiter(clair))
				x, fin := context.WithTimeout(ctx, 20*time.Second)
				defer fin()
				_ = appeler(x, l.Serveur, "repondre", map[string]string{"id": l.ID, "jeton": l.Jeton, "rid": d.RID, "boite": b}, nil)
			}()
		}
	}
}

const maxActions = 200

// Consigner garde une action faite par internet.
func (s *Service) Consigner(a Action) {
	s.fichier.Lock()
	defer s.fichier.Unlock()
	l := append([]Action{a}, s.lireActions()...)
	b, _ := json.Marshal(l[:min(len(l), maxActions)])
	if os.WriteFile(s.Fichier+".tmp", b, 0o600) == nil {
		_ = os.Rename(s.Fichier+".tmp", s.Fichier)
	}
}

func (s *Service) lireActions() []Action {
	l := []Action{}
	if b, err := os.ReadFile(s.Fichier); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

// Actions rend les dernières actions, la plus récente d'abord.
func (s *Service) Actions() []Action {
	s.fichier.Lock()
	defer s.fichier.Unlock()
	return s.lireActions()
}
