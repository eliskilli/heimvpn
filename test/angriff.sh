#!/bin/bash
# Greift HeimVPN im künstlichen Netz an. Der Angreifer sitzt beim Anbieter: Er liest mit, leitet um und fälscht.
# Aufruf: sudo test/angriff.sh BINARY WEBSERVER PROBE
. "$(dirname "$0")/netz.sh"
PROBE=$(realpath "$3")
SECRET="GEHEIM$RANDOM$RANDOM$RANDOM"
NAME=$(basename "$BIN" | cut -c1-15)
kill_in() { # Netz, Programm, Signal
  ip netns pids $1 | while read -r pid; do [ "$(cat /proc/$pid/comm 2>/dev/null)" = "$2" ] && kill -$3 $pid; done
}
capture() {
  on $C tcpdump --immediate-mode -i eth0 -w "$W/$1.pcap" -U 'not arp and not icmp6' 2>"$W/$1.err" &
  wait_for listening "$W/$1.err" 20 || bad "Mitschnitt startet nicht"
}
stop_capture() { sleep 0.3; kill_in $C tcpdump TERM; sleep 0.3; }
start_client() { : >"$W/client.log"; on $C env XDG_CONFIG_HOME="$W/run" "$BIN" connect "$LINK" >"$W/client.log" 2>&1 & wait_for 'verbunden' "$W/client.log" 60; }
stop_client() { kill_in $C "$NAME" INT; sleep 1.5; }
use_secret() { fetch -H "X-Geheim: $SECRET" "http://internet.test/echo?text=$SECRET"; on $C dig +time=1 +tries=1 "$SECRET.test" @10.3.0.2 >/dev/null 2>&1; }
visible() { grep -qai "$SECRET" "$W/$1.pcap" && echo sichtbar || echo unsichtbar; }
only() { # Weg, auf den der Client gezwungen wird
  on $I iptables -F FORWARD
  [ "$1" = https ] && on $I iptables -A FORWARD -i v1 -p udp -d 10.2.0.2 -j DROP || on $I iptables -A FORWARD -i v1 -p tcp -d 10.2.0.2 -j DROP
}

echo "1. Mitlesen: Ist irgendwo Klartext zu sehen?"
capture ohne; on $C curl -s -m 5 --resolve internet.test:80:10.3.0.2 "http://internet.test/echo?text=$SECRET" >/dev/null; on $C dig +time=1 +tries=1 "$SECRET.test" @10.3.0.2 >/dev/null 2>&1; stop_capture
check "Gegenprobe ohne VPN" "$(visible ohne)" sichtbar
for way in https http3; do
  only $way; capture $way; start_client
  check "$way: Inhalt kommt an" "$(use_secret)" "$SECRET"
  stop_client; stop_capture
  check "$way: Inhalt, Kopfzeilen und Namen" "$(visible $way)" unsichtbar
  check "$way: Kennung des Geräts" "$(grep -qa "$(python3 -c "import json;print(json.load(open('$W/server.json'))['clients'][0]['password'])")" "$W/$way.pcap" && echo sichtbar || echo unsichtbar)" unsichtbar
done
on $I iptables -F FORWARD

both() { echo "$(grep -c Mbit "$W/m.txt") gehen, $(grep -c 'geht nicht' "$W/m.txt") nicht"; }
echo "2. Gefälschter Server: gleiche Adresse, gleiche Zugangsdaten, andere Schlüssel"
on $S "$BIN" server setup -state "$W/neu.json" -no-service -skip-check -host zuhause.test -sni www.tarnung.test -device laptop -listen 8443 >/dev/null
python3 - "$W" <<'PY'
import json,sys
echt,falsch=(json.load(open(f'{sys.argv[1]}/{n}.json')) for n in ('server','neu'))
falsch['clients']=echt['clients']; falsch['short_id']=echt['short_id']
json.dump(falsch,open(f'{sys.argv[1]}/falsch.json','w'))
PY
measure >"$W/m.txt"; check "Gegenprobe mit echtem Server" "$(both)" "2 gehen, 0 nicht"
on $S "$BIN" server run -state "$W/falsch.json" >"$W/falsch.log" 2>&1 & sleep 1
for proto in tcp udp; do on $S iptables -t nat -A PREROUTING -i eth0 -p $proto --dport 443 -j REDIRECT --to-ports 8443; done
measure >"$W/m.txt"
check "Client lehnt die Fälschung auf beiden Wegen ab" "$(both)" "0 gehen, 2 nicht"
[ "$(on $S iptables -t nat -nvL PREROUTING | awk '/REDIRECT/ && $1 > 0' | wc -l)" = 2 ] && ok "Umleitung hat gegriffen" || bad "Umleitung hat nicht gegriffen"
on $S iptables -t nat -F

