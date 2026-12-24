// Package relais est le passage obligé des navigateurs : un proxy HTTP local. Il voit le nom du site demandé, jamais
// le contenu des pages chiffrées (aucun certificat n'est installé, rien n'est déchiffré).
package relais

import (
	"context"
	_ "embed"
	"errors"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"filtreweb/internal/etat"
	"filtreweb/internal/journal"
	"filtreweb/internal/regles"
)

//go:embed bloque.html
var pageBloquee string

var gabarit = template.Must(template.New("bloque").Parse(pageBloquee))

// Relais filtre les demandes des navigateurs.
type Relais struct {
	Moteur  *etat.Moteur
	Journal *journal.Journal
	// Programme donne le nom du navigateur qui a ouvert la connexion venant de ce port local ("" si inconnu).
	Programme func(portLocal int) string
	// AdresseUI rend l'adresse de l'interface, pour le lien de la page de blocage.
	AdresseUI func() string

	une       sync.Once
	transport *http.Transport
	composeur *net.Dialer

	mu      sync.Mutex
	tunnels map[*tunnel]struct{}
	dernier map[string]passage // dernier site ouvert vu, par navigateur
}

type tunnel struct {
	hote   string
	fermer func()
}

type passage struct {
	site string
	a    time.Time
}

func (r *Relais) preparer() {
	r.une.Do(func() {
		r.composeur = &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
		r.transport = &http.Transport{
			Proxy:                 nil,
			DialContext:           r.joindre,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
			DisableCompression:    true,
			ResponseHeaderTimeout: 2 * time.Minute,
		}
		r.tunnels = map[*tunnel]struct{}{}
		r.dernier = map[string]passage{}
	})
}

// composer remplace l'adresse à joindre ; utilisé par les tests seulement.
var composer func(reseau, adresse string) string

func (r *Relais) joindre(ctx context.Context, reseau, adresse string) (net.Conn, error) {
	if composer != nil {
		adresse = composer(reseau, adresse)
	}
	return r.composeur.DialContext(ctx, reseau, adresse)
}

// Serveur rend le serveur HTTP à lancer sur l'adresse locale.
func (r *Relais) Serveur() *http.Server {
	r.preparer()
	return &http.Server{Handler: r, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 256 << 10}
}

func (r *Relais) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	r.preparer()
	var hote string
	switch {
	case q.Method == http.MethodConnect:
		hote = regles.NormaliserHote(q.Host)
	case q.URL.IsAbs() && q.URL.Scheme == "http":
		hote = regles.NormaliserHote(q.URL.Host)
	default:
		http.Error(w, "Ce port sert de relais au filtre web, pas de site.", http.StatusBadRequest)
		return
	}
	if hote == "" {
		http.Error(w, "Adresse illisible.", http.StatusBadRequest)
		return
	}
	nav := ""
	if r.Programme != nil {
		if a, ok := addrPort(q.RemoteAddr); ok {
			nav = r.Programme(a)
		}
	}
	d := r.Moteur.Decider(hote)
	if !d.Ouvert {
		r.Journal.Noter(hote, nav, r.siteRecent(nav))
		r.refuser(w, q, hote)
		return
	}
	switch d.Raison {
	case etat.ParSite:
		if !regles.EstPartage(hote) {
			r.mu.Lock()
			r.dernier[nav] = passage{d.Par, time.Now()}
			r.mu.Unlock()
		}
	case etat.ParApprentissage:
		r.Moteur.Relever(hote)
	}
	if q.Method == http.MethodConnect {
		r.tunnel(w, q, hote)
	} else {
		r.transmettre(w, q)
	}
}

func addrPort(s string) (int, bool) {
	a, err := net.ResolveTCPAddr("tcp", s)
	if err != nil {
		return 0, false
	}
	return a.Port, true
}

func (r *Relais) siteRecent(nav string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.dernier[nav]; ok && time.Since(p.a) < 10*time.Second {
		return p.site
	}
	return ""
}

