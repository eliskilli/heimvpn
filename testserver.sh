#!/bin/bash
# Macht aus einem frischen Mietserver (Ubuntu oder Debian) einen HeimVPN-Testserver.
#
#   curl -fsSL https://raw.githubusercontent.com/eliskilli/heimvpn/main/testserver.sh | sudo bash
#
# Eigene Adresse statt der erkannten IP:  ... | sudo bash -s -- mein-name.example.org
set -euo pipefail

REPO=https://github.com/eliskilli/heimvpn/releases/latest/download
ACCESS=/root/heimvpn-zugang.txt
PORT=${PORT:-443} # nur die automatischen Tests nehmen manchmal einen anderen

fail() { echo "Fehler: $1" >&2; exit 1; }

# Adresse aus privaten Netzen, dann sitzt der Server hinter einem Router oder einer Cloud-Umsetzung.
private() { [[ "$1" =~ ^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.|100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.) ]]; }

main() {
  [ "$(id -u)" = 0 ] || fail "bitte mit sudo ausführen"
  if [ -f "$ACCESS" ]; then echo "Der Testserver läuft schon. Dein Zugang:"; cat "$ACCESS"; return; fi

  local file host
  case "$(uname -m)" in
    x86_64) file=heimvpn-linux-amd64 ;;
    aarch64) file=heimvpn-linux-arm64 ;;
    *) fail "Prozessor $(uname -m) wird nicht unterstützt" ;;
  esac

  host=${1:-}
  if [ -z "$host" ]; then
    host=$(ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')
    if private "$host"; then host=$(curl -4fsS -m 10 https://checkip.amazonaws.com) || fail "öffentliche IP nicht erkannt, bitte als Parameter angeben"; fi
  fi

  DIR=$(mktemp -d); trap 'rm -rf "$DIR"' EXIT
  if [ -n "${BINARY:-}" ]; then # für die automatischen Tests: vorhandene Datei statt Download
    cp "$BINARY" "$DIR/$file"
  else
    echo "Lade $file ..."
    curl -fsSL -o "$DIR/$file" "$REPO/$file"
    curl -fsSL -o "$DIR/SHA256SUMS.txt" "$REPO/SHA256SUMS.txt"
    (cd "$DIR" && sha256sum --quiet --check --ignore-missing SHA256SUMS.txt) || fail "Prüfsumme stimmt nicht"
  fi
  chmod +x "$DIR/$file"

  if command -v ufw >/dev/null && ufw status | grep -q 'Status: active'; then ufw allow "$PORT" >/dev/null; fi

  if [ -f /etc/heimvpn/server.json ]; then # ein früherer Versuch ist auf halbem Weg gescheitert
    "$DIR/$file" server update && "$DIR/$file" server link test >"$DIR/ausgabe.txt"
  else
    "$DIR/$file" server setup --host "$host" --sni www.microsoft.com --device test --port "$PORT" --listen "$PORT" </dev/null >"$DIR/ausgabe.txt"
  fi || fail "der Server ließ sich nicht einrichten. Mehr dazu: journalctl -u heimvpn"
  (umask 077; grep '^heimvpn://' "$DIR/ausgabe.txt" >"$ACCESS")

  echo; echo "Fertig. Testserver läuft unter $host (TCP und UDP $PORT)."
  echo "Diesen Link in HeimVPN.exe einfügen und wie ein Passwort behandeln:"; echo
  cat "$ACCESS"; echo
  echo "Verbindet sich der Client nicht, die Firewall beim Anbieter prüfen: TCP $PORT und UDP $PORT müssen offen sein."
}

main "$@"
