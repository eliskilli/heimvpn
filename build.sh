#!/bin/bash
# Baut alle Programmdateien nach dist/. Veröffentlichte Dateien entstehen mit Go 1.27.5, damit kommt überall dasselbe heraus.
set -euo pipefail
cd "$(dirname "$0")"
TAGS=with_gvisor,with_quic,with_utls,badlinkname,tfogo_checklinkname0,with_external_windivert # das letzte lässt einen ungenutzten Treiber weg
export CGO_ENABLED=0
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --admin --manifest gui \
  --product-name HeimVPN --file-description HeimVPN --icon winres/icon.png
build() { GOOS=$1 GOARCH=$2 go build -buildvcs=false -tags "$TAGS" -trimpath -ldflags "-checklinkname=0 -s -w" -o "dist/$3" .; echo "dist/$3"; }
build windows amd64 HeimVPN.exe &
build linux amd64 heimvpn-linux-amd64 &
build linux arm64 heimvpn-linux-arm64 &
wait %1; wait %2; wait %3 # einzeln, sonst übersieht set -e einen Fehler

# Lizenztexte aller Bibliotheken, die in mindestens einer der Dateien stecken, auch die einzelner Unterordner.
licenses() { find "$@" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \); }
packages() { GOOS=$1 GOARCH=$2 go list -deps -tags "$TAGS" -f '{{with .Module}}{{if .Version}}{{.Path}} {{.Dir}} {{$.Dir}}{{end}}{{end}}' .; }
{
  echo "HeimVPN steht unter der GPLv3, siehe LICENSE. Eingebaute Bibliotheken und ihre Lizenzen:"
  printf '\n===== Go =====\n\n'; cat "$(go env GOROOT)/LICENSE"
  printf '\n===== Wintun (wintun.dll in HeimVPN.exe) =====\n\n'; cat winres/wintun-lizenz.txt
  { packages windows amd64; packages linux amd64; packages linux arm64; } | sort -u | while read -r module root dir; do
    [ -n "$(licenses "$root")" ] || { echo "Keine Lizenzdatei: $module" >&2; exit 1; }
    while :; do licenses "$dir"; [ "$dir" != "$root" ] || break; dir=$(dirname "$dir"); done | sed "s|^|$module $root |"
    [ ! -f "$root/webviewloader/sdk/LICENSE.txt" ] || echo "$module $root $root/webviewloader/sdk/LICENSE.txt" # Ladehilfe von Microsoft
  done | sort -u | while read -r module root file; do
    printf '\n===== %s =====\n\n' "$module${file#"$root"}"; cat "$file"
  done
} > dist/LIZENZEN.txt
cp LICENSE dist/LICENSE
(cd dist && sha256sum HeimVPN.exe heimvpn-linux-amd64 heimvpn-linux-arm64 > SHA256SUMS.txt)
