#!/bin/bash
# Prüft den echten Tunnel in einem künstlichen Netz: Gerät -- Anbieter -- {Zuhause, Internet}.
# Der Anbieter hat 100 Mbit/s und kann je Protokoll drosseln oder sperren.
# Aufruf: sudo test/netns.sh BINARY WEBSERVER
set -u
unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY all_proxy
BIN=$(realpath "$1"); WEB=$(realpath "$2"); P=hv$$; W=$(mktemp -d); FAIL=0
C=${P}c I=${P}i S=${P}s N=${P}n
on() { ip netns exec "$@"; }
ok() { echo "  ok      $1"; }
bad() { echo "  FEHLER  $1"; FAIL=1; }
check() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1: '$2' statt '$3'"; fi; }
cleanup() {
  for n in $C $I $S $N; do ip netns pids $n 2>/dev/null | xargs -r kill 2>/dev/null; done
  wait 2>/dev/null
  for n in $C $I $S $N; do ip netns del $n 2>/dev/null; rm -rf /etc/netns/$n; done
  [ $FAIL = 0 ] && rm -rf "$W" || echo "Protokolle: $W"
}
trap cleanup EXIT

for n in $C $I $S $N; do ip netns add $n; on $n ip link set lo up; mkdir -p /etc/netns/$n; : > /etc/netns/$n/resolv.conf; done
V6=; [ -e /proc/net/if_inet6 ] && V6=1
link() { # Netz, Nummer
  ip link add v$2 netns $I type veth peer name eth0 netns $1
  on $I ip addr add 10.$2.0.1/24 dev v$2; on $I ip link set v$2 up
  on $1 ip addr add 10.$2.0.2/24 dev eth0; on $1 ip link set eth0 up
  on $1 ip route add default via 10.$2.0.1
  [ $V6 ] || return
  on $I ip -6 addr add fd00:$2::1/64 dev v$2 nodad; on $1 ip -6 addr add fd00:$2::2/64 dev eth0 nodad
  on $1 ip -6 route add default via fd00:$2::1
}
link $C 1; link $S 2; link $N 3
on $I sysctl -qw net.ipv4.ip_forward=1; [ $V6 ] && on $I sysctl -qw net.ipv6.conf.all.forwarding=1
printf '127.0.0.1 localhost\n10.3.0.2 www.tarnung.test internet.test\n' > /etc/netns/$S/hosts
printf '127.0.0.1 localhost\n10.2.0.2 zuhause.test\n' > /etc/netns/$C/hosts
echo 'nameserver 10.3.0.2' > /etc/netns/$C/resolv.conf

shape() { # TCP-Rate, UDP-Rate zum Gerät
  on $I tc qdisc del dev v1 root 2>/dev/null
  on $I tc qdisc add dev v1 root handle 1: htb default 1 r2q 1000
  on $I tc class add dev v1 parent 1: classid 1:1 htb rate $1
  on $I tc class add dev v1 parent 1: classid 1:2 htb rate $2
  on $I tc filter add dev v1 parent 1: protocol ip u32 match ip protocol 17 0xff flowid 1:2
}
shape 100mbit 100mbit

on $N "$WEB" 2>"$W/web.log" &
on $S "$WEB" -plain 10.2.0.2:8080 -text heimdienst &
on $S "$WEB" -plain 127.0.0.1:9090 -text privat &

# Fremde Zertifikate kennt die Prüfung nicht, deshalb --skip-check.
"$BIN" server setup -state "$W/server.json" -no-service -skip-check -host zuhause.test -sni www.tarnung.test -device laptop > "$W/link.txt" || exit 1
LINK=$(grep '^heimvpn://' "$W/link.txt")
on $S "$BIN" server run -state "$W/server.json" >"$W/server.log" 2>&1 &
sleep 1.5

measure() { on $C env XDG_CONFIG_HOME="$W/test" "$BIN" test "$LINK" 2>/dev/null; }
speed() { grep "$1" "$W/m.txt" | grep -o '[0-9.]* Mbit' | cut -d. -f1; }
fetch() { on $C curl -s -m 6 "$@"; }

echo "1. Tarnung"
check "Fremder sieht über TCP 443 die echte Webseite" "$(fetch -k --resolve www.tarnung.test:443:10.2.0.2 https://www.tarnung.test/)" "echte Webseite"

