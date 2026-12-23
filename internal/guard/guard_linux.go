package guard

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// „add“ und „delete“ davor machen den Austausch einer alten Sperre zu einem einzigen Schritt ohne Lücke.
var rules = fmt.Sprintf(`
add table inet heimvpn
delete table inet heimvpn
table inet heimvpn {
	chain ausgang {
		type filter hook output priority 0; policy drop;
		oifname { "lo", "%s" } accept
		meta mark %d accept
		ct direction reply accept
		udp sport 68 udp dport 67 accept
		udp sport 546 udp dport 547 accept
		icmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept
		reject with icmpx admin-prohibited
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

func Locked() bool { return nft("", "list", "table", "inet", "heimvpn") == nil }
