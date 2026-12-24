# HeimVPN – Entwurf

**Zweck:** Aus einem fremden Netz, das VPNs erkennt und drosselt (ProtonVPN ist dort betroffen),
mit voller Bandbreite über den eigenen Server zuhause ins Internet und ins Heimnetz.

**Ziele**
- Der Verkehr ist von normalem Web-Verkehr kaum zu unterscheiden.
- Der schnellste Weg wird nach *Durchsatz* gewählt. Eine Drosselung sieht man am Ping nicht.
- Bricht ein Weg ein, wechselt der Client selbst. Dabei geht nichts am Tunnel vorbei.
- Einrichtung mit einem Befehl auf dem Server und einem Link auf dem Client.

**Nicht-Ziele:** Anonymität gegenüber Webseiten, eigene Kryptografie, IPv6 im Tunnel.

## Wege, die zur Wahl standen
1. **Eigenes Protokoll mit eigener Tarnung.** Verworfen: unsicher, und ein unbekanntes Muster fällt selbst auf.
2. **WireGuard/AmneziaWG.** Verworfen: WireGuard wird erkannt. AmneziaWG sieht nach Rauschen aus, läuft nur
   über UDP und wird von Netzen gebremst, die Unbekanntes drosseln.
3. **Eigenes Programm um die sing-box-Bibliothek (gewählt).** Geprüfte Kryptografie, zwei Tarnungen.
   Eigener Teil: Einrichtung, Messung, Auswahl, Überwachung, Oberfläche.

## Aufbau
Eine Programmdatei für Server und Client.

| Weg | Technik | Sieht aus wie |
|---|---|---|
| `https` | VLESS + REALITY + Vision, TCP 443 | Chrome besucht eine bekannte Webseite, Längen aufgepolstert |
| `http3` | Hysteria2, UDP 443 | Chrome spricht HTTP/3 |

- **Server:** beide Eingänge auf 443. `10.255.77.1` steht im Tunnel immer für den Server:
  Port 53 = DNS des Heimnetzes, Port 7 = Messpunkt, alles andere = LAN-Adresse des Servers.
  Loopback-Dienste des Servers sind gesperrt.
- **Client:** virtueller Netzwerkadapter fängt allen Verkehr ab. Ein Umschalter leitet ihn auf den aktiven Weg.
- **Notsperre:** `internal/guard` legt Regeln in der Firewall des Betriebssystems ab (Windows-Filterplattform, nftables).
  Durch dürfen nur HeimVPN selbst, der Tunnel, der eigene Rechner und DHCP. Unter Windows gilt das in beide Richtungen. Sie wird vor dem Verbinden gesetzt und erst
  nach dem Trennen entfernt. Ein Neustart des Rechners löst sie.
- **Oberfläche:** eine lokale Webseite auf 127.0.0.1 unter einer zufälligen Adresse. Windows zeigt sie mit WebView2 im
  eigenen Fenster.
- **Messung:** erst alle Wege anpingen, dann nacheinander je Weg höchstens 3 s / 25 MB laden (4 Verbindungen).
- **Überwachung:** alle 5 s ein Ping. Nach 2 Fehlern wird neu gewählt, der Wechsel dauert höchstens etwa 15 s. Alle 10 min eine kleine Messung;
  zweimal unter 40 % des Startwerts → neu messen, Wechsel nur bei mindestens 1,3-fachem Tempo.
