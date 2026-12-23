#!/bin/bash
# Baut alle Programmdateien nach dist/. Braucht Go 1.26 oder neuer.
set -eu
cd "$(dirname "$0")"
TAGS=with_gvisor,with_quic,with_utls,badlinkname,tfogo_checklinkname0
export CGO_ENABLED=0
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --admin --manifest cli \
  --product-name HeimVPN --file-description HeimVPN --icon winres/icon.png
build() { GOOS=$1 GOARCH=$2 go build -tags "$TAGS" -trimpath -ldflags "-checklinkname=0 -s -w" -o "dist/$3" .; echo "dist/$3"; }
build windows amd64 HeimVPN.exe &
build linux amd64 heimvpn-linux-amd64 &
build linux arm64 heimvpn-linux-arm64 &
wait %1 && wait %2 && wait %3
