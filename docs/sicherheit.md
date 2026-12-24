# Sicherheit

## Wogegen HeimVPN schützt

| Angriff | Schutz |
|---|---|
| Das fremde Netz liest mit | Beide Wege nutzen TLS 1.3. Sichtbar sind nur die IP-Adresse deines Servers, der Name der Tarn-Webseite und wie viel Verkehr fließt. Benutzt du einen DynDNS-Namen, sieht das Netz auch ihn, weil HeimVPN ihn dort nachschlagen muss. |
| Jemand gibt sich als dein Server aus | Dein Zugangslink enthält den Schlüssel deines Servers. Passt er nicht, verbindet HeimVPN nicht. |
| Fremde klopfen bei deinem Server an | Sie bekommen die Inhalte der echten Tarn-Webseite zu sehen, über TCP auch ihr echtes Zertifikat. Wie weit das trägt, steht unter [Grenzen](#grenzen). |
| Das VPN fällt aus oder HeimVPN stürzt ab | Die Notsperre liegt in der Firewall des Betriebssystems und hält das Internet zu. |
| Das WLAN legt eine Route am Tunnel vorbei (TunnelVision, CVE-2024-3661) | Die Notsperre lässt nur den Tunnel durch, egal was die Routen sagen. |
| Namensauflösung verrät besuchte Seiten | Alle Anfragen laufen durch den Tunnel zu deinem Server. Einzige Ausnahme ist der Name deines Servers selbst. |
| Jemand greift den Serverdienst an | Er läuft ohne Root-Rechte in einer systemd-Sandbox. Sein einziges Sonderrecht ist, Ports unter 1024 zu öffnen. |
| Eine Webseite greift auf die Oberfläche zu | Die Oberfläche hört nur auf 127.0.0.1, unter einer zufälligen Adresse, und lehnt fremde Herkunft ab. |

## Was geprüft wird

Bei jeder Änderung laufen auf GitHub:

- `test/angriff.sh`, dreimal hintereinander: Mitlesen mit einem Geheimwort, das im Mitschnitt nicht auftauchen darf,
  gefälschter Server, falsche Zugangsdaten, Anklopfen über HTTP/3, falsche Route, Absturz. Zu den wichtigen Prüfungen
  gibt es eine Gegenprobe, die zeigt, dass der Test ein Leck auch sehen würde.
- `test/netns.sh`: Tarnung, Tempo, Wegwechsel und Lecks in einem gedrosselten Netz.
- `test/ausfall.sh`: Netz sperrt neue Verbindungen, Namensserver fällt aus, Server bekommt eine neue Adresse oder stürzt
  ab, WLAN-Wechsel mit systemd-resolved.
- `test/windows.ps1`: Verbinden, falsche Route, Absturz und das App-Fenster auf echtem Windows Server.
- Der Serverdienst mit echtem systemd, auf PC und ARM: Rechte, Gerät hinzufügen und sperren, neue Version, und die
  Rückkehr zur alten, falls die neue nicht startet.
- `govulncheck` gegen bekannte Schwachstellen und zufällig verfälschte Zugangslinks.

Ein Release enthält genau die Dateien, die diese Tests bestanden haben.

Das sind eigene Tests. Eine Prüfung durch unabhängige Fachleute hat HeimVPN nicht.

## Grenzen

- **Die Tarnung ist keine Garantie.** Sie hält Filter auf, die Verkehr nur beobachten. Wer deinen Server gezielt
  untersucht, kann ihn erkennen:
  - Die IP-Adresse gehört nicht zur Tarn-Webseite.
  - Über UDP zeigt der Server ein selbst erstelltes Zertifikat. Das sieht nur, wer selbst eine Verbindung aufbaut. In
    einem strengen Netz gib im Router deshalb nur TCP 443 frei.
  - Beendet die Tarn-Webseite eine Verbindung, bleibt sie bei deinem Server offen, bis der Fremde auflegt.
  - Der HTTPS-Weg ahmt Chrome 133 nach. Er wird mit der Zeit älter als die Browser ringsum.
- **Webseiten sehen deine Heim-IP.** Dein Anbieter zuhause sieht dasselbe, als würdest du zuhause surfen.
- **Der Zugangslink ist der Schlüssel.** Wer ihn hat, kommt in dein VPN und damit in dein Heimnetz. Ist er weg:
  `sudo heimvpn server remove NAME`.
- **Doppelte Verschlüsselung gibt es nicht immer.** Seiten mit TLS 1.3 sind schon verschlüsselt. Ihre Daten reicht die
  HTTPS-Tarnung nach dem Verbindungsaufbau unverändert weiter. Lesbar sind sie unterwegs trotzdem nicht. Das gilt nur
  für Verbindungen, die dein Gerät selbst mit TLS beginnt, siehe [third_party](../third_party/README.md). Alles
  Unverschlüsselte und die Namensauflösung verschlüsselt der Tunnel selbst.
- **WSL2 und virtuelle Maschinen unter Windows** sind nicht geprüft und gehen möglicherweise an der Notsperre vorbei. Für
  Container gilt sie, unter Linux und Windows.
- **Ein Neustart löst die Notsperre.** Unter Windows heißt das *Neu starten*, denn mit „Schnellstart“ übersteht sie das
  Herunterfahren. Vor dem ersten „Verbinden“ schützt HeimVPN nichts.
- **Schadprogramme mit Administratorrechten** auf deinem Gerät können jede dieser Sperren aufheben.

## Lücke gefunden?

Bitte vertraulich melden: auf GitHub unter *Security → Report a vulnerability*. Falls es das dort nicht gibt, ein Issue
ohne Einzelheiten öffnen.
