#!/bin/bash
# Baut alle Programmdateien nach dist/. Braucht Go 1.26 oder neuer.
set -eu
cd "$(dirname "$0")"
TAGS=with_gvisor,with_quic,with_utls,badlinkname,tfogo_checklinkname0
export CGO_ENABLED=0
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --admin --manifest gui \
  --product-name HeimVPN --file-description HeimVPN --icon winres/icon.png
build() { GOOS=$1 GOARCH=$2 go build -tags "$TAGS" -trimpath -ldflags "-checklinkname=0 -s -w" -o "dist/$3" .; echo "dist/$3"; }
build windows amd64 HeimVPN.exe &
build linux amd64 heimvpn-linux-amd64 &
build linux arm64 heimvpn-linux-arm64 &
wait %1 && wait %2 && wait %3

# Lizenztexte aller Bibliotheken, die in mindestens einer der Dateien stecken.
{
  echo "HeimVPN steht unter der GPLv3, siehe LICENSE. Eingebaute Bibliotheken und ihre Lizenzen:"
  printf '\n===== Go =====\n\n'; cat "$(go env GOROOT)/LICENSE"
  for f in HeimVPN.exe heimvpn-linux-amd64 heimvpn-linux-arm64; do go version -m "dist/$f"; done |
    awk '$1 == "dep" { print $2 "@" $3 }' | sort -u | while read -r module; do
      dir=$(go list -m -f '{{.Dir}}' "${module%@*}")
      files=$(find "$dir" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \))
      [ -n "$files" ] || { echo "Keine Lizenzdatei: $module" >&2; exit 1; }
      sdk="$dir/webviewloader/sdk/LICENSE.txt"; [ ! -f "$sdk" ] || files="$files"$'\n'"$sdk" # Ladehilfe von Microsoft
      printf '\n===== %s =====\n\n' "$module"; echo "$files" | while read -r file; do cat "$file"; echo; done
    done
} > dist/LIZENZEN.txt
cp LICENSE dist/LICENSE
(cd dist && sha256sum HeimVPN.exe heimvpn-linux-amd64 heimvpn-linux-arm64 > SHA256SUMS.txt)
