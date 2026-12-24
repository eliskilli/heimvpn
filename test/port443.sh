#!/bin/bash
# Auf den Rechnern von GitHub ist Port 443 manchmal kurz belegt. Wartet, bis er frei ist, und zeigt, wer ihn hält.
free() {
  python3 - 2>&1 <<'PY'
import socket
for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
    with socket.socket(socket.AF_INET6, kind) as s:
        s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        s.bind(("::", 443))
        if kind == socket.SOCK_STREAM: s.listen()
PY
}
for i in $(seq 40); do
  why=$(free) && { echo "Port 443 ist frei (Versuch $i)"; exit 0; }
  [ $i = 1 ] && { echo "${why##*$'\n'}"; ss -Hatunp 'sport = :443'; echo "nur reserviert:"; ss -Htunp --bound-inactive 2>&1 | grep ':443 '; }
  sleep 3
done
echo "Port 443 wird nicht frei"; exit 1
