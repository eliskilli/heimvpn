// Testserver: spielt „das Internet“ (Port 80, änderbar mit -http) und die Tarn-Webseite (Port 443), oder mit -plain einen Heimdienst.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"time"
)

// serveDNS beantwortet jede Frage mit derselben Adresse, wie der DNS-Server eines fremden WLANs.
func serveDNS(answer net.IP, only4 bool) {
	socket, err := net.ListenPacket("udp", ":53")
	if err != nil {
		panic(err)
	}
	query := make([]byte, 1500)
	for {
		n, from, err := socket.ReadFrom(query)
		if err != nil || n < 17 {
			continue
		}
		end := 12
		for end < n && query[end] != 0 {
			end += int(query[end]) + 1
		}
		if end += 5; end > n {
			continue
		}
		if only4 && query[end-3] == 28 {
			continue // wie manche Router: Fragen nach IPv6 bleiben ohne Antwort
		}
		reply := append([]byte{query[0], query[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}, query[12:end]...)
		if query[end-3] == 1 { // Frage nach IPv4
			reply[7] = 1
			reply = append(append(reply, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 5, 0, 4), answer.To4()...)
		}
		socket.WriteTo(reply, from)
	}
}

func main() {
	dns := flag.String("dns", "", "nur DNS: jede Frage mit dieser Adresse beantworten")
	only4 := flag.Bool("nur4", false, "mit -dns: Fragen nach IPv6 nicht beantworten")
	plain := flag.String("plain", "", "nur diesen Dienst anbieten")
	text := flag.String("text", "", "Antwort des Dienstes")
	address := flag.String("http", ":80", "Adresse für „das Internet“")
	certFile := flag.String("cert", "", "Zertifikat der Tarn-Webseite hier ablegen")
	flag.Parse()
	if *dns != "" {
		serveDNS(net.ParseIP(*dns), *only4)
	}
	if *plain != "" {
		panic(http.ListenAndServe(*plain, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, *text) })))
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"www.tarnung.test"}, NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if *certFile != "" {
		if err := os.WriteFile(*certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
			panic(err)
		}
	}
	site := &http.Server{
		Addr:      ":443",
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}},
		Handler:   http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "echte Webseite") }),
	}
	go func() { panic(site.ListenAndServeTLS("", "")) }()
	http.HandleFunc("/ip", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		fmt.Fprint(w, host)
	})
	http.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Query().Get("text")) })
	// Antwortet unverschlüsselt, tut aber so, als käme ein TLS-1.3-Gruß. Danach bleibt die Verbindung offen.
	http.HandleFunc("/tls13", func(w http.ResponseWriter, _ *http.Request) {
		body := append([]byte{3, 3}, make([]byte, 32)...)
		body = append(append(body, 32), make([]byte, 32)...)
		body = append(body, 0x13, 0x01, 0, 0, 6, 0, 0x2b, 0, 2, 3, 4)
		hello := append([]byte{22, 3, 3, 0, byte(len(body) + 4), 2, 0, 0, byte(len(body))}, body...)
		data := append([]byte{23, 3, 3, 0, 32}, make([]byte, 32)...)
		w.Header().Set("Content-Length", fmt.Sprint(len(hello)+len(data)))
		for _, part := range [][]byte{hello, data} {
			w.(http.Flusher).Flush()
			time.Sleep(300 * time.Millisecond) // damit jeder Teil einzeln ankommt
			w.Write(part)
		}
	})
	http.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		block := make([]byte, 1<<20)
		rand.Read(block)
		for range 30 {
			w.Write(block)
		}
	})
	panic(http.ListenAndServe(*address, nil))
}
