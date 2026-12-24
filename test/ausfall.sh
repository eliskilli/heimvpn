#!/bin/bash
# Prüft, ob HeimVPN Ausfälle und Netzwechsel selbst bemerkt und behebt.
# Aufruf: sudo test/ausfall.sh BINARY WEBSERVER [ABSCHNITTE, z. B. "1 4"]
. "$(dirname "$0")/netz.sh"
NAME=$(basename "$BIN" | cut -c1-15)
RESOLVED=${RESOLVED:-/usr/lib/systemd/systemd-resolved}

through() { [ "$(on $C curl -s -m 2 http://10.3.0.2/ip)" = 10.2.0.2 ]; }
recovers() { # Name, Grenze in Sekunden
  local start=$SECONDS
  until through; do [ $((SECONDS - start)) -gt $2 ] && { bad "$1: nach $2 s immer noch kein Internet"; return 1; }; sleep 0.5; done
  ok "$1: Internet geht nach $((SECONDS - start)) s"
}
events() { grep -aE '^[0-9/]+ .*(Messung|Aktiver|antwortet)' "$W/client.log" | tail -${1:-8} | cut -c1-150; }
start() { on $C env XDG_CONFIG_HOME="$W/run" "$BIN" connect "$LINK" >"$W/client.log" 2>&1 & }
connected() { for _ in $(seq 80); do grep -q "verbunden über $1" "$W/client.log" && return; sleep 0.5; done; bad "verbindet nicht über $1"; events; }
stop() { ip netns pids $C | while read -r p; do [ "$(cat /proc/$p/comm 2>/dev/null)" = "$NAME" ] && kill -INT $p; done; sleep 2; }
names_from() { # Adresse, weitere Optionen
  ip netns pids $I | while read -r p; do grep -qa -- -dns /proc/$p/cmdline && kill $p; done; sleep 0.3; on $I "$WEB" -dns "$@" &
}

# Wie systemd: Beendet sich der Server, startet er neu. Das tut er mit Absicht, wenn sich seine LAN-Adresse ändert.
ip netns pids $S | while read -r p; do [ "$(cat /proc/$p/comm)" = "$NAME" ] && kill $p; done; sleep 0.5
on $S env SSL_CERT_FILE="$W/tarnung.pem" bash -c 'while :; do "$0" server run -state "$1/server.json" >>"$1/server.log" 2>&1; sleep 4; done' "$BIN" "$W" &
sleep 1.5

teil1() {
echo "1. Bestehende Verbindungen gehen, neue zum Server nicht mehr"
shape 100mbit 20mbit; start; connected HTTPS
on $I iptables -A FORWARD -i v1 -p tcp --syn -d 10.2.0.2 -j DROP
through && bad "Gegenprobe: Sperre wirkt nicht" || ok "Gegenprobe: Sperre wirkt"
recovers "Wechsel auf HTTP/3" 60 || events
on $I iptables -F FORWARD; stop
}

