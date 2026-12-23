// Package guard ist die Notsperre: Regeln in der Firewall des Betriebssystems, die nur noch HeimVPN selbst und den
// Verkehr im Tunnel durchlassen.
//
// Die Regeln gehören dem Betriebssystem, nicht dem Programm. Deshalb wirken sie auch, wenn HeimVPN abstürzt, und auch
// gegen Routen, die ein fremdes WLAN am Tunnel vorbei legt. Nach einem Neustart des Rechners sind sie weg.
package guard

const (
	// Adapter ist der Name des virtuellen Netzwerkadapters.
	Adapter = "heimvpn"
	// Mark kennzeichnet unter Linux die Verbindungen von HeimVPN selbst.
	Mark = 0x48564e
)
