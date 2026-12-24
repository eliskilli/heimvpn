# Geänderte Bibliotheken

**sing-vmess** v0.2.9-0.20261130040717-f97239c0f17e von https://github.com/SagerNet/sing-vmess (GPLv3), geändert ist nur `vless/vision.go`:

Der HTTPS-Weg reicht Verbindungen, die selbst schon TLS 1.3 sprechen, nach dem Aufbau unverändert durch. Das Original
schließt darauf allein aus den Daten der Gegenseite. Eine unverschlüsselte Webseite konnte mit einem nachgemachten
TLS-Gruß also erreichen, dass der Rest ihrer Verbindung im fremden Netz lesbar war. Hier muss zusätzlich das eigene
Gerät die Verbindung mit einem TLS-ClientHello begonnen haben. `test/angriff.sh` prüft das.

Beim Aktualisieren von sing-box: neue Version hierher kopieren, die mit „HeimVPN“ markierte Änderung übernehmen oder den
Ordner samt `replace` in `go.mod` löschen, falls das Original die Prüfung bekommen hat.
