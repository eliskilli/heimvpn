#!/bin/bash
# Diagnose für die Tests: Wer hält Port 443, wenn die Einrichtung ihn als belegt meldet?
echo "Ports für ausgehende Verbindungen: $(cat /proc/sys/net/ipv4/ip_local_port_range)"
echo "Offene Verbindungen und Dienste:"; ss -Hatunp 'sport = :443'
echo "Nur reservierte Ports:"; ss -Htunp --bound-inactive 2>&1 | grep ':443 '
python3 - <<'PY'
import socket,time
for name, protocol in (("TCP", 6), ("MPTCP", 262)):
    for _ in range(3):
        try:
            with socket.socket(socket.AF_INET6, socket.SOCK_STREAM, protocol) as s:
                s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.setsockopt(41, socket.IPV6_V6ONLY, 0)
                s.bind(("::", 443)); s.listen(); print(name, "geht")
        except OSError as e: print(name, e)
        time.sleep(1)
PY
