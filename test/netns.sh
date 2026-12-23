#!/bin/bash
# Prüft Tarnung, Tempo, Wegwechsel und Lecks im künstlichen Netz.
# Aufruf: sudo test/netns.sh BINARY WEBSERVER
. "$(dirname "$0")/netz.sh"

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
LEAKS=$(tcpdump -nr "$W/leak.pcap" 'src host 10.1.0.2 and not (dst host 10.2.0.2 and (port 443 or icmp)) and not (dst host 10.1.0.1 and udp port 53)' 2>/dev/null; tcpdump -nr "$W/leak.pcap" 'ip6 and src host fd00:1::2' 2>/dev/null)
NAMES=$(tcpdump -nr "$W/leak.pcap" 'dst port 53' 2>/dev/null | grep -o '? [^ ]*' | sort -u | tr -d '? \n')
check "offen nachgeschlagen wird nur der eigene Server" "$NAMES" "zuhause.test."
check "Mitschnitt: nur Pakete an Zuhause:443" "$LEAKS" ""
[ "$(tcpdump -nr "$W/leak.pcap" 2>/dev/null | wc -l)" -gt 1000 ] && ok "Mitschnitt enthält Daten" || bad "Mitschnitt leer"
grep -qa www.tarnung.test "$W/leak.pcap" && ok "sichtbarer Name ist die Tarn-Webseite" || bad "Tarnname fehlt"

echo "7. Trennen räumt auf"
on $I iptables -F FORWARD
ip netns pids $C | xargs -r kill -INT; sleep 2
check "Internet wieder direkt" "$(fetch http://10.3.0.2/ip)" "10.1.0.2"
check "Adapter ist weg" "$(on $C ip -o link show heimvpn 2>/dev/null)" ""
verdict
