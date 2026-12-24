package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	binaryPath = "/usr/local/bin/heimvpn"
	unitName   = "heimvpn.service"
	unitPath   = "/etc/systemd/system/" + unitName
	sysctlPath = "/etc/sysctl.d/90-heimvpn.conf"
)

// Der Dienst ist aus dem Internet erreichbar und bekommt deshalb nur das Nötigste: einen eigenen Benutzer ohne Rechte,
// den Port 443 und Lesezugriff auf seine Server-Datei, die systemd ihm übergibt.
const unit = `[Unit]
Description=HeimVPN Server
Wants=network-online.target
After=network-online.target

[Service]
LoadCredential=server.json:%s
ExecStart=` + binaryPath + ` server run -state ${CREDENTIALS_DIRECTORY}/server.json
Restart=always
RestartSec=3
LimitNOFILE=65536
DynamicUser=yes
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
UMask=0077
LockPersonality=yes
MemoryDenyWriteExecute=yes
PrivateDevices=yes
PrivateTmp=yes
ProtectClock=yes
ProtectControlGroups=yes
ProtectHome=yes
ProtectHostname=yes
ProtectKernelLogs=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectProc=invisible
ProtectSystem=strict
RemoveIPC=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
SystemCallArchitectures=native
SystemCallErrorNumber=EPERM
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources

[Install]
WantedBy=multi-user.target
`

// Größere Puffer für den HTTP/3-Weg. Der Dienst selbst darf sie ohne Root-Rechte nicht anfordern.
const sysctl = "net.core.rmem_max = 7500000\nnet.core.wmem_max = 7500000\n"

type SetupOptions struct {
	StatePath  string
	Host, SNI  string
	Device     string
	PublicPort uint16
	ListenPort uint16
	SkipCheck  bool
	NoService  bool // nur die Server-Datei anlegen, für Docker oder Systeme ohne systemd
}

// Setup richtet den Server ein, startet ihn als Dienst und gibt den Link für das erste Gerät aus.
func Setup(ctx context.Context, o SetupOptions, out io.Writer) error {
	if os.Geteuid() != 0 && !o.NoService {
		return errors.New("bitte mit sudo starten")
	}
	if _, err := exec.LookPath("systemctl"); err != nil && !o.NoService {
		return errors.New("systemd fehlt. Mit --no-service wird nur die Server-Datei angelegt, gestartet wird dann mit: heimvpn server run")
	}
	if _, err := os.Stat(o.StatePath); err == nil {
		return fmt.Errorf("der Server ist schon eingerichtet.\n\n"+
			"Link noch einmal zeigen:  sudo heimvpn server link NAME\n"+
			"Weiteres Gerät:           sudo heimvpn server add NAME\n"+
			"Neue Version:             server update\n\n"+
			"Ganz neu anfangen, alle bisherigen Links werden ungültig:\n"+
			"  sudo systemctl stop heimvpn && sudo rm %s\nDanach server setup noch einmal starten", o.StatePath)
	}
	state, err := NewState(o.Host, o.SNI, o.PublicPort, o.ListenPort)
	if err != nil {
		return err
	}
	if err := state.AddClient(o.Device); err != nil {
		return err
	}
	if err := portFree(o.ListenPort); err != nil {
		return err
	}
	if !o.SkipCheck {
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := CheckDisguise(checkCtx, net.JoinHostPort(o.SNI, "443"), o.SNI, nil); err != nil {
			return fmt.Errorf("%w. Bitte mit --sni eine andere Webseite wählen", err)
		}
		if !OffersHTTP3(checkCtx, http.DefaultClient, "https://"+o.SNI) {
			fmt.Fprintf(out, "\nHinweis: %s kündigt kein HTTP/3 an. In einem strengen Netz fällt der HTTP/3-Weg dann eher auf. "+
				"Wähle mit --sni eine andere Webseite oder gib im Router nur TCP frei.\n", o.SNI)
		}
	}
	if onlyLocal(o.Host) {
		fmt.Fprintf(out, "\nAchtung: %s gilt nur bei dir zuhause. Unterwegs brauchst du deinen DynDNS-Namen, zum Beispiel von MyFRITZ!, "+
			"oder deine öffentliche IP.\n", o.Host)
	}
	if o.NoService {
		if err := state.Save(o.StatePath); err != nil {
			return err
		}
		return PrintAccess(out, state, o.Device)
	}
	lan, err := lanAddress()
	if err != nil {
		return err
	}
	if err := state.Save(o.StatePath); err != nil {
		return err
	}
	if err := install(o.StatePath); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nDer Server läuft und startet nach einem Neustart von selbst.\n\n"+
		"Jetzt im Router zwei Portfreigaben anlegen:\n"+
		"  TCP %[1]d  ->  %[2]s Port %[3]d\n"+
		"  UDP %[1]d  ->  %[2]s Port %[3]d\n", o.PublicPort, lan, o.ListenPort)
	if status, err := exec.Command("ufw", "status").Output(); err == nil && strings.Contains(string(status), "Status: active") {
		fmt.Fprintf(out, "\nAuf diesem Rechner ist die Firewall ufw aktiv. Bitte zusätzlich ausführen:\n  sudo ufw allow %d\n", o.ListenPort)
	}
	return PrintAccess(out, state, o.Device)
}