echo "2. Freies Netz: beide Wege"
measure > "$W/m.txt"; cat "$W/m.txt" | grep Mbit
[ "$(speed HTTPS)" -ge 50 ] 2>/dev/null && ok "HTTPS nutzt die Leitung" || bad "HTTPS zu langsam"
[ "$(speed HTTP/3)" -ge 50 ] 2>/dev/null && ok "HTTP/3 nutzt die Leitung" || bad "HTTP/3 zu langsam"

[ $V6 ] && check "IPv6 geht ohne VPN direkt" "$(fetch -6 'http://[fd00:3::2]/ip')" "fd00:1::2"

echo "3. Anbieter drosselt UDP auf 2 Mbit/s: Client muss TCP nehmen"
shape 100mbit 2mbit
on $C tcpdump -i eth0 -w "$W/leak.pcap" -U 'not arp and not icmp6' 2>/dev/null & 
sleep 1
on $C env XDG_CONFIG_HOME="$W/run" "$BIN" connect "$LINK" >"$W/client.log" 2>&1 &
for _ in $(seq 40); do grep -q verbunden "$W/client.log" && break; sleep 0.5; done
grep -E 'Messung|verbunden' "$W/client.log"
grep -q 'verbunden über HTTPS' "$W/client.log" && ok "nimmt HTTPS trotz gleich gutem Ping" || bad "falscher Weg"

echo "4. Verkehr läuft über Zuhause"
check "Internet sieht die Heim-IP" "$(fetch http://internet.test/ip)" "10.2.0.2"
check "Heimdienst über LAN-Adresse" "$(fetch http://10.2.0.2:8080/)" "heimdienst"
check "Heimdienst über 10.255.77.1" "$(fetch http://10.255.77.1:8080/)" "heimdienst"
check "localhost-Dienst des Servers bleibt privat" "$(fetch http://10.255.77.1:9090/)$(fetch http://127.0.0.1:9090/)" ""
[ $V6 ] || echo "  --      IPv6 ist hier abgeschaltet und wird nicht geprüft"
[ $V6 ] && check "IPv6 geht nicht am Tunnel vorbei" "$(fetch -6 'http://[fd00:3::2]/ip')" ""
RATE=$(fetch -o /dev/null -w '%{speed_download}' http://internet.test/big | cut -d. -f1)
echo "  Download durch den Tunnel: $((RATE * 8 / 1000000)) Mbit/s"
[ $((RATE * 8 / 1000000)) -ge 40 ] && ok "volles Tempo trotz Drosselung" || bad "zu langsam"

echo "5. TCP-Weg wird gesperrt: Wechsel auf HTTP/3"
on $I iptables -A FORWARD -p tcp -d 10.2.0.2 --dport 443 -j DROP; T=$SECONDS
for _ in $(seq 60); do grep -q 'verbunden über HTTP/3' "$W/client.log" && break; sleep 0.5; done
grep -q 'verbunden über HTTP/3' "$W/client.log" && ok "gewechselt nach $((SECONDS - T)) s (mit Messung)" || bad "kein Wechsel"
check "Internet geht weiter" "$(fetch http://internet.test/ip)" "10.2.0.2"

echo "6. Alles gesperrt: nichts darf ungeschützt raus"
on $I iptables -A FORWARD -p udp -d 10.2.0.2 -j DROP
check "kein Zugriff am Tunnel vorbei" "$(fetch http://10.3.0.2/ip)" ""
on $C pkill -INT tcpdump; sleep 0.5
LEAKS=$(tcpdump -nr "$W/leak.pcap" 'src host 10.1.0.2 and not (dst host 10.2.0.2 and (port 443 or icmp))' 2>/dev/null; tcpdump -nr "$W/leak.pcap" 'ip6 and src host fd00:1::2' 2>/dev/null)
check "Mitschnitt: nur Pakete an Zuhause:443" "$LEAKS" ""
[ "$(tcpdump -nr "$W/leak.pcap" 2>/dev/null | wc -l)" -gt 1000 ] && ok "Mitschnitt enthält Daten" || bad "Mitschnitt leer"
grep -qa www.tarnung.test "$W/leak.pcap" && ok "sichtbarer Name ist die Tarn-Webseite" || bad "Tarnname fehlt"

echo "7. Trennen räumt auf"
on $I iptables -F FORWARD
ip netns pids $C | xargs -r kill -INT; sleep 2
check "Internet wieder direkt" "$(fetch http://10.3.0.2/ip)" "10.1.0.2"
check "Adapter ist weg" "$(on $C ip -o link show heimvpn 2>/dev/null)" ""
[ $FAIL = 0 ] && echo "ALLES OK" || echo "ES GAB FEHLER"
exit $FAIL
