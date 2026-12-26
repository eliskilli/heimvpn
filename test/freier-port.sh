#!/bin/bash
# Sagt, auf welchem Port der Testserver laufen kann. Auf manchen Rechnern von GitHub belegt deren eigener Dienst
# „outbound-proxy“ den Port 443, dann ist es 8443.
free() {
  python3 - "$1" 2>&1 <<'PY'
import socket, sys
for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
    with socket.socket(socket.AF_INET6, kind) as s:
        s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        s.bind(("::", int(sys.argv[1])))
        if kind == socket.SOCK_STREAM: s.listen()
PY
}
for port in 443 443 443 8443; do
  why=$(free $port) && { echo "Testserver nimmt Port $port" >&2; echo $port; exit 0; }
  { echo "Port $port ist belegt: ${why##*$'\n'}"; ss -Hatunp "sport = :$port"; } >&2
  sleep 3
done
exit 1