// install bringt Programm und Dienst auf den Stand dieses Programms und startet ihn. Läuft er danach nicht, kommt der
// vorherige Stand zurück.
func install(statePath string) error {
	statePath, err := filepath.Abs(statePath)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	program, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	files := []struct {
		path    string
		content []byte
		mode    os.FileMode
	}{
		{binaryPath, program, 0o755}, // der Dienst läuft als eigener Benutzer und muss es starten dürfen
		{unitPath, fmt.Appendf(nil, unit, strings.ReplaceAll(statePath, "%", "%%")), 0o644},
		{sysctlPath, []byte(sysctl), 0o644},
	}
	before := map[string][]byte{}
	for _, f := range files {
		if old, err := os.ReadFile(f.path); err == nil {
			before[f.path] = old
		}
		if err := replaceFile(f.path, f.content, f.mode); err != nil {
			return fmt.Errorf("%s konnte nicht geschrieben werden: %w", f.path, err)
		}
	}
	if output, err := exec.Command("sysctl", "-q", "-p", sysctlPath).CombinedOutput(); err != nil {
		log.Printf("Hinweis: Netzwerkpuffer bleiben klein, HTTP/3 kann langsamer sein: %s", output) // z. B. in Containern
	}
	err = startService()
	if err == nil || before[binaryPath] == nil || before[unitPath] == nil {
		return err
	}
	for _, f := range files[:2] {
		err = errors.Join(err, replaceFile(f.path, before[f.path], f.mode))
	}
	if back := startService(); back != nil {
		return errors.Join(err, back)
	}
	return fmt.Errorf("%w\nDie vorherige Version läuft wieder", err)
}

func startService() error {
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unitName}} {
		if output, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), output)
		}
	}
	return Restart()
}

// Update ersetzt Programm und Dienst. Geräte und Schlüssel bleiben.
func Update(statePath string) error {
	if os.Geteuid() != 0 {
		return errors.New("bitte mit sudo starten")
	}
	if _, err := LoadState(statePath); err != nil {
		return err
	}
	return install(statePath)
}

// onlyLocal erkennt Adressen, die aus dem Internet nicht erreichbar sind, auch die von Anbietern mit CGNAT.
func onlyLocal(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip))
}

func portFree(port uint16) error {
	explain := func(protocol string, err error) error {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("Port %d (%s) ist auf diesem Rechner schon belegt, z. B. durch einen Webserver. "+
				"Mit --listen 8443 einen anderen Port wählen und im Router %d auf 8443 weiterleiten", port, protocol, port)
		}
		return fmt.Errorf("Port %d (%s) lässt sich nicht öffnen: %w", port, protocol, err)
	}
	address := fmt.Sprintf(":%d", port)
	tcp, err := net.Listen("tcp", address)
	if err != nil {
		return explain("TCP", err)
	}
	tcp.Close()
	udp, err := net.ListenPacket("udp", address)
	if err != nil {
		return explain("UDP", err)
	}
	udp.Close()
	return nil
}

func PrintAccess(out io.Writer, s *State, device string) error {
	p, err := s.Profile(device)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nZugang für %q. Der Link ist wie ein Passwort, also nicht öffentlich teilen:\n\n%s\n\n"+
		"Für Handy-Apps wie sing-box oder Hiddify, nur der HTTPS-Weg:\n\n%s\n", device, p.Link(), p.AppLink())
	return nil
}

// ErrNoService heißt: Hier läuft kein systemd-Dienst, Änderungen gelten erst nach einem Neustart von „server run“.
var ErrNoService = errors.New("kein Dienst eingerichtet")

// Restart übernimmt Änderungen in den laufenden Dienst und trennt dabei alle Geräte. systemctl meldet nur, dass der
// Dienst gestartet wurde. Ob er auch läuft, zeigt sich erst kurz danach.
func Restart() error {
	if _, err := os.Stat(unitPath); err != nil {
		return ErrNoService
	}
	if output, err := exec.Command("systemctl", "restart", unitName).CombinedOutput(); err != nil {
		return fmt.Errorf("der Dienst konnte nicht neu gestartet werden: %s", output)
	}
	before := serviceStarts()
	time.Sleep(2500 * time.Millisecond)
	if exec.Command("systemctl", "is-active", "--quiet", unitName).Run() != nil || serviceStarts() != before {
		reason, _ := exec.Command("journalctl", "-u", unitName, "-n", "5", "--no-pager", "-o", "cat").Output()
		return fmt.Errorf("der Dienst startet nicht. Letzte Meldungen:\n%s", reason)
	}
	return nil
}

// serviceStarts ändert sich, wenn systemd den Dienst nach einem Absturz von selbst neu startet.
func serviceStarts() string {
	pid, _ := exec.Command("systemctl", "show", "-p", "MainPID", "--value", unitName).Output()
	return string(pid)
}
