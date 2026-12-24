package regles

// Domaines si vastes que les ouvrir en entier ouvrirait bien plus que la page voulue.
var larges = map[string]bool{
	"google.com": true, "google.co.il": true, "google.fr": true, "googleapis.com": true, "gstatic.com": true, "googleusercontent.com": true,
	"microsoft.com": true, "live.com": true, "bing.com": true, "yahoo.com": true, "amazon.com": true, "amazonaws.com": true, "apple.com": true,
	"cloudflare.com": true, "github.com": true, "akamaihd.net": true, "azureedge.net": true, "windows.net": true, "cloudfront.net": true,
	"fastly.net": true, "jsdelivr.net": true, "blogspot.com": true, "wordpress.com": true,
}

// EstLarge dit si le domaine est trop vaste pour être ouvert d'un seul geste.
func EstLarge(domaine string) bool { return larges[domaine] }

// Portee rend la règle à poser quand on ouvre un hôte d'un seul geste : son domaine entier, dont un site a presque
// toujours besoin, ou l'adresse exacte si ce domaine est très vaste.
func Portee(hote string) (nom, regle string) {
	d := DomaineEntier(hote)
	if larges[d] || d == hote && !contientPoint(hote) {
		return hote, "=" + hote
	}
	return d, d
}

func contientPoint(s string) bool { return indexPoint(s) >= 0 }
