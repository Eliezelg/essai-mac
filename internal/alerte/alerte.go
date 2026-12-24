// Package alerte note ce qui arrive au filtre et prévient par mail la personne choisie, en passant par l'avertisseur
// (dossier avertisseur/). Le PC ne détient aucun mot de passe de messagerie : seulement un jeton qui permet d'envoyer
// des signaux prévus d'avance à cette seule personne, après son accord. Aucun site n'est jamais envoyé.
package alerte

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Genre de signal. Les textes envoyés sont écrits par l'avertisseur.
type Genre string

const (
	Arret       Genre = "arret"
	Coupure     Genre = "coupure"
	Service     Genre = "service"
	Veille      Genre = "veille"
	Navigateurs Genre = "navigateurs"
	Parefeu     Genre = "parefeu"
	Reglages    Genre = "reglages"
	Secours     Genre = "secours"
	Desinstalle Genre = "desinstalle"
	MiseAJour   Genre = "miseajour"
	CodeChange  Genre = "codechange"
	CodeOublie  Genre = "codeoublie"
	Essai       Genre = "essai"
	Presence    Genre = "presence"
	Extinction  Genre = "extinction"
)

// Lien vers la personne prévenue, enregistré avec les réglages.
type Lien struct {
	Relais       string    `json:"relais"`
	Cle          string    `json:"cle,omitempty"` // clé d'inscription, gardée le temps de la demande
	Destinataire string    `json:"destinataire"`
	PC           string    `json:"pc"`
	Jeton        string    `json:"jeton,omitempty"` // vide tant que la personne n'a pas donné son code
	Depuis       time.Time `json:"depuis"`
	Perdu        bool      `json:"perdu,omitempty"` // la personne s'est retirée
}

// Signal en attente ou dans l'historique.
type Signal struct {
	ID    string    `json:"id"`
	Genre Genre     `json:"genre"`
	Quand time.Time `json:"quand"`
}

var ErrPlusInscrit = errors.New("La personne prévenue s'est retirée.")

// LireRelais comprend l'adresse de l'avertisseur telle qu'on la colle : https://exemple.com/#cle
func LireRelais(s string) (relais, cle string, err error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" || u.Fragment == "" || u.User != nil {
		return "", "", errors.New("Colle l'adresse complète de l'avertisseur, avec ce qui suit le signe #.")
	}
	local := u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return "", "", errors.New("L'adresse de l'avertisseur doit commencer par https://")
	}
	return u.Scheme + "://" + u.Host, u.Fragment, nil
}

var client = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func appeler(ctx context.Context, relais, action string, corps, reponse any) error {
	b, err := json.Marshal(corps)
	if err != nil {
		return err
	}
	q, err := http.NewRequestWithContext(ctx, "POST", relais+"/v1/"+action, bytes.NewReader(b))
	if err != nil {
		return err
	}
	q.Header.Set("Content-Type", "application/json")
	r, err := client.Do(q)
	if err != nil {
		return errors.New("L'avertisseur ne répond pas. Vérifie son adresse et la connexion à internet.")
	}
	defer r.Body.Close()
	t, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
	if r.StatusCode == http.StatusGone {
		return ErrPlusInscrit
	}
	if r.StatusCode != 200 {
		var e struct{ Erreur string }
		if json.Unmarshal(t, &e) == nil && e.Erreur != "" {
			return errors.New(e.Erreur)
		}
		return fmt.Errorf("L'avertisseur a répondu %d.", r.StatusCode)
	}
	if reponse != nil {
		return json.Unmarshal(t, reponse)
	}
	return nil
}

// Demander fait envoyer à la personne le mail qui lui demande son accord.
func Demander(ctx context.Context, l Lien) error {
	return appeler(ctx, l.Relais, "demande", map[string]string{"cle": l.Cle, "destinataire": l.Destinataire, "pc": l.PC}, nil)
}

// Confirmer échange le code reçu par la personne contre le jeton de ce PC.
func Confirmer(ctx context.Context, l Lien, code string) (jeton string, err error) {
	var r struct{ Jeton string }
	err = appeler(ctx, l.Relais, "confirmer", map[string]string{"destinataire": l.Destinataire, "pc": l.PC, "code": code}, &r)
	if err == nil && r.Jeton == "" {
		err = errors.New("Réponse inattendue de l'avertisseur.")
	}
	return r.Jeton, err
}

