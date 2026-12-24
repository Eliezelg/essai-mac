#!/bin/sh
# Construit le programme et son paquet d'installation. Demande Go, x86_64-w64-mingw32-windres (icône) et wixl (msitools).
set -e
cd "$(dirname "$0")"
version=$(sed -n 's/^const version = "\(.*\)"$/\1/p' coeur.go)
(cd ressources && x86_64-w64-mingw32-windres -O coff -o ../ressources_windows_amd64.syso filtre.rc)
go vet ./... && go test ./...
mkdir -p sortie
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o sortie/FiltreWeb.exe .
wixl -a x64 -D Version="$version" -o "sortie/FiltreWeb-$version.msi" ressources/filtre.wxs
ls -l sortie
