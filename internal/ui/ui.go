// Package ui ist die Bedienoberfläche: eine lokale Webseite, die nur dieser Rechner öffnen kann.
package ui

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"sync"
	"time"

	"heimvpn/internal/client"
	"heimvpn/internal/guard"
	"heimvpn/internal/profile"
)

//go:embed index.html
var page []byte

type session interface {
	Status() client.Status
	Remeasure()
	Close() error
}

type App struct {
	path    string // Speicherort des Profils
	connect func(*profile.Profile) (session, error)
	unlock  func() error
	locked  func() bool

	mu      sync.Mutex
	blocked bool // Notsperre ist ohne Verbindung aktiv
	profile *profile.Profile
	session session
	lastErr string
}

func New(path string) (*App, error) {
	a := &App{
		path: path, unlock: guard.Unlock, locked: guard.Locked,
		connect: func(p *profile.Profile) (session, error) { return client.Connect(p) },
	}
	p, err := profile.Load(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.lastErr = "Der gespeicherte Zugang ist nicht lesbar: " + err.Error()
	}
	a.profile, a.blocked = p, a.locked()
	return a, nil
}

// Handler legt alles unter ein zufälliges Verzeichnis. Fremde Webseiten im Browser können es nicht erraten.
func (a *App) Handler(token string) http.Handler {
	mux := http.NewServeMux()
	base := "/" + token
	mux.HandleFunc("GET "+base+"/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})
	mux.HandleFunc("GET "+base+"/status", func(w http.ResponseWriter, _ *http.Request) { a.writeStatus(w) })
	post := func(name string, action func(*http.Request) error) {
		mux.HandleFunc("POST "+base+"/"+name, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			func() {
				a.mu.Lock()
				defer a.mu.Unlock() // auch nach einem Programmfehler, sonst hängt die Oberfläche
				a.lastErr = ""
				if err := action(r); err != nil {
					a.lastErr = err.Error()
				}
			}()
			a.writeStatus(w)
		})
	}
	post("profile", func(r *http.Request) error {
		p, err := profile.Parse(r.PostFormValue("link"))
		if err != nil {
			return err
		}
		if err := p.Save(a.path); err != nil {
			return err
		}
		a.profile = p
		return a.stop()
	})
	post("connect", func(*http.Request) error {
		if a.session != nil {
			return nil
		}
		if a.profile == nil {
			return errors.New("es ist noch kein Zugang hinterlegt")
		}
		s, err := a.connect(a.profile)
		if err != nil {
			a.blocked = a.locked()
			return err
		}
		a.session, a.blocked = s, false
		return nil
	})
	post("disconnect", func(*http.Request) error { return a.stop() })
	post("unlock", func(*http.Request) error {
		if a.session != nil {
			return errors.New("erst trennen, dann freigeben")
		}
		err := a.unlock()
		a.blocked = err != nil
		return err
	})
	post("dismiss", func(*http.Request) error { return nil }) // blendet die letzte Fehlermeldung aus
	post("measure", func(*http.Request) error {
		if a.session != nil {
			a.session.Remeasure()
		}
		return nil
	})
	return onlyLocal(mux)
}

// onlyLocal weist Anfragen ab, die eine fremde Webseite im Browser über einen eigenen Namen hierher lenkt.
func onlyLocal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		origin := r.Header.Get("Origin")
		if host != "127.0.0.1" || (origin != "" && origin != "http://"+r.Host) {
			http.Error(w, "nicht erlaubt", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (a *App) stop() error {
	if a.session == nil {
		return nil
	}
	err := a.session.Close()
	a.session, a.blocked = nil, err != nil
	return err
}

func (a *App) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stop()
}

func (a *App) writeStatus(w http.ResponseWriter) {
	a.mu.Lock()
	reply := struct {
		client.Status
		Name  string `json:"name"`
		Host  string `json:"host"`
		Cover string `json:"cover"` // Webseite, als die sich der Server tarnt
	}{Status: client.Status{State: client.Disconnected}}
	if a.session != nil {
		reply.Status = a.session.Status()
	} else if a.blocked {
		reply.State = client.Blocked
	}
	if a.profile != nil {
		reply.Name, reply.Host, reply.Cover = a.profile.Name, a.profile.Host, a.profile.SNI
	}
	reply.Error = a.lastErr
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(reply)
}

// Serve startet die Oberfläche und liefert ihre Adresse.
func (a *App) Serve() (url string, stop func(), err error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	token := rand.Text()
	server := &http.Server{Handler: a.Handler(token), ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	return "http://" + listener.Addr().String() + "/" + token + "/", func() { server.Close() }, nil
}