echo "3. Fremde Zugänge"
LINK_OK=$LINK
LINK=$(python3 - "$LINK" <<'PY'
import base64,json,sys
b=sys.argv[1][10:]; p=json.loads(base64.urlsafe_b64decode(b+'='*(-len(b)%4)))
p['uuid']='00000000-0000-4000-8000-000000000000'; p['pw']='falsch'
print('heimvpn://'+base64.urlsafe_b64encode(json.dumps(p).encode()).decode().rstrip('='))
PY
)
measure >"$W/m.txt"; LINK=$LINK_OK
check "Falsche Zugangsdaten werden abgewiesen" "$(both)" "0 gehen, 2 nicht"
check "Fremder sieht über UDP 443 die echte Webseite" "$(on $C "$PROBE" https://10.2.0.2/)" "200 echte Webseite"
check "auch mit geratenem Kennwort" "$(on $C "$PROBE" https://10.2.0.2/ falsch)" "200 echte Webseite"
check "Gegenprobe: richtiges Kennwort wird erkannt" "$(on $C "$PROBE" https://10.2.0.2/ "$(python3 -c "import json;print(json.load(open('$W/server.json'))['clients'][0]['password'])")" | cut -c1-3)" 233
PORTS=$(on $S ss -Hltunp | grep -a "$NAME" | awk '{print $5}' | grep -vE '^127\.0\.0\.1:|:8443$' | sed 's/.*://' | sort -u | tr '\n' ' ')
check "Server ist von außen nur auf 443 offen" "$PORTS" "443 "

echo "4. Falsche Route aus dem fremden WLAN (TunnelVision)"
start_client; check "Gegenprobe: Tunnel steht" "$(fetch http://10.3.0.2/ip)" 10.2.0.2; capture route
on $C ip route add 10.3.0.0/24 via 10.1.0.1 dev eth0
fetch http://10.3.0.2/ip >"$W/ip.txt"
check "Internet sieht nicht das Gerät" "$(grep -c 10.1.0.2 "$W/ip.txt")" 0
on $C ip route del 10.3.0.0/24 via 10.1.0.1 dev eth0; stop_capture
check "kein Paket am Tunnel vorbei" "$(tcpdump -nr "$W/route.pcap" 'dst host 10.3.0.2' 2>/dev/null | wc -l)" 0

echo "5. Absturz: Programm wird hart beendet"
# Ein Container auf dem Gerät, der über dessen Verbindung ins Netz geht.
D=${P}d; ip netns add $D; on $D ip link set lo up
on $C ip link add docker0 type veth peer name eth0 netns $D
on $C ip addr add 172.30.0.1/24 dev docker0; on $C ip link set docker0 up
on $D ip addr add 172.30.0.2/24 dev eth0; on $D ip link set eth0 up; on $D ip route add default via 172.30.0.1
on $C sysctl -qw net.ipv4.ip_forward=1; on $C iptables -t nat -A POSTROUTING -s 172.30.0.0/24 -o eth0 -j MASQUERADE
inside() { on $D curl -s -m 5 http://10.3.0.2/ip; }
check "Container geht durch den Tunnel" "$(inside)" 10.2.0.2
capture crash
kill_in $C "$NAME" KILL; sleep 1
check "Internet bleibt gesperrt" "$(fetch http://10.3.0.2/ip)" ""
check "auch für den Container" "$(inside)" ""
stop_capture
check "kein Paket am Tunnel vorbei" "$(tcpdump -nr "$W/crash.pcap" 'dst host 10.3.0.2' 2>/dev/null | wc -l)" 0
start_client && ok "neu verbinden geht trotz Sperre" || bad "neu verbinden geht nicht"
check "Internet geht wieder über Zuhause" "$(fetch http://internet.test/ip)" 10.2.0.2
kill_in $C "$NAME" KILL; sleep 0.5
on $C "$BIN" unlock >/dev/null 2>&1
check "Sperre lässt sich von Hand aufheben" "$(fetch http://10.3.0.2/ip)" 10.1.0.2
check "Gegenprobe: Container geht ohne Sperre direkt" "$(inside)" 10.1.0.2
start_client; stop_client
check "normales Trennen hinterlässt keine Sperre" "$(fetch http://10.3.0.2/ip)" 10.1.0.2
verdict
