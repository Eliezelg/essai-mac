package regles

// Modele est un site prêt à ouvrir, avec les adresses annexes dont il a besoin.
type Modele struct {
	ID         string   `json:"id"`
	Nom        string   `json:"nom"`
	Aide       string   `json:"aide"`
	Domaines   []string `json:"domaines"`
	Exclusions []string `json:"exclusions,omitempty"`
	Travail    bool     `json:"-"` // proposé seulement dans le profil Travail
}

// Profil est un usage de l'ordinateur. Chacun a sa propre liste de sites ; un seul sert à la fois.
type Profil struct {
	ID      string   `json:"id"`
	Nom     string   `json:"nom"`
	Aide    string   `json:"aide"`
	Modeles []string `json:"modeles"`
}

// ProfilParDefaut est aussi celui des installations d'avant les profils.
const ProfilParDefaut = "limoud"

// Profils : Limoud, et Travail qui y ajoute les outils de travail.
func Profils() []Profil {
	l := Profil{ID: ProfilParDefaut, Nom: "Limoud", Aide: "l'essentiel, sans la recherche Google"}
	t := Profil{ID: "travail", Nom: "Travail", Aide: "les mêmes sites, avec les outils de travail et la recherche Google"}
	for _, m := range Modeles {
		if !m.Travail {
			l.Modeles = append(l.Modeles, m.ID)
		}
		t.Modeles = append(t.Modeles, m.ID)
	}
	return []Profil{l, t}
}

// ProfilParID rend le profil demandé ; un identifiant vide vaut le profil par défaut.
func ProfilParID(id string) (Profil, bool) {
	if id == "" {
		id = ProfilParDefaut
	}
	for _, p := range Profils() {
		if p.ID == id {
			return p, true
		}
	}
	return Profil{}, false
}

// connexionGoogle : la page de connexion. accounts.youtube.com n'y sert qu'à poser la session, aucune vidéo n'y passe.
var connexionGoogle = []string{
	"=accounts.google.com", "=accounts.google.fr",
	"=accounts.youtube.com", "=myaccount.google.com", "=ogs.google.com",
	"=apis.google.com", "gstatic.com", "googleusercontent.com", "=www.googleapis.com", "=fonts.googleapis.com",
}

// Ce que les domaines de Google ci-dessus ouvriraient de trop : stockage public, lecteur YouTube, vignettes de la
// recherche d'images, pages passées par la traduction ou le cache, serveurs loués chez Google Cloud par n'importe qui (bc).
// Le stockage public a aussi des adresses par région (docs.cloud.google.com/storage/docs/locational-endpoints et
// /regional-endpoints), et des outils loués ont la leur (docs.cloud.google.com/vpc/docs/configure-private-google-access).
var exclusionsGoogle = []string{
	"storage.googleapis.com", "commondatastorage.googleapis.com", "firebasestorage.googleapis.com",
	"youtube.googleapis.com", "youtubei.googleapis.com", "customsearch.googleapis.com",
	"=encrypted-tbn0.gstatic.com", "=encrypted-tbn1.gstatic.com", "=encrypted-tbn2.gstatic.com", "=encrypted-tbn3.gstatic.com",
	"translate.googleusercontent.com", "webcache.googleusercontent.com", "bc.googleusercontent.com",
	"*-storage.googleapis.com", "rep.googleapis.com",
	"notebooks.googleusercontent.com", "aiplatform-notebook.googleusercontent.com", "kernels.googleusercontent.com",
	"dataproc.googleusercontent.com", "datafusion.googleusercontent.com", "composer.googleusercontent.com",
	"backupdr.googleusercontent.com",
}

// clientsGoogle : canaux techniques de Gmail et de Drive (liste publiée par Google Workspace).
var clientsGoogle = []string{
	"googleapis.com", "client-channel.google.com", "usercontent.google.com", "=inputtools.google.com",
	"clients0.google.com", "clients1.google.com", "clients2.google.com", "clients3.google.com", "clients4.google.com",
	"clients5.google.com", "clients6.google.com", "clients7.google.com", "clients8.google.com", "clients9.google.com",
	"=lh3.google.com", "=lh4.google.com", "=lh5.google.com", "=lh6.google.com",
}

