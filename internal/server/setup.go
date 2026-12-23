package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
		return fmt.Errorf("der Server ist schon eingerichtet (%s). Weitere Geräte: sudo heimvpn server add NAME, neue Version: server update", o.StatePath)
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

// install bringt Programm und Dienst auf den Stand dieses Programms und startet ihn.
func install(statePath string) error {
	statePath, err := filepath.Abs(statePath)
	if err != nil {
		return err
	}
	if err := installBinary(); err != nil {
		return fmt.Errorf("das Programm konnte nicht nach %s kopiert werden: %w", binaryPath, err)
	}
	if err := os.WriteFile(unitPath, fmt.Appendf(nil, unit, statePath), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(sysctlPath, []byte(sysctl), 0o644); err != nil {
		return err
	}
	if output, err := exec.Command("sysctl", "-q", "-p", sysctlPath).CombinedOutput(); err != nil {
		log.Printf("Hinweis: Netzwerkpuffer bleiben klein, HTTP/3 kann langsamer sein: %s", output) // z. B. in Containern
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unitName}, {"restart", unitName}} {
		if output, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), output)
		}
	}
	return nil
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

func portFree(port uint16) error {
	address := fmt.Sprintf(":%d", port)
	hint := "Port %d (%s) ist auf diesem Rechner schon belegt, z. B. durch einen Webserver. " +
		"Mit --listen 8443 einen anderen Port wählen und im Router %d auf 8443 weiterleiten"
	tcp, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf(hint, port, "TCP", port)
	}
	tcp.Close()
	udp, err := net.ListenPacket("udp", address)
	if err != nil {
		return fmt.Errorf(hint, port, "UDP", port)
	}
	udp.Close()
	return nil
}

// installBinary kopiert das laufende Programm. Erst daneben, dann tauschen: Eine laufende Datei lässt sich nicht überschreiben.
func installBinary() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil || self == binaryPath {
		return err
	}
	raw, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	if err := os.WriteFile(binaryPath+".neu", raw, 0o755); err != nil {
		return err
	}
	return os.Rename(binaryPath+".neu", binaryPath)
}

func PrintAccess(out io.Writer, s *State, device string) error {
	p, err := s.Profile(device)
	if err != nil {
		return err
	}
	links := p.AppLinks()
	fmt.Fprintf(out, "\nZugang für %q. Der Link ist wie ein Passwort, also nicht öffentlich teilen:\n\n%s\n\n"+
		"Für Handy-Apps wie sing-box oder Hiddify:\n\n%s\n\n%s\n", device, p.Link(), links[0], links[1])
	return nil
}

// Restart übernimmt Änderungen in den laufenden Dienst, falls es ihn gibt.
func Restart() error {
	if _, err := os.Stat(unitPath); err != nil {
		return nil
	}
	if output, err := exec.Command("systemctl", "restart", unitName).CombinedOutput(); err != nil {
		return fmt.Errorf("Dienst konnte nicht neu gestartet werden: %s", output)
	}
	return nil
}
