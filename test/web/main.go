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

func main() {
	plain := flag.String("plain", "", "nur diesen Dienst anbieten")
	text := flag.String("text", "", "Antwort des Dienstes")
	address := flag.String("http", ":80", "Adresse für „das Internet“")
	certFile := flag.String("cert", "", "Zertifikat der Tarn-Webseite hier ablegen")
	flag.Parse()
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
	http.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		block := make([]byte, 1<<20)
		rand.Read(block)
		for range 30 {
			w.Write(block)
		}
	})
	panic(http.ListenAndServe(*address, nil))
}
