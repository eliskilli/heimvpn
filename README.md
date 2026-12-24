# HeimVPN

Leitet den Internetverkehr deines Geräts über deinen eigenen Server zuhause. Von außen sieht das aus wie
normales Surfen, damit Netze, die VPNs erkennen und drosseln, nicht eingreifen.

| Weg | Sieht aus wie | Technik |
|---|---|---|
| HTTPS-Tarnung, TCP 443 | Chrome besucht eine bekannte Webseite. Paketlängen werden aufgefüllt. | VLESS + REALITY |
| HTTP/3-Tarnung, UDP 443 | Chrome streamt über HTTP/3 | Hysteria2 |

Beim Verbinden misst HeimVPN beide Wege und nimmt den mit mehr **Tempo**. Fällt er aus oder wird er gedrosselt,
wechselt es von selbst.

Alles im Tunnel ist mit TLS 1.3 verschlüsselt, und eine **Notsperre** hält das Internet zu, falls das VPN ausfällt.
Was geprüft ist und was HeimVPN nicht kann, steht in [docs/sicherheit.md](docs/sicherheit.md).

**Fertige Programme:** [neuestes Release](https://github.com/eliskilli/heimvpn/releases/latest)

## 1. Server zuhause einrichten

Du brauchst einen Linux-Server mit systemd (PC: `heimvpn-linux-amd64`, Raspberry Pi mit 64 Bit: `heimvpn-linux-arm64`)
und eine Adresse, unter der dein Heimnetz erreichbar ist. Bei wechselnder IP ist das ein DynDNS-Name, bei einer
FritzBox zum Beispiel über MyFRITZ!.

Auf dem Server herunterladen und einrichten (auf dem Raspberry Pi überall `arm64` statt `amd64`):

```bash
curl -fLO https://github.com/eliskilli/heimvpn/releases/latest/download/heimvpn-linux-amd64
```
```bash
chmod +x heimvpn-linux-amd64
```
```bash
sudo ./heimvpn-linux-amd64 server setup
```

Das Programm fragt drei Dinge ab, richtet den Dienst ein und zeigt zwei **Portfreigaben** (TCP und UDP 443), die du
im Router anlegst. Am Ende steht dein Zugangslink `heimvpn://…`. Behandle ihn wie ein Passwort. Noch einmal zeigt ihn
`sudo heimvpn server link laptop`. Benutze selbst nur Links von deinem eigenen Server, denn über ihn läuft dein ganzes
Internet.

Ist Port 443 schon belegt, hilft `--listen 8443`. Im Router leitest du dann 443 auf 8443 weiter.

**DS-Lite oder CGNAT** (keine eigene IPv4, häufig bei Kabel und Glasfaser): Portfreigaben für IPv4 gehen dann nicht.
Nimm einen DynDNS-Namen mit IPv6-Adresse, falls das fremde Netz IPv6 kann, oder frag deinen Anbieter nach einer IPv4.

## 2. Gerät verbinden

**Windows:** ProtonVPN beenden, `HeimVPN.exe` starten und die Administrator-Abfrage bestätigen. Link einfügen,
speichern, **Verbinden**. Das Schild zeigt beide Wege mit ihrem Tempo: Blau heißt verbunden, Gelb heißt, HeimVPN sucht
einen neuen Weg, Rot-Weiß heißt gesperrt. Schließt du das Fenster, wird getrennt.
Windows warnt beim ersten Start vor einem unbekannten Herausgeber, weil die Datei nicht signiert ist. Meldet es „Der
Computer wurde durch Windows geschützt“, geht es über *Weitere Informationen* und *Trotzdem ausführen* weiter.
Fehlt auf einem älteren Windows 10 die Komponente WebView2, öffnet sich die Oberfläche im Browser. Dann trennt nicht der
Browser, sondern das schwarze Fenster. Lass es offen.

**Teste vor der Reise:** Verbinde den Laptop mit dem Hotspot deines Handys statt mit dem WLAN zuhause und drücke
*Verbinden*. Unterwegs kannst du am Router nichts mehr ändern.

**Linux** (braucht das Paket `nftables`):
```bash
sudo ./heimvpn-linux-amd64 connect
```
Beim ersten Mal fragt das Programm nach dem Link und merkt ihn sich.

**Handy:** `server setup` und `server link` geben auch einen `vless://`-Link für Apps wie sing-box oder Hiddify aus. Er
nutzt nur den HTTPS-Weg, weil solche Apps beim HTTP/3-Weg den Server nicht zuverlässig prüfen.

**Nur messen**, ohne etwas umzustellen:
```bash
./heimvpn-linux-amd64 test
```

Im VPN ist dein Server immer unter `10.255.77.1` erreichbar, auch wenn beide Netze dieselben Adressen benutzen.
Andere Geräte zuhause erreichst du unter ihrer normalen Adresse. Dienste, die auf dem Server nur auf `localhost`
lauschen, bleiben gesperrt.

## Testserver auf einem Mietserver

Zum Ausprobieren ohne Router und Portfreigabe: bei einem beliebigen Anbieter den kleinsten Server mit Ubuntu oder Debian
und öffentlicher IPv4 mieten, per SSH anmelden und ausführen:

```bash
curl -fsSL https://raw.githubusercontent.com/eliskilli/heimvpn/main/testserver.sh | sudo bash
```

Am Ende steht der Zugangslink. Webseiten sehen dabei die IP des Mietservers. Nach dem Test den Server beim Anbieter
löschen, sonst kostet er weiter.

## Weitere Geräte

```bash
sudo heimvpn server add handy
```
```bash
sudo heimvpn server remove handy
```

## Neue Version

**Windows:** die alte `HeimVPN.exe` durch die neue ersetzen, der Zugang bleibt gespeichert.

**Server:** die neue Datei herunterladen und damit aktualisieren. Geräte und Links bleiben gültig.
```bash
chmod +x heimvpn-linux-amd64
```
```bash
sudo ./heimvpn-linux-amd64 server update
```

## Wenn es nicht geht

| Anzeige | Bedeutung |
|---|---|
| Beide Wege „keine Antwort“ | Portfreigabe fehlt, falsche Adresse oder DS-Lite |
| Nur HTTP/3 geht nicht | Netz sperrt UDP oder die UDP-Freigabe fehlt. HTTPS reicht. |
| „Internet gesperrt“ | HeimVPN wurde nicht normal beendet. Neu verbinden oder „Internet ohne VPN freigeben“ drücken. Ohne Fenster geht das mit `HeimVPN.exe unlock` oder `sudo ./heimvpn-linux-amd64 unlock`. |
| Anmeldeseite im Hotel oder Zug erscheint nicht | Erst trennen, dort anmelden, dann verbinden |
| Drucker oder NAS im fremden Netz weg | Gewollt: Solange du verbunden bist, geht nur Verkehr durch den Tunnel. |
| Dein Windows-PC ist per Freigabe oder Remotedesktop aus dem fremden Netz nicht mehr erreichbar | Ebenfalls gewollt, solange du verbunden bist. |
| Beide Wege gleich langsam | Meist der Upload zuhause, die Obergrenze für alles. Sonst drosselt das Netz auch normales HTTPS. |

Protokoll des Servers:
```bash
journalctl -u heimvpn -f
```

## Grenzen

- Webseiten sehen deine Heim-IP. Anonym wie mit ProtonVPN bist du nicht.
- Eine Tarnung ist keine Garantie: Viel Verkehr zu einem einzigen Privatanschluss kann auffallen.
- Die Notsperre gilt von „Verbinden“ bis „Trennen“, auch bei einem Absturz. Danach geht alles wieder direkt.
- IPv6 wird im Tunnel abgelehnt, Programme weichen auf IPv4 aus.
- Die Tarn-Webseite sollte im fremden Netz erlaubt sein und nicht selbst gedrosselt werden. Sie wird bei der
  Einrichtung festgelegt (`--sni`).

## Selbst bauen und prüfen

```bash
./build.sh
```
```bash
go build -o /tmp/web ./test/web && sudo test/netns.sh dist/heimvpn-linux-amd64 /tmp/web
```
```bash
go build -tags with_quic -ldflags=-checklinkname=0 -o /tmp/probe ./test/probe && sudo test/angriff.sh dist/heimvpn-linux-amd64 /tmp/web /tmp/probe
```

Mit Go 1.27.5 entstehen dabei Byte für Byte dieselben Dateien wie im Release.

**Neues Release:** auf GitHub unter *Actions → Release → Run workflow* die Version eingeben. GitHub baut die Dateien,
lässt alle Tests damit laufen und veröffentlicht sie nur, wenn alles besteht. Woher eine Datei stammt, zeigt:
```bash
gh attestation verify HeimVPN.exe --repo eliskilli/heimvpn
```

`test/netns.sh` baut ein Netz mit einem drosselnden Anbieter nach und prüft Tarnung, Tempo, Wechsel und Lecks.
`test/angriff.sh` greift HeimVPN in demselben Netz an, `test/ausfall.sh` prüft Ausfälle und Netzwechsel.
Den Aufbau beschreibt [docs/design.md](docs/design.md).

## Lizenz

HeimVPN ist freie Software unter der [GPLv3](LICENSE), ohne jede Gewährleistung. Es baut auf
[sing-box](https://github.com/SagerNet/sing-box) auf, ist aber kein Teil dieses Projekts und steht in keiner Verbindung
zu ihm. Die Lizenzen aller eingebauten Bibliotheken liegen jedem Release als `LIZENZEN.txt` bei.
