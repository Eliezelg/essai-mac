package garde

import "strings"

// Infos sont les renseignements inscrits dans un programme Windows par son éditeur.
type Infos struct {
	Description string // FileDescription
	Origine     string // OriginalFilename
}

// Navigateurs pris en charge : ils passent par le relais. Tous les autres sont simplement privés d'accès direct.
var nomsPrisEnCharge = map[string]string{
	"chrome.exe": "Chrome", "msedge.exe": "Edge", "brave.exe": "Brave", "firefox.exe": "Firefox",
}

// Noms de programme qui désignent un navigateur sans ambiguïté.
var nomsSurs = map[string]bool{
	"chrome.exe": true, "msedge.exe": true, "brave.exe": true, "firefox.exe": true, "opera.exe": true, "vivaldi.exe": true,
	"chromium.exe": true, "iexplore.exe": true, "librewolf.exe": true, "waterfox.exe": true, "palemoon.exe": true,
	"seamonkey.exe": true, "basilisk.exe": true, "floorp.exe": true, "mullvadbrowser.exe": true, "thorium.exe": true,
	"maxthon.exe": true, "ucbrowser.exe": true, "slimjet.exe": true, "duckduckgo.exe": true, "360chrome.exe": true,
	"360se.exe": true, "avastbrowser.exe": true, "avgbrowser.exe": true, "ccleanerbrowser.exe": true, "qqbrowser.exe": true,
	"sogouexplorer.exe": true, "k-meleon.exe": true, "falkon.exe": true, "midori.exe": true, "ungoogled-chromium.exe": true,
	"tor.exe": true, "whale.exe": true, "sidekick.exe": true, "comet.exe": true, "cromite.exe": true, "supermium.exe": true,
}

// Descriptions exactes : reconnaissent un navigateur renommé ou copié sur une clé USB. Les outils de mise à jour
// (« Microsoft Edge Update », « Firefox Software Updater »…) ont d'autres descriptions et ne sont pas concernés.
var descriptions = map[string]bool{
	"google chrome": true, "google chrome for testing": true, "microsoft edge": true, "firefox": true, "firefox developer edition": true,
	"firefox nightly": true, "nightly": true, "tor browser": true, "brave browser": true, "brave": true, "opera internet browser": true,
	"opera gx internet browser": true, "opera": true, "opera gx": true, "vivaldi": true, "chromium": true, "yandex": true,
	"yandex browser": true, "yandex with voice assistant alice": true, "internet explorer": true, "librewolf": true,
	"waterfox": true, "pale moon": true, "seamonkey": true, "floorp": true, "mullvad browser": true, "arc": true, "zen": true,
	"zen browser": true, "dia": true, "avast secure browser": true, "avg secure browser": true, "ccleaner browser": true,
	"epic privacy browser": true, "srware iron": true, "iron": true, "thorium": true, "naver whale": true, "maxthon": true,
	"comet": true, "ungoogled chromium": true, "cent browser": true, "coc coc": true, "browser": true, "duckduckgo": true,
	"chatgpt atlas": true,
}

var origines = map[string]bool{
	"chrome.exe": true, "msedge.exe": true, "firefox.exe": true, "brave.exe": true, "opera.exe": true, "vivaldi.exe": true,
	"chromium.exe": true, "iexplore.exe": true, "librewolf.exe": true, "waterfox.exe": true, "browser.exe": true,
}

// NomFichier rend le nom du programme en minuscules, sans son dossier.
func NomFichier(chemin string) string {
	if i := strings.LastIndexAny(chemin, `\/`); i >= 0 {
		chemin = chemin[i+1:]
	}
	return strings.ToLower(chemin)
}

// EstNavigateur dit si le programme sert à naviguer. infos n'est lue que si le nom ne suffit pas.
func EstNavigateur(chemin string, infos func() Infos) bool {
	n := NomFichier(chemin)
	if nomsSurs[n] {
		return true
	}
	if infos == nil {
		return false
	}
	i := infos()
	return descriptions[strings.ToLower(strings.TrimSpace(i.Description))] || origines[strings.ToLower(strings.TrimSpace(i.Origine))]
}

// PrisEnCharge dit si ce navigateur passe par le relais.
func PrisEnCharge(chemin string) bool { return nomsPrisEnCharge[NomFichier(chemin)] != "" }

// NomAffiche rend le nom du navigateur pour le journal.
func NomAffiche(chemin string) string {
	n := NomFichier(chemin)
	if s, ok := nomsPrisEnCharge[n]; ok {
		return s
	}
	return strings.TrimSuffix(n, ".exe")
}