teil2() {
echo "2. Namensserver des fremden Netzes beantwortet nur Fragen nach IPv4, später gar nichts mehr"
shape 100mbit 20mbit; names_from 10.2.0.2 -nur4; start; connected HTTPS; sleep 6
SLOW=$(for _ in $(seq 12); do on $C curl -s -m 9 -o /dev/null -w '%{time_total}\n' http://10.3.0.2/ip; sleep 1; done | awk '$1 > 1' | wc -l)
check "neue Verbindungen warten nicht auf IPv6" "$SLOW langsam" "0 langsam"
on $I iptables -I INPUT -i v1 -p udp --dport 53 -j DROP; sleep 8 # die Adresse gilt 5 s
LOST=0; for _ in $(seq 20); do through || LOST=$((LOST + 1)); sleep 1; done
check "Internet geht weiter" "$LOST Aussetzer" "0 Aussetzer"
on $I iptables -F INPUT; stop; names_from 10.2.0.2
}

teil3() {
echo "3. Server zuhause bekommt eine neue Adresse, das Netz lässt nur TCP zu"
shape 100mbit 20mbit; on $I iptables -A FORWARD -p udp -d 10.2.0.0/24 -j DROP; start; connected HTTPS
on $C python3 - >"$W/offen.log" 2>&1 <<'PY' &
import http.client, time
c = http.client.HTTPConnection("10.3.0.2", timeout=90)
while True:
    try: c.request("GET", "/ip"); c.getresponse().read()
    except Exception as e: print("getrennt:", e, flush=True); break
    time.sleep(1)
PY
sleep 3; on $S ip addr del 10.2.0.2/24 dev eth0; sleep 15
on $S ip addr add 10.2.0.3/24 dev eth0; on $S ip route replace default via 10.2.0.1; names_from 10.2.0.3
start_at=$SECONDS; until [ "$(on $C curl -s -m 2 http://10.3.0.2/ip)" = 10.2.0.3 ] || [ $((SECONDS - start_at)) -gt 45 ]; do sleep 0.5; done
[ $((SECONDS - start_at)) -le 45 ] && ok "Internet geht nach $((SECONDS - start_at)) s wieder" || { bad "kein Internet unter der neuen Adresse"; events; }
[ -s "$W/offen.log" ] && ok "offene Verbindung hängt nicht weiter" || bad "offene Verbindung hängt weiter"
stop; on $I iptables -F FORWARD
on $S ip addr del 10.2.0.3/24 dev eth0; on $S ip addr add 10.2.0.2/24 dev eth0; on $S ip route replace default via 10.2.0.1; names_from 10.2.0.2
}

teil4() {
echo "4. HTTPS ist gedrosselt, HTTP/3 fällt kurz aus"
shape 3mbit 100mbit 2>/dev/null; start; connected HTTP/3
on $I iptables -A FORWARD -p udp -d 10.2.0.2 -j DROP; connected HTTPS; on $I iptables -F FORWARD
RATE=0; from=$SECONDS; while [ $RATE -lt 40 ] && [ $((SECONDS - from)) -lt 120 ]; do
  sleep 5; RATE=$(on $C curl -s -m 4 -o /dev/null -w '%{speed_download}' http://10.3.0.2/big | cut -d. -f1); RATE=$((RATE * 8 / 1000000))
done
[ $RATE -ge 40 ] && ok "nach $((SECONDS - from)) s wieder auf dem schnellen Weg: $RATE Mbit/s" || { bad "bleibt auf dem langsamen Weg: $RATE Mbit/s"; events; }
ip netns pids $S | while read -r p; do [ "$(cat /proc/$p/comm)" = "$NAME" ] && kill -KILL $p; done; sleep 4
recovers "Server stürzt ab und startet neu" 45 || events
stop; shape 100mbit 100mbit
}

teil5() {
echo "5. WLAN-Wechsel mit systemd-resolved, der alte Namensserver ist weg"
if [ -x "$RESOLVED" ] && command -v dbus-daemon >/dev/null; then
  on $I ip addr add 10.4.0.1/24 dev v1; on $I iptables -A INPUT -s 10.4.0.0/24 -d 10.1.0.1 -j DROP
  echo 'nameserver 127.0.0.53' >/etc/netns/$C/resolv.conf
  cat >"$W/bus.conf" <<X
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><listen>unix:path=/run/dbus/system_bus_socket</listen><auth>EXTERNAL</auth><policy context="default">
<allow send_destination="*" eavesdrop="true"/><allow receive_sender="*" eavesdrop="true"/><allow own="*"/><allow user="*"/></policy></busconfig>
X
  # Eigenes /run, damit nichts auf den echten Dienst des Rechners trifft.
  cat >"$W/dienste.sh" <<'X'
mount --make-rprivate /; mount -t tmpfs tmpfs /run; mkdir -p /run/dbus /run/systemd/resolve
if ! id systemd-resolve >/dev/null 2>&1; then
  (cat /etc/passwd; echo 'systemd-resolve:x:992:992::/:/usr/sbin/nologin') >/run/passwd; (cat /etc/group; echo 'systemd-resolve:x:992:') >/run/group
  mount --bind /run/passwd /etc/passwd; mount --bind /run/group /etc/group
fi
chown systemd-resolve: /run/systemd/resolve
dbus-daemon --config-file="$1/bus.conf" --nofork --nopidfile & sleep 0.5
exec "$2"
X
  on $C unshare -m bash "$W/dienste.sh" "$W" "$RESOLVED" >"$W/resolved.log" 2>&1 &
  R=; for _ in $(seq 20); do
    for p in $(ip netns pids $C); do [ "$(cat /proc/$p/comm 2>/dev/null)" = systemd-resolve ] && R=$p; done
    [ "$R" ] && nsenter -t $R -m -n resolvectl status >/dev/null 2>&1 && break; sleep 0.5
  done
  [ "$R" ] || { bad "systemd-resolved startet nicht"; tail -20 "$W/resolved.log"; return; }
  inside() { nsenter -t $R -m -n "$@"; }
  inside resolvectl dns eth0 10.1.0.1; inside resolvectl domain eth0 '~.'; sleep 1.5
  check "Gegenprobe: systemd-resolved löst auf" "$(inside getent hosts zuhause.test | awk '{print $1}')" 10.2.0.2
  inside env XDG_CONFIG_HOME="$W/run" "$BIN" connect "$LINK" >"$W/client.log" 2>&1 &
  connected ''; sleep 6
  on $C ip addr flush dev eth0 scope global; sleep 1
  on $C ip addr add 10.4.0.2/24 dev eth0; on $C ip route replace default via 10.4.0.1; inside resolvectl dns eth0 10.4.0.1
  recovers "nach dem Wechsel" 45 || events
  sleep 6; recovers "auch wenn die alte Adresse nicht mehr gilt" 5
  check "Namen löst weiter der Server auf" "$(on $C dig +short +time=3 +tries=1 internet.test @10.255.78.2)" 10.3.0.2
  stop
else
  echo "  --      systemd-resolved fehlt hier und wird nicht geprüft"
fi
}

for n in ${3:-1 2 3 4 5}; do teil$n; done
verdict
