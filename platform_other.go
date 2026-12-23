//go:build !windows

package main

import (
	"os"
	"os/exec"
	"runtime"
)

const elevateHint = "bitte mit sudo starten"

func elevated() bool { return os.Geteuid() == 0 }

// openBrowser öffnet nur auf dem Mac von selbst. Unter Linux soll kein Browser als root laufen.
func openBrowser(url string) {
	if runtime.GOOS == "darwin" {
		exec.Command("open", url).Start()
	}
}
