// Package distance permet à l'administrateur d'ouvrir et de fermer des sites par internet.
//
// Aucun port n'est ouvert sur ce PC : c'est lui qui appelle un petit serveur (dossier acces/) et attend les demandes.
// Le serveur ne fait que passer des boîtes chiffrées. La clé est tirée ici, elle est dans le lien montré à
// l'administrateur, après le signe # : un navigateur ne l'envoie jamais au serveur. Le code administrateur voyage dans
// une boîte chiffrée et n'est vérifié que par ce PC, avec les mêmes limites d'essais que sur place.
package distance

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Serveur et inscription proposés d'office. Vides dans le dépôt public ; un fichier local.go, gardé hors du dépôt, les donne.
var ServeurParDefaut, CleParDefaut string

// Lien entre ce PC et le serveur, enregistré avec les réglages.
type Lien struct {
	Serveur string    `json:"serveur"`
	ID      string    `json:"id"`
	Jeton   string    `json:"jeton"` // ce PC, auprès du serveur
	Cle     []byte    `json:"cle"`   // partagée avec l'administrateur seulement
	Depuis  time.Time `json:"depuis"`
}

// Adresse est le lien à ouvrir sur le téléphone. Il contient la clé.
func (l Lien) Adresse() string {
	return l.Serveur + "/#" + l.ID + "." + base64.RawURLEncoding.EncodeToString(l.Cle)
}

func deriver(cle []byte, usage string, n int) []byte {
	b, err := hkdf.Key(sha256.New, cle, nil, "filtre-web 1 "+usage, n)
	if err != nil {
		panic(err)
	}
	return b
}

func empreinte(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// JetonTelephone ouvre au téléphone l'accès au serveur, pour ce PC. Il vient de la clé sans la révéler.
func (l Lien) JetonTelephone() string { return hex.EncodeToString(deriver(l.Cle, "telephone", 32)) }

var errBoite = errors.New("boîte illisible")

func sceau(l Lien, sens string) cipher.AEAD {
	b, _ := aes.NewCipher(deriver(l.Cle, sens, 32))
	g, _ := cipher.NewGCM(b)
	return g
}

// fermer chiffre un message. Le sens et le numéro de la demande sont liés au contenu : le serveur ne peut ni échanger deux
// réponses, ni renvoyer une demande comme une réponse.
func fermer(l Lien, sens, rid string, clair []byte) string {
	n := make([]byte, 12)
	_, _ = rand.Read(n)
	return base64.StdEncoding.EncodeToString(sceau(l, sens).Seal(n, n, clair, []byte(sens+"|"+l.ID+"|"+rid)))
}

func ouvrir(l Lien, sens, rid, boite string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(boite)
	if err != nil || len(b) < 12 {
		return nil, errBoite
	}
	c, err := sceau(l, sens).Open(nil, b[:12], b[12:], []byte(sens+"|"+l.ID+"|"+rid))
	if err != nil {
		return nil, errBoite
	}
	return c, nil
}

// LireServeur comprend l'adresse du serveur telle qu'on la colle : https://exemple.com/#cle-d-inscription
func LireServeur(s string) (serveur, cle string, err error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" || u.Fragment == "" || u.User != nil {
		return "", "", errors.New("Colle l'adresse complète du serveur, avec ce qui suit le signe #.")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "127.0.0.1") {
		return "", "", errors.New("L'adresse du serveur doit commencer par https://")
	}
	return u.Scheme + "://" + u.Host, u.Fragment, nil
}

var errInconnu = errors.New("Le serveur ne connaît plus cet ordinateur.")

var client = &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{Proxy: nil, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 60 * time.Second, ForceAttemptHTTP2: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func appeler(ctx context.Context, serveur, action string, corps, reponse any) error {
	b, err := json.Marshal(corps)
	if err != nil {
		return err
	}
	q, err := http.NewRequestWithContext(ctx, "POST", serveur+"/v1/pc/"+action, bytes.NewReader(b))
	if err != nil {
		return err
	}
	q.Header.Set("Content-Type", "application/json")
	r, err := client.Do(q)
	if err != nil {
		return errors.New("Le serveur ne répond pas. Vérifie la connexion à internet, puis réessaie.")
	}
	defer r.Body.Close()
	t, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if r.StatusCode == http.StatusGone {
		return errInconnu
	}
	if r.StatusCode != 200 {
		var e struct{ Erreur string }
		if json.Unmarshal(t, &e) == nil && e.Erreur != "" {
			return errors.New(e.Erreur)
		}
		return fmt.Errorf("Le serveur a répondu %d.", r.StatusCode)
	}
	if reponse != nil {
		return json.Unmarshal(t, reponse)
	}
	return nil
}

func tirer(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Inscrire crée un lien neuf. Le serveur ne reçoit que des empreintes.
func Inscrire(ctx context.Context, serveur, cle string) (Lien, error) {
	l := Lien{Serveur: serveur, Jeton: tirer(32), Cle: make([]byte, 32), Depuis: time.Now()}
	_, _ = rand.Read(l.Cle)
	var r struct{ ID string }
	err := appeler(ctx, serveur, "inscrire", map[string]string{"cle": cle, "jeton": empreinte(l.Jeton), "telephone": empreinte(l.JetonTelephone())}, &r)
	if err == nil && len(r.ID) != 32 {
		err = errors.New("Réponse inattendue du serveur.")
	}
	l.ID = r.ID
	return l, err
}

// Retirer efface ce PC du serveur.
func Retirer(ctx context.Context, l Lien) error {
	err := appeler(ctx, l.Serveur, "retirer", map[string]string{"id": l.ID, "jeton": l.Jeton}, nil)
	if errors.Is(err, errInconnu) {
		return nil
	}
	return err
}