func (r *Relais) refuser(w http.ResponseWriter, q *http.Request, hote string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Filtre-Web", "bloque")
	if q.Method == http.MethodConnect || !strings.Contains(q.Header.Get("Accept"), "text/html") {
		// Le navigateur n'affiche pas la réponse à une demande https refusée : inutile d'y mettre une page.
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "Adresse fermée par le filtre web.\n")
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(http.StatusForbidden)
	lien := ""
	if r.AdresseUI != nil {
		lien = r.AdresseUI() + "#autoriser/" + url.PathEscape(hote)
	}
	_ = gabarit.Execute(w, map[string]string{"Hote": hote, "Lien": lien})
}

func (r *Relais) tunnel(w http.ResponseWriter, q *http.Request, hote string) {
	cible := q.Host
	if _, _, err := net.SplitHostPort(cible); err != nil {
		cible = net.JoinHostPort(strings.Trim(cible, "[]"), "443")
	}
	ctx, fin := context.WithTimeout(q.Context(), 25*time.Second)
	defer fin()
	amont, err := r.joindre(ctx, "tcp", cible)
	if err != nil {
		http.Error(w, "Le site ne répond pas.", codeErreur(err))
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		amont.Close()
		http.Error(w, "Relais indisponible.", http.StatusInternalServerError)
		return
	}
	client, tampon, err := hj.Hijack()
	if err != nil {
		amont.Close()
		return
	}
	_ = client.SetDeadline(time.Time{})
	t := &tunnel{hote: hote, fermer: func() { client.Close(); amont.Close() }}
	r.mu.Lock()
	r.tunnels[t] = struct{}{}
	r.mu.Unlock()
	defer func() {
		t.fermer()
		r.mu.Lock()
		delete(r.tunnels, t)
		r.mu.Unlock()
	}()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	var g sync.WaitGroup
	g.Add(2)
	go func() {
		defer g.Done()
		var source io.Reader = client
		if n := tampon.Reader.Buffered(); n > 0 {
			source = io.MultiReader(io.LimitReader(tampon.Reader, int64(n)), client)
		}
		_, _ = io.Copy(amont, source)
		finEcriture(amont)
	}()
	go func() {
		defer g.Done()
		_, _ = io.Copy(client, amont)
		finEcriture(client)
	}()
	g.Wait()
}

func finEcriture(c net.Conn) {
	if t, ok := c.(*net.TCPConn); ok {
		_ = t.CloseWrite()
		return
	}
	c.Close()
}

func codeErreur(err error) int {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

var sautParSaut = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func nettoyer(h http.Header) {
	for _, v := range h.Values("Connection") {
		for _, c := range strings.Split(v, ",") {
			h.Del(strings.TrimSpace(c))
		}
	}
	for _, c := range sautParSaut {
		h.Del(c)
	}
}

func (r *Relais) transmettre(w http.ResponseWriter, q *http.Request) {
	s := q.Clone(q.Context())
	s.RequestURI = ""
	s.Host = q.URL.Host // l'en-tête Host ne doit pas désigner un autre site que l'adresse vérifiée
	s.Close = false
	nettoyer(s.Header)
	if q.ContentLength == 0 {
		s.Body = nil
	}
	rep, err := r.transport.RoundTrip(s)
	if err != nil {
		http.Error(w, "Le site ne répond pas.", codeErreur(err))
		return
	}
	defer rep.Body.Close()
	nettoyer(rep.Header)
	for k, v := range rep.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(rep.StatusCode)
	c := http.NewResponseController(w)
	b := make([]byte, 32<<10)
	for {
		n, err := rep.Body.Read(b)
		if n > 0 {
			if _, e := w.Write(b[:n]); e != nil {
				return
			}
			_ = c.Flush()
		}
		if err != nil {
			return
		}
	}
}

// Couper ferme les connexions déjà ouvertes vers des adresses qui ne le sont plus (fin d'une ouverture temporaire,
// site retiré). À appeler régulièrement et après chaque changement.
func (r *Relais) Couper() int {
	r.preparer()
	r.mu.Lock()
	l := make([]*tunnel, 0, len(r.tunnels))
	for t := range r.tunnels {
		l = append(l, t)
	}
	r.mu.Unlock()
	n := 0
	for _, t := range l {
		if !r.Moteur.Decider(t.hote).Ouvert {
			t.fermer()
			n++
		}
	}
	return n
}