var partages = func() *Jeu {
	j := NouveauJeu()
	for _, d := range joindre(connexionGoogle, clientsGoogle) {
		j.Ouvrir(d, "Google")
	}
	return j
}()

// EstPartage dit si plusieurs sites, et le navigateur lui-même, utilisent cette adresse : elle ne dit pas lequel est ouvert.
func EstPartage(hote string) bool { _, ok := partages.Chercher(hote); return ok }

func joindre(listes ...[]string) []string {
	var r []string
	vu := map[string]bool{}
	for _, l := range listes {
		for _, d := range l {
			if !vu[d] {
				vu[d] = true
				r = append(r, d)
			}
		}
	}
	return r
}

// Modeles : les sites proposés à l'installation. Un fichier modeles_locaux.go, gardé hors du dépôt, peut en
// ajouter. Aucun n'ouvre www.google.com, sauf la recherche, réservée au profil Travail.
var Modeles = []Modele{
	{
		ID: "claude", Nom: "Claude", Aide: "claude.ai et l'extension Claude pour Chrome",
		Domaines: joindre([]string{
			"claude.ai", "claude.com", "anthropic.com", "claudeusercontent.com", "claudemcpcontent.com",
			// vérification du navigateur à la connexion
			"hcaptcha.com", "=challenges.cloudflare.com",
			// bibliothèques des pages que Claude affiche
			"=cdnjs.cloudflare.com", "=cdn.jsdelivr.net",
		}, connexionGoogle),
		Exclusions: exclusionsGoogle,
	},
	{
		ID: "gmail", Nom: "Gmail", Aide: "sans la recherche Google",
		Domaines:   joindre([]string{"mail.google.com", "=gmail.com", "=www.gmail.com", "=contacts.google.com"}, connexionGoogle, clientsGoogle),
		Exclusions: exclusionsGoogle,
	},
	{
		ID: "drive", Nom: "Google Drive", Aide: "avec Docs, Sheets et Slides",
		Domaines: joindre([]string{
			"drive.google.com", "docs.google.com", "sheets.google.com", "slides.google.com", "=googledrive.com",
		}, connexionGoogle, clientsGoogle),
		Exclusions: exclusionsGoogle,
	},
	{
		// knowledge.workspace.google.com/admin/meet/prepare-your-network-for-meet-meetings-and-live-streams
		// turns.goog : le son et l'image quand l'accès direct (voir le pare-feu) ne passe pas.
		ID: "meet", Nom: "Google Meet", Aide: "les appels vidéo, depuis Gmail ou un lien",
		Domaines:   joindre([]string{"meet.google.com", "=apps.google.com", "=meet.turns.goog", "=workspace.turns.goog"}, connexionGoogle, clientsGoogle),
		Exclusions: exclusionsGoogle,
	},
	{
		// Les vignettes de la recherche d'images, fermées partout ailleurs, s'ouvrent avec elle.
		ID: "recherche", Nom: "Recherche Google", Aide: "les résultats et leurs images ; les sites trouvés restent fermés s'ils ne sont pas dans la liste",
		Domaines: joindre([]string{
			"=www.google.com", "=google.com", "=www.google.fr", "=google.fr", "=www.google.co.il", "=google.co.il", "=consent.google.com",
			"=encrypted-tbn0.gstatic.com", "=encrypted-tbn1.gstatic.com", "=encrypted-tbn2.gstatic.com", "=encrypted-tbn3.gstatic.com",
		}, connexionGoogle),
		Exclusions: exclusionsGoogle, Travail: true,
	},
}

// ModeleParID rend le modèle demandé.
func ModeleParID(id string) (Modele, bool) {
	for _, m := range Modeles {
		if m.ID == id {
			return m, true
		}
	}
	return Modele{}, false
}

