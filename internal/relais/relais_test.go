package relais

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"filtreweb/internal/coffre"
	"filtreweb/internal/etat"
	"filtreweb/internal/journal"
)

type banc struct {
	*Relais
	proxy  *httptest.Server
	client *http.Client
	tls    *httptest.Server
	clair  *httptest.Server
	vus    atomic.Int64
	hote   atomic.Value
}

func nouveau(t *testing.T) *banc {
	t.Helper()
	m, err := etat.Ouvrir("")
	if err != nil {
		t.Fatal(err)
	}
	_ = m.Changer(func(c *etat.Config) error { c.Actif, c.Code = true, coffre.Empreinte{Cle: []byte("x")}; return nil })
	b := &banc{Relais: &Relais{Moteur: m, Journal: journal.Ouvrir(""), Programme: func(int) string { return "Chrome" }, AdresseUI: func() string { return "http://127.0.0.1:47811/" }}}
	h := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b.vus.Add(1)
		b.hote.Store(q.Host)
		if q.Header.Get("Proxy-Connection") != "" {
			t.Error("en-tête de proxy transmis")
		}
		x, _ := io.ReadAll(q.Body)
		fmt.Fprintf(w, "bonjour %s %s", q.URL.Path, x)
	})
	b.tls = httptest.NewTLSServer(h)
	b.clair = httptest.NewServer(h)
	b.proxy = httptest.NewServer(b.Relais)
	// Tous les noms mènent aux serveurs de test : c'est la décision qu'on vérifie, pas le DNS.
	b.preparer()
	res := func(network, addr string) string {
		_, port, _ := net.SplitHostPort(addr)
		if port == "80" {
			return b.clair.Listener.Addr().String()
		}
		return b.tls.Listener.Addr().String()
	}
	composer = res
	pu, _ := url.Parse(b.proxy.URL)
	pool := x509.NewCertPool()
	pool.AddCert(b.tls.Certificate())
	b.client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu), TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"}}}
	t.Cleanup(func() {
		b.client.CloseIdleConnections()
		b.proxy.CloseClientConnections()
		b.proxy.Close()
		b.tls.Close()
		b.clair.Close()
		composer = nil
	})
	return b
}

func corps(t *testing.T, r *http.Response) string {
	t.Helper()
	defer r.Body.Close()
	x, _ := io.ReadAll(r.Body)
	return string(x)
}

func TestHTTPS(t *testing.T) {
	b := nouveau(t)
	if _, err := b.client.Get("https://exemple.com/a"); err == nil || !strings.Contains(err.Error(), "Forbidden") {
		t.Fatalf("devait être fermé : %v", err)
	}
	if b.vus.Load() != 0 {
		t.Fatal("le site fermé a reçu une demande")
	}
	l := b.Journal.Lignes()
	if len(l) != 1 || l[0].Hote != "exemple.com" || l[0].Genre != journal.Site || l[0].Navigateurs[0] != "Chrome" {
		t.Fatalf("journal : %+v", l)
	}
	if _, err := b.Moteur.Autoriser("", []string{"exemple.com"}, nil, "", nil); err != nil {
		t.Fatal(err)
	}
	r, err := b.client.Post("https://www.exemple.com/b", "text/plain", strings.NewReader("xyz"))
	if err != nil || corps(t, r) != "bonjour /b xyz" {
		t.Fatal(err)
	}
	// blocage pendant une visite : le site ouvert est noté comme contexte
	_, _ = b.client.Get("https://cdn.autre.net/x.js")
	if l := b.Journal.Lignes(); l[0].Hote != "cdn.autre.net" || l[0].Pendant != "exemple.com" || l[0].Genre != journal.Element {
		t.Fatalf("contexte : %+v", l[0])
	}
}

func TestHTTPClair(t *testing.T) {
	b := nouveau(t)
	q, _ := http.NewRequest("GET", "http://exemple.com/", nil)
	q.Header.Set("Accept", "text/html")
	r, err := b.client.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	p := corps(t, r)
	if r.StatusCode != 403 || !strings.Contains(p, "exemple.com est fermé") || !strings.Contains(p, "http://127.0.0.1:47811/#autoriser/exemple.com") {
		t.Fatal(r.StatusCode, p)
	}
	_, _ = b.Moteur.Autoriser("", []string{"exemple.com"}, nil, "", nil)
	r, err = b.client.Do(q)
	if err != nil || r.StatusCode != 200 || corps(t, r) != "bonjour / " {
		t.Fatal(err, r)
	}
}

