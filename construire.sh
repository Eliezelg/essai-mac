#!/bin/sh
# Construit l'installateur Windows. Demande Go et, pour l'icône seulement, x86_64-w64-mingw32-windres.
set -e
cd "$(dirname "$0")"
(cd ressources && x86_64-w64-mingw32-windres -O coff -o ../ressources_windows_amd64.syso filtre.rc)
go vet ./... && go test ./...
mkdir -p sortie
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o sortie/FiltreWeb-Installer.exe .
ls -l sortie
