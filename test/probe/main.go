// Klopft ohne gültigen Zugang über HTTP/3 beim Server an und zeigt, was ein Fremder zu sehen bekommt.
// Aufruf: probe https://ADRESSE/ [KENNWORT]. Mit Kennwort versucht es die Anmeldung des Tunnels.
package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/sagernet/quic-go/http3"
)

func main() {
	// Das Zertifikat ist absichtlich egal: Ein Angreifer prüft es auch nicht.
	client := http.Client{Timeout: 5 * time.Second, Transport: &http3.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: "www.tarnung.test"}}}
	request, err := http.NewRequest("GET", os.Args[1], nil)
	if err == nil && len(os.Args) > 2 {
		request, err = http.NewRequest("POST", os.Args[1]+"auth", nil)
		request.Host = "hysteria"
		request.Header.Set("Hysteria-Auth", os.Args[2])
		request.Header.Set("Hysteria-CC-RX", "0")
	}
	if err != nil {
		panic(err)
	}
	reply, err := client.Do(request)
	if err != nil {
		fmt.Println("Fehler:", err)
		os.Exit(1)
	}
	defer reply.Body.Close()
	body, _ := io.ReadAll(reply.Body)
	fmt.Printf("%d %s\n", reply.StatusCode, body)
}
