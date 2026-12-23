#!/bin/bash
# Künstliches Netz für die Tests, wird von netns.sh und angriff.sh eingebunden: Gerät -- Anbieter -- {Zuhause, Internet}.
# Der Anbieter hat 100 Mbit/s und kann je Protokoll drosseln oder sperren.
set -u
unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY all_proxy
BIN=$(realpath "$1"); WEB=$(realpath "$2"); P=hv$$; [ $(id -u) = 0 ] || { echo "bitte mit sudo starten"; exit 1; }; W=$(mktemp -d); FAIL=0
C=${P}c I=${P}i S=${P}s N=${P}n
on() { ip netns exec "$@"; }
ok() { echo "  ok      $1"; }
bad() { echo "  FEHLER  $1"; FAIL=1; }
check() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1: '$2' statt '$3'"; fi; }
cleanup() {
  for n in $C $I $S $N; do ip netns pids $n 2>/dev/null | xargs -r kill 2>/dev/null; done
  wait 2>/dev/null
  for n in $C $I $S $N ${P}d; do ip netns del $n 2>/dev/null; rm -rf /etc/netns/$n; done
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
echo '127.0.0.1 localhost' > /etc/netns/$C/hosts
echo 'nameserver 10.1.0.1' > /etc/netns/$C/resolv.conf # der Anbieter kennt den DynDNS-Namen des Servers

shape() { # TCP-Rate, UDP-Rate zum Gerät
  on $I tc qdisc del dev v1 root 2>/dev/null
  on $I tc qdisc add dev v1 root handle 1: htb default 1 r2q 1000
  on $I tc class add dev v1 parent 1: classid 1:1 htb rate $1
  on $I tc class add dev v1 parent 1: classid 1:2 htb rate $2
  on $I tc filter add dev v1 parent 1: protocol ip u32 match ip protocol 17 0xff flowid 1:2
}
shape 100mbit 100mbit

on $N "$WEB" -cert "$W/tarnung.pem" 2>"$W/web.log" &
on $I "$WEB" -dns 10.2.0.2 &
on $S "$WEB" -plain 10.2.0.2:8080 -text heimdienst &
on $S "$WEB" -plain 127.0.0.1:9090 -text privat &

# Fremde Zertifikate kennt die Prüfung nicht, deshalb --skip-check.
on $S "$BIN" server setup -state "$W/server.json" -no-service -skip-check -host zuhause.test -sni www.tarnung.test -device laptop > "$W/link.txt" || exit 1
LINK=$(grep '^heimvpn://' "$W/link.txt")
on $S env SSL_CERT_FILE="$W/tarnung.pem" "$BIN" server run -state "$W/server.json" >"$W/server.log" 2>&1 &
sleep 1.5

measure() { on $C env XDG_CONFIG_HOME="$W/test" "$BIN" test "$LINK" 2>/dev/null; }
speed() { grep "$1" "$W/m.txt" | grep -o '[0-9.]* Mbit' | cut -d. -f1; }
fetch() { on $C curl -s -m 6 "$@"; }

verdict() { [ $FAIL = 0 ] && echo "ALLES OK" || echo "ES GAB FEHLER"; exit $FAIL; }
wait_for() { for _ in $(seq $3); do grep -q "$1" "$2" 2>/dev/null && return 0; sleep 0.5; done; return 1; }
