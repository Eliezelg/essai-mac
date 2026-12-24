//go:build !windows

// Sur un autre système que Windows, le programme sert seulement à mettre au point et à essayer l'interface et le
// relais : aucune protection n'est posée.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"filtreweb/internal/garde"
	"filtreweb/internal/panneau"
)

type faux struct{ v map[string]garde.Valeur }

func (f faux) Lire(c, n string) (garde.Valeur, bool, error) { v, ok := f.v[c+n]; return v, ok, nil }
func (f faux) Ecrire(c, n string, v garde.Valeur) error     { f.v[c+n] = v; return nil }
func (f faux) Supprimer(c, n string) error                  { delete(f.v, c+n); return nil }
func (f faux) SupprimerSiVide(string) error                 { return nil }
func (f faux) Bloquer(string) error                         { return nil }
func (f faux) Debloquer(string) error                       { return nil }
func (f faux) Bloques() (map[string]bool, error) {
	return map[string]bool{`c:\x\chrome.exe`: true, `c:\x\msedge.exe`: true, `c:\x\opera\opera.exe`: true}, nil
}
func (f faux) ToutRetirer() error       { return nil }
func (f faux) Actif() bool              { return true }
func (f faux) Installes() []string      { return nil }
func (f faux) EnCours() []string        { return nil }
func (f faux) Infos(string) garde.Infos { return garde.Infos{} }

func ecrirePort(dossier string, port int, noter func(string, ...any)) {}

func main() {
	dossier := os.Getenv("FILTRE_DOSSIER")
	if dossier == "" {
		fmt.Fprintln(os.Stderr, "FILTRE_DOSSIER=<dossier d'essai> requis (mode de mise au point, sans protection)")
		os.Exit(2)
	}
	_ = os.MkdirAll(dossier, 0o700)
	if j := os.Getenv("FILTRE_JETON"); j != "" {
		_ = os.WriteFile(filepath.Join(dossier, "installation.txt"), []byte(panneau.EmpreinteJeton(j)), 0o600)
	}
	ctx, fin := signal.NotifyContext(context.Background(), os.Interrupt)
	defer fin()
	f := faux{map[string]garde.Valeur{}}
	err := executer(ctx, dossier, systeme{registre: f, parefeu: f, machine: f, programme: func(int) string { return "Chrome" },
		essai: func(int) garde.Point {
			return garde.Point{Nom: "Essai réel du pare-feu", Etat: "ok", Detail: "Essai simulé (mise au point)."}
		},
		desinstaller: func() error { return nil }}, func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) })
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
