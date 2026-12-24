// HeimVPN leitet den Internetverkehr getarnt über den eigenen Server zuhause.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"heimvpn/internal/client"
	"heimvpn/internal/engine"
	"heimvpn/internal/guard"
	"heimvpn/internal/profile"
	"heimvpn/internal/server"
	"heimvpn/internal/ui"
)

const help = `HeimVPN

Auf dem Gerät unterwegs:
  heimvpn                       Oberfläche öffnen
  heimvpn connect [LINK]        verbinden ohne Oberfläche, fragt beim ersten Mal nach dem Link
  heimvpn test [LINK]           nur messen, ändert nichts am System
  heimvpn unlock                Internet nach einem Absturz ohne VPN freigeben

Auf dem Server zuhause:
  sudo heimvpn server setup     einrichten (fragt nach allem Nötigen)
  sudo heimvpn server add NAME      Gerät hinzufügen
  sudo heimvpn server link NAME     Link erneut anzeigen
  sudo heimvpn server remove NAME   Gerät sperren
  sudo heimvpn server list          Geräte anzeigen
  sudo ./heimvpn-NEU server update  auf eine neue Version wechseln, Geräte bleiben
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		report(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return openUI(ctx)
	}
	switch args[0] {
	case "connect":
		return connect(ctx, args[1:])
	case "test":
		return test(ctx, args[1:])
	case "unlock":
		release, err := begin()
		if err != nil {
			return err
		}
		defer release()
		if err := guard.Unlock(); err != nil {
			return err
		}
		fmt.Println("Das Internet ist wieder frei, ohne VPN.")
		return nil
	case "server":
		return serverCommand(ctx, args[1:])
	case "help", "-h", "--help":
		fmt.Print(help)
		return nil
	}
	return fmt.Errorf("unbekannter Befehl %q\n\n%s", args[0], help)
}

// begin prüft alles, was vor Änderungen am System gelten muss.
func begin() (release func(), err error) {
	if !elevated() {
		return nil, errors.New(elevateHint)
	}
	return guard.Acquire()
}

func openUI(ctx context.Context) (err error) {
	release, err := begin()
	if err != nil {
		if errors.Is(err, guard.ErrRunning) && focusWindow() {
			return nil
		}
		return err
	}
	defer release()
	detachConsole() // erst jetzt, sonst leert ein zweiter Start das Protokoll des laufenden
	path, err := profile.Path()
	if err != nil {
		return err
	}
	app, err := ui.New(path)
	if err != nil {
		return err
	}
	url, stop, err := app.Serve()
	if err != nil {
		return err
	}
	defer stop()
	defer func() { err = errors.Join(err, app.Close()) }()
	if showWindow(url, app.Close) {
		return nil
	}
	fmt.Printf("HeimVPN läuft. Dieses Fenster offen lassen, Schließen trennt die Verbindung.\n\nOberfläche: %s\n\n", url)
	openBrowser(url)
	<-ctx.Done()
	return nil
}

// access nimmt den Link vom Aufruf oder das gespeicherte Profil.
func access(args []string) (*profile.Profile, error) {
	if len(args) == 0 {
		path, err := profile.Path()
		if err != nil {
			return nil, err
		}
		p, err := profile.Load(path)
		if errors.Is(err, os.ErrNotExist) {
			// Abfragen statt als Parameter: Die Parameter eines Programms sieht jeder Nutzer des Rechners.
			link, err := ask(bufio.NewReader(os.Stdin), "Zugangslink deines Servers (heimvpn://…) einfügen:", "")
			if err != nil {
				return nil, err
			}
			return profile.Parse(link)
		}
		return p, err
	}
	return profile.Parse(strings.Join(args, ""))
}

func label(path string) string {
	if path == engine.PathHTTP3 {
		return "HTTP/3-Tarnung (UDP)"
	}
	return "HTTPS-Tarnung (TCP)"
}

func test(ctx context.Context, args []string) error {
	p, err := access(args)
	if err != nil {
		return err
	}
	fmt.Printf("Messe die Wege zu %s ...\n\n", p.Host)
	results, err := client.Test(ctx, p)
	if err != nil {
		return err
	}
	working := false
	for _, r := range results {
		if r.OK {
			working = true
			fmt.Printf("  %-22s %6.1f Mbit/s, Ping %d ms\n", label(r.Path), r.Mbit, r.Ping)
		} else {
			fmt.Printf("  %-22s geht nicht: %s\n", label(r.Path), r.Error)
		}
	}
	if !working {
		return errors.New("kein Weg zum Server funktioniert")
	}
	return nil
}

func connect(ctx context.Context, args []string) (err error) {
	release, err := begin()
	if err != nil {
		return err
	}
	defer release()
	p, err := access(args)
	if err != nil {
		return err
	}
	path, err := profile.Path()
	if err != nil {
		return err
	}
	if err := p.Save(path); err != nil { // beim nächsten Mal geht es ohne Link
		return err
	}
	session, err := client.Connect(p)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, session.Close()) }()
	fmt.Println("Verbinde. Mit Strg+C trennen.")
	shown := ""
	for {
		s := session.Status()
		line := string(s.State)
		if s.Active != "" {
			line += " über " + label(s.Active)
		}
		if line != shown {
			fmt.Println(time.Now().Format("15:04:05"), line)
			shown = line
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func serverCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("Befehl fehlt\n\n" + help)
	}
	flags := flag.NewFlagSet("server "+args[0], flag.ContinueOnError)
	statePath := flags.String("state", server.DefaultStatePath, "Server-Datei")
	if args[0] == "setup" {
		return setup(ctx, flags, statePath, args[1:])
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	state, err := server.LoadState(*statePath)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("der Server ist noch nicht eingerichtet: sudo heimvpn server setup")
	} else if errors.Is(err, os.ErrPermission) {
		return errors.New("bitte mit sudo starten")
	} else if err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return fmt.Errorf("zu viele Angaben: %s. Namen mit Leerzeichen in Anführungszeichen setzen, Schalter wie -state vor den Namen", strings.Join(flags.Args(), " "))
	}
	name := flags.Arg(0)
	switch args[0] {
	case "run":
		return state.Run(ctx)
	case "list":
		for _, c := range state.Clients {
			fmt.Println(c.Name)
		}
		return nil
	case "update":
		if err := server.Update(*statePath); err != nil {
			return err
		}
		fmt.Println("Der Server läuft jetzt mit dieser Version.")
		return nil
	case "link":
		return server.PrintAccess(os.Stdout, state, name)
	case "add":
		if err := state.AddClient(name); err != nil {
			return err
		}
	case "remove":
		if err := state.RemoveClient(name); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unbekannter Befehl %q\n\n%s", args[0], help)
	}
	if err := state.Save(*statePath); err != nil {
		return err
	}
	restarted := server.Restart()
	if restarted != nil && !errors.Is(restarted, server.ErrNoService) {
		return restarted
	}
	if args[0] == "add" {
		if err := server.PrintAccess(os.Stdout, state, name); err != nil {
			return err
		}
	}
	if restarted != nil {
		fmt.Println("Gespeichert. Es gilt erst, wenn du „heimvpn server run“ neu startest.")
	} else if args[0] == "remove" {
		fmt.Printf("%q ist gesperrt.\n", name)
	}
	return nil
}

func setup(ctx context.Context, flags *flag.FlagSet, statePath *string, args []string) error {
	host := flags.String("host", "", "Adresse des Servers im Internet (DynDNS-Name oder feste IP)")
	sni := flags.String("sni", "", "Webseite, als die sich der Server tarnt")
	device := flags.String("device", "", "Name des ersten Geräts")
	public := flags.Uint("port", 443, "Port am Router")
	listen := flags.Uint("listen", 443, "Port auf diesem Rechner")
	skip := flags.Bool("skip-check", false, "Tarn-Webseite nicht prüfen")
	noService := flags.Bool("no-service", false, "nur die Server-Datei anlegen, ohne systemd")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *public > 65535 || *listen > 65535 {
		return errors.New("Ports gehen nur bis 65535")
	}
	in := bufio.NewReader(os.Stdin)
	for _, q := range []struct {
		value              *string
		question, fallback string
	}{
		{host, "Unter welcher Adresse ist dein Heimnetz im Internet erreichbar? (DynDNS-Name oder feste IP)", ""},
		{sni, "Als welche Webseite soll sich der Server tarnen?", "www.microsoft.com"},
		{device, "Name des ersten Geräts?", "laptop"},
	} {
		if *q.value != "" {
			continue
		}
		answer, err := ask(in, q.question, q.fallback)
		if err != nil {
			return err
		}
		*q.value = answer
	}
	return server.Setup(ctx, server.SetupOptions{
		StatePath: *statePath, Host: *host, SNI: *sni, Device: *device,
		PublicPort: uint16(*public), ListenPort: uint16(*listen), SkipCheck: *skip, NoService: *noService,
	}, os.Stdout)
}

func ask(in *bufio.Reader, question, fallback string) (string, error) {
	fmt.Println(question)
	if fallback != "" {
		fmt.Printf("  Enter für %s", fallback)
	}
	fmt.Print("\n> ")
	line, err := in.ReadString('\n')
	if line = strings.TrimSpace(line); line != "" {
		return line, nil
	}
	if err != nil && err != io.EOF {
		return "", err
	}
	if fallback == "" {
		return "", errors.New("ohne diese Angabe geht es nicht")
	}
	return fallback, nil
}