// Arreter dit à la personne qu'elle ne sera plus prévenue, puis efface l'inscription.
func Arreter(ctx context.Context, l Lien) error {
	return appeler(ctx, l.Relais, "arreter", map[string]string{"jeton": l.Jeton}, nil)
}

func envoyer(ctx context.Context, l Lien, s Signal) error {
	return appeler(ctx, l.Relais, "signal", map[string]any{"jeton": l.Jeton, "genre": s.Genre, "id": s.ID, "quand": s.Quand.UnixMilli()}, nil)
}

// Boite est le dossier où les signaux attendent. Plusieurs programmes du filtre peuvent y déposer en même temps : un
// fichier par signal.
type Boite struct {
	Dossier string
	mu      sync.Mutex
}

// Deposer note un signal, à envoyer dès que possible.
func (b *Boite) Deposer(g Genre) (Signal, error) {
	x := make([]byte, 8)
	_, _ = rand.Read(x)
	s := Signal{ID: hex.EncodeToString(x), Genre: g, Quand: time.Now()}
	j, _ := json.Marshal(s)
	if err := os.MkdirAll(b.Dossier, 0o700); err != nil {
		return s, err
	}
	n := filepath.Join(b.Dossier, fmt.Sprintf("%020d-%s", s.Quand.UnixNano(), s.ID))
	if err := os.WriteFile(n+".tmp", j, 0o600); err != nil {
		return s, err
	}
	return s, os.Rename(n+".tmp", n+".json")
}

type depot struct {
	fichier string
	Signal
}

func (b *Boite) attente() []depot {
	f, _ := filepath.Glob(filepath.Join(b.Dossier, "*.json"))
	slices.Sort(f)
	var r []depot
	for _, n := range f {
		if filepath.Base(n) == "historique.json" {
			continue
		}
		t, err := os.ReadFile(n)
		if err != nil {
			continue
		}
		var s Signal
		if json.Unmarshal(t, &s) != nil || s.ID == "" {
			_ = os.Remove(n)
			continue
		}
		r = append(r, depot{n, s})
	}
	return r
}

// EnAttente rend le nombre de signaux pas encore envoyés.
func (b *Boite) EnAttente() int { return len(b.attente()) }

// Historique rend les derniers signaux, le plus récent d'abord.
func (b *Boite) Historique() []Signal {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lireHistorique()
}

func (b *Boite) lireHistorique() []Signal {
	h := []Signal{}
	if t, err := os.ReadFile(filepath.Join(b.Dossier, "historique.json")); err == nil {
		_ = json.Unmarshal(t, &h)
	}
	return h
}

func (b *Boite) ranger(d depot) {
	h := b.lireHistorique()
	if !slices.ContainsFunc(h, func(s Signal) bool { return s.ID == d.ID }) {
		h = append([]Signal{d.Signal}, h...)
		slices.SortStableFunc(h, func(x, y Signal) int { return y.Quand.Compare(x.Quand) })
		if len(h) > 50 {
			h = h[:50]
		}
		t, _ := json.Marshal(h)
		n := filepath.Join(b.Dossier, "historique.json")
		if os.WriteFile(n+".tmp", t, 0o600) != nil || os.Rename(n+".tmp", n) != nil {
			return
		}
	}
	_ = os.Remove(d.fichier)
}

// Vider envoie ce qui attend, dans l'ordre. Sans personne à prévenir, les signaux vont seulement dans l'historique.
// Rend ErrPlusInscrit si la personne s'est retirée.
func (b *Boite) Vider(ctx context.Context, l *Lien) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, d := range b.attente() {
		if l != nil && l.Jeton != "" && !l.Perdu {
			if err := envoyer(ctx, *l, d.Signal); err != nil {
				return err
			}
		}
		b.ranger(d)
	}
	return nil
}

// Signe donne un simple signe de vie (Presence ou Extinction).
func Signe(ctx context.Context, l Lien, g Genre) error {
	return envoyer(ctx, l, Signal{Genre: g, Quand: time.Now()})
}
