package guard

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/sys/unix"
)

// „add“ und „delete“ davor machen den Austausch einer alten Sperre zu einem einzigen Schritt ohne Lücke.
var rules = fmt.Sprintf(`
add table inet heimvpn
delete table inet heimvpn
table inet heimvpn {
	chain ausgang {
		type filter hook output priority 0; policy drop;
		oifname { "lo", "%[1]s" } accept
		meta mark %[2]d accept
		ct direction reply accept
		udp sport 68 udp dport 67 accept
		udp sport 546 udp dport 547 accept
		icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept
		reject with icmpx admin-prohibited
	}
	chain weiterleitung { # Container und virtuelle Maschinen auf diesem Rechner
		type filter hook forward priority 0; policy drop;
		oifname { "lo", "%[1]s" } accept
		oifname "docker*" accept
		oifname "br-*" accept
		oifname "virbr*" accept
		ct direction reply accept
	}
}
`, Adapter, Mark)

func nft(input string, args ...string) error {
	cmd := exec.Command("nft", args...)
	cmd.Stdin = strings.NewReader(input)
	output, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("das Paket nftables fehlt, bitte installieren: sudo apt install nftables")
	} else if err != nil {
		return fmt.Errorf("nft: %w: %s", err, output)
	}
	return nil
}

// Lock schaltet die Sperre ein oder erneuert sie.
func Lock() error { return nft(rules, "-f", "-") }

func Unlock() error {
	if !Locked() {
		return nil
	}
	return nft("", "delete", "table", "inet", "heimvpn")
}

// Acquire sorgt dafür, dass HeimVPN nur einmal läuft. Nach einem Absturz gibt das Betriebssystem den Platz frei.
func Acquire() (release func(), err error) {
	file, err := os.OpenFile("/run/heimvpn.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, ErrRunning
	}
	return func() { file.Close() }, nil
}

func Locked() bool { return nft("", "list", "table", "inet", "heimvpn") == nil }
