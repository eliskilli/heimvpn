package guard

import (
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"unsafe"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

var (
	provider = wf.ProviderID{Data1: 0x6865696d, Data2: 0x7670, Data3: 0x4e01, Data4: [8]byte{0x9a, 0x51, 0x0c, 0x77, 0x31, 0xd2, 0x4b, 0x01}}
	sublayer = wf.SublayerID{Data1: 0x6865696d, Data2: 0x7670, Data3: 0x4e01, Data4: [8]byte{0x9a, 0x51, 0x0c, 0x77, 0x31, 0xd2, 0x4b, 0x02}}

	iphlpapi     = windows.NewLazySystemDLL("iphlpapi.dll")
	convertIndex = iphlpapi.NewProc("ConvertInterfaceIndexToLuid")
	initRow      = iphlpapi.NewProc("InitializeIpInterfaceEntry")
	setRow       = iphlpapi.NewProc("SetIpInterfaceEntry")
)

// change führt Änderungen in einem Schritt aus. Dynamic bleibt aus, damit die Regeln einen Absturz überleben.
func change(apply func(*wf.Session) error) error {
	session, err := wf.New(&wf.Options{Name: "HeimVPN"})
	if err != nil {
		return err
	}
	defer session.Close()
	tx, err := session.BeginTransaction()
	if err != nil {
		return err
	}
	defer tx.Abort()
	if err := apply(session); err != nil {
		return err
	}
	return tx.Commit()
}

// ruleID vergibt feste Kennungen. So lassen sich die eigenen Regeln löschen, ohne alle Regeln des Systems zu lesen:
// Darunter können welche von anderen Programmen sein, mit denen die Bibliothek nichts anfangen kann.
func ruleID(n int) wf.RuleID {
	return wf.RuleID{Data1: 0x6865696d, Data2: 0x7670, Data3: 0x4e02, Data4: [8]byte{0x9a, 0x51, 0x0c, 0x77, 0x31, 0xd2, 0x4b, byte(n)}}
}

const maxRules = 64

func clear(s *wf.Session) error {
	present := func(err error) error { // was es nicht gibt, muss nicht gelöscht werden
		const filterNotFound, providerNotFound, sublayerNotFound = syscall.Errno(0x80320003), syscall.Errno(0x80320005), syscall.Errno(0x80320007)
		if err == filterNotFound || err == providerNotFound || err == sublayerNotFound {
			return nil
		}
		return err
	}
	for n := range maxRules {
		if err := present(s.DeleteRule(ruleID(n))); err != nil {
			return err
		}
	}
	if err := present(s.DeleteSublayer(sublayer)); err != nil {
		return err
	}
	return present(s.DeleteProvider(provider))
}

// adapterID ist die Kennung des Tunnel-Adapters, sobald es ihn gibt.
func adapterID() (uint64, bool) {
	adapter, err := net.InterfaceByName(Adapter)
	if err != nil {
		return 0, false
	}
	var luid uint64
	result, _, _ := convertIndex.Call(uintptr(adapter.Index), uintptr(unsafe.Pointer(&luid)))
	return luid, result == 0
}

// stopForwarding schaltet die Weiterleitung ab, die sing-tun am Adapter einschaltet. Mit ihr schickt Windows Pakete mit
// der Adresse des Tunnels über jede passende Route hinaus, auch die von bestehenden Verbindungen. Die prüft die
// Filterplattform nicht noch einmal.
func stopForwarding(id uint64) error {
	var row windows.MibIpInterfaceRow
	initRow.Call(uintptr(unsafe.Pointer(&row))) // setzt alle Werte auf „nicht ändern“
	row.Family, row.InterfaceLuid = windows.AF_INET, id
	row.ForwardingEnabled, row.WeakHostSend = 0, 0
	if result, _, _ := setRow.Call(uintptr(unsafe.Pointer(&row))); result != 0 {
		return fmt.Errorf("Weiterleitung am Adapter bleibt an: %w", syscall.Errno(result))
	}
	return nil
}

// Lock schaltet die Sperre ein oder erneuert sie. Nach dem Anlegen des Adapters ist ein zweiter Aufruf nötig,
// weil Windows ihn erst dann kennt.
func Lock() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	app, err := wf.AppID(self)
	if err != nil {
		return err
	}
	is := func(field wf.FieldID, value any) *wf.Match {
		return &wf.Match{Field: field, Op: wf.MatchTypeEqual, Value: value}
	}
	permits := map[string][]*wf.Match{
		"HeimVPN selbst": {is(wf.FieldALEAppID, app)},
		"dieser Rechner": {{Field: wf.FieldFlags, Op: wf.MatchTypeFlagsAllSet, Value: wf.ConditionFlagIsLoopback}},
	}
	if id, ok := adapterID(); ok {
		if err := stopForwarding(id); err != nil {
			return err
		}
		// Die Absenderadresse des Tunnels reicht nicht: Mit einer passenden Route schickt Windows solche Pakete über die
		// Netzwerkkarte. Deshalb zählt, wo das Paket hinausgeht oder angekommen ist.
		permits["Tunnel hinaus"] = []*wf.Match{is(wf.FieldIPLocalInterface, id), is(wf.FieldIPNexthopInterface, id)}
		permits["Tunnel herein"] = []*wf.Match{is(wf.FieldIPLocalInterface, id), is(wf.FieldIPArrivalInterface, id)}
	}
	udp := is(wf.FieldIPProtocol, wf.IPProtoUDP)
	only4 := map[string][]*wf.Match{
		"DHCP": {udp, is(wf.FieldIPLocalPort, uint16(68)), is(wf.FieldIPRemotePort, uint16(67))},
	}
	only6 := map[string][]*wf.Match{
		"DHCPv6": {udp, is(wf.FieldIPLocalPort, uint16(546)), is(wf.FieldIPRemotePort, uint16(547))},
	}
	// Nachbarsuche von IPv6. Der ICMP-Typ steht bei Windows im Feld für den lokalen Port.
	for name, kind := range map[string]uint16{"Router-Anfrage": 133, "Router-Antwort": 134, "Nachbar-Anfrage": 135, "Nachbar-Antwort": 136} {
		only6[name] = []*wf.Match{is(wf.FieldIPProtocol, wf.IPProtoICMPV6), is(wf.FieldIPLocalPort, kind)}
	}

	return change(func(s *wf.Session) error {
		if err := clear(s); err != nil {
			return err
		}
		if err := s.AddProvider(&wf.Provider{ID: provider, Name: "HeimVPN"}); err != nil {
			return err
		}
		if err := s.AddSublayer(&wf.Sublayer{ID: sublayer, Name: "HeimVPN Notsperre", Provider: provider, Weight: 0xffff}); err != nil {
			return err
		}
		count := 0
		add := func(layer wf.LayerID, name string, weight uint64, action wf.Action, conditions []*wf.Match) error {
			if count++; count > maxRules {
				return errors.New("zu viele Regeln")
			}
			return s.AddRule(&wf.Rule{
				ID: ruleID(count - 1), Name: "HeimVPN: " + name, Provider: provider, Sublayer: sublayer,
				Layer: layer, Weight: weight, Action: action, Conditions: conditions,
			})
		}
		// Verbindungen in beide Richtungen. Sonst liefen Antworten auf Zugriffe aus dem fremden Netz am Tunnel vorbei.
		for layer, extra := range map[wf.LayerID]map[string][]*wf.Match{
			wf.LayerALEAuthConnectV4: only4, wf.LayerALEAuthRecvAcceptV4: only4,
			wf.LayerALEAuthConnectV6: only6, wf.LayerALEAuthRecvAcceptV6: only6,
		} {
			for _, group := range []map[string][]*wf.Match{permits, extra} {
				for name, conditions := range group {
					if err := add(layer, name, 10, wf.ActionPermit, conditions); err != nil {
						return err
					}
				}
			}
			if err := add(layer, "alles andere sperren", 1, wf.ActionBlock, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

// Acquire sorgt dafür, dass HeimVPN nur einmal läuft. Nach einem Absturz gibt Windows den Platz frei.
func Acquire() (release func(), err error) {
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Global\HeimVPN`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(mutex)
		return nil, ErrRunning
	} else if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(mutex) }, nil
}

func Unlock() error { return change(clear) }

func Locked() bool {
	session, err := wf.New(&wf.Options{Name: "HeimVPN"})
	if err != nil {
		return false
	}
	defer session.Close()
	layers, err := session.Sublayers(provider)
	return err == nil && len(layers) > 0
}