// Entretien : ce que les navigateurs vont chercher eux-mêmes (mises à jour, protection contre les sites dangereux,
// mises à jour des extensions). Toujours ouvert, jamais noté dans le journal. Les mises à jour de Windows et des
// autres programmes ne passent pas par le filtre et n'ont pas besoin d'y figurer.
//
// Sources : support.google.com/chrome/a/answer/6334001, learn.microsoft.com/deployedge/microsoft-edge-security-endpoints,
// support.mozilla.org/kb/domains-allow-firefox.
var Entretien = []string{
	// Chrome et navigateurs de la même famille
	"=update.googleapis.com", "=clients2.google.com", "=clients2.googleusercontent.com", "=clientservices.googleapis.com",
	"gvt1.com", "=dl.google.com", "=tools.google.com", "=safebrowsing.googleapis.com", "=safebrowsing.google.com",
	"=sb-ssl.google.com", "=safebrowsingohttpgateway.googleapis.com", "=optimizationguide-pa.googleapis.com",
	"=mtalk.google.com", "=android.clients.google.com",
	// Edge
	"=msedge.api.cdp.microsoft.com", "dl.delivery.mp.microsoft.com", "do.dsp.mp.microsoft.com", "=config.edge.skype.com",
	"=edge.microsoft.com", "smartscreen.microsoft.com", "smartscreen-prod.microsoft.com", "urs.microsoft.com",
	// Firefox
	"=aus5.mozilla.org", "=firefox.settings.services.mozilla.com", "=firefox-settings-attachments.cdn.mozilla.net",
	"=content-signature-2.cdn.mozilla.net", "=download.mozilla.org", "=download.cdn.mozilla.net", "=archive.mozilla.org",
	"=ftp.mozilla.org", "=detectportal.firefox.com", "=firefox-portal-detection.com", "=tracking-protection.cdn.mozilla.net",
	"=versioncheck.addons.mozilla.org", "=services.addons.mozilla.org", "=addons.mozilla.org", "=ciscobinary.openh264.org",
	// Brave
	"=go-updates.brave.com", "=componentupdater.brave.com", "=redirector.brave.com", "=crxdownload.brave.com",
	"=safebrowsing.brave.com", "=updates.bravesoftware.com", "=brave-core-ext.s3.brave.com",
}

// mesure : domaines de mesure d'audience et de publicité. Ils sont bloqués comme le reste ; le journal les range à part
// parce qu'ils ne manquent presque jamais à une page.
var mesure = map[string]bool{
	"google-analytics.com": true, "googletagmanager.com": true, "doubleclick.net": true, "googlesyndication.com": true,
	"googleadservices.com": true, "googletagservices.com": true, "adservice.google.com": true, "analytics.google.com": true,
	"connect.facebook.net": true, "hotjar.com": true, "hotjar.io": true, "clarity.ms": true, "bat.bing.com": true,
	"segment.io": true, "segment.com": true, "sentry.io": true, "datadoghq.com": true, "browser-intake-datadoghq.com": true,
	"browser-intake-us5-datadoghq.com": true, "browser-intake-us3-datadoghq.com": true, "datadoghq.eu": true,
	"nr-data.net": true, "newrelic.com": true, "mixpanel.com": true, "amplitude.com": true, "intercom.io": true,
	"criteo.com": true, "criteo.net": true, "taboola.com": true, "outbrain.com": true, "adnxs.com": true,
	"scorecardresearch.com": true, "quantserve.com": true, "matomo.cloud": true, "posthog.com": true,
	"events.data.microsoft.com": true, "events.data.msn.com": true, "incoming.telemetry.mozilla.org": true,
	"statsig.com": true, "statsigapi.net": true, "vercel-insights.com": true, "vercel-scripts.com": true,
	"cloudflareinsights.com": true, "adform.net": true, "rubiconproject.com": true, "pubmatic.com": true,
}

// EstMesure dit si l'hôte appartient à un service de mesure ou de publicité connu.
func EstMesure(h string) bool {
	for {
		if mesure[h] {
			return true
		}
		i := indexPoint(h)
		if i < 0 {
			return false
		}
		h = h[i+1:]
	}
}

func indexPoint(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}