// Un en-tête Host différent de l'adresse ne doit pas mener à un site fermé.
func TestHostFalsifie(t *testing.T) {
	b := nouveau(t)
	_, _ = b.Moteur.Autoriser("", []string{"exemple.com"}, nil, "", nil)
	c, _ := net.Dial("tcp", b.proxy.Listener.Addr().String())
	defer c.Close()
	fmt.Fprintf(c, "GET http://exemple.com/ HTTP/1.1\r\nHost: ferme.net\r\nProxy-Connection: keep-alive\r\n\r\n")
	r, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil || r.StatusCode != 200 || b.hote.Load() != "exemple.com" {
		t.Fatal(err, r, b.hote.Load())
	}
}

func TestDemandesInvalides(t *testing.T) {
	b := nouveau(t)
	for _, l := range []string{"GET / HTTP/1.1\r\nHost: x\r\n\r\n", "GET ftp://exemple.com/ HTTP/1.1\r\nHost: x\r\n\r\n", "CONNECT :443 HTTP/1.1\r\nHost: x\r\n\r\n"} {
		c, _ := net.Dial("tcp", b.proxy.Listener.Addr().String())
		io.WriteString(c, l)
		r, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil || r.StatusCode != 400 {
			t.Errorf("%q : %v %v", l, r, err)
		}
		c.Close()
	}
	// une adresse IP n'ouvre pas un site fermé
	if _, err := b.client.Get("https://1.2.3.4/"); err == nil {
		t.Error("adresse IP ouverte")
	}
}

func TestFinDOuvertureCoupeLaConnexion(t *testing.T) {
	b := nouveau(t)
	n := time.Now()
	b.Moteur.Maintenant = func() time.Time { return n }
	fin := n.Add(15 * time.Minute)
	a, _ := b.Moteur.Autoriser("", []string{"exemple.com"}, nil, "", &fin)
	c, _ := net.Dial("tcp", b.proxy.Listener.Addr().String())
	defer c.Close()
	fmt.Fprintf(c, "CONNECT exemple.com:443 HTTP/1.1\r\nHost: exemple.com:443\r\n\r\n")
	l := bufio.NewReader(c)
	if s, _ := l.ReadString('\n'); !strings.Contains(s, "200") {
		t.Fatal(s)
	}
	l.ReadString('\n')
	if b.Couper() != 0 {
		t.Fatal("coupé trop tôt")
	}
	n = n.Add(16 * time.Minute)
	if b.Couper() != 1 {
		t.Fatal("connexion restée ouverte après l'échéance")
	}
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := l.ReadByte(); err == nil {
		t.Fatal("octet reçu")
	}
	b.Moteur.Menage()
	if len(b.Moteur.Lire().Sites) != 0 {
		t.Fatal(a, "encore dans la liste")
	}
}

func TestPauseEtApprentissage(t *testing.T) {
	b := nouveau(t)
	n := time.Now()
	b.Moteur.Maintenant = func() time.Time { return n }
	b.Moteur.CommencerApprentissage("Banque", 5*time.Minute)
	r, err := b.client.Get("https://www.banque.test/")
	if err != nil {
		t.Fatal(err)
	}
	corps(t, r)
	_, _, rel, _ := b.Moteur.Apprentissage()
	if len(rel) != 1 || rel[0].Hote != "www.banque.test" {
		t.Fatal(rel)
	}
	b.client.CloseIdleConnections()
	n = n.Add(6 * time.Minute)
	if _, err := b.client.Get("https://www.banque.test/"); err == nil {
		t.Fatal("ouvert après l'apprentissage")
	}
	f := n.Add(time.Hour)
	_ = b.Moteur.Changer(func(c *etat.Config) error { c.PauseFin = &f; return nil })
	r, err = b.client.Get("https://libre.test/")
	if err != nil {
		t.Fatal(err)
	}
	corps(t, r)
	b.client.CloseIdleConnections()
	n = n.Add(61 * time.Minute)
	if _, err := b.client.Get("https://libre.test/"); err == nil {
		t.Fatal("ouvert après la pause")
	}
}
