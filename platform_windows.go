package main

import (
	"os/exec"

	"golang.org/x/sys/windows"
)

const elevateHint = "bitte mit Rechtsklick „Als Administrator ausführen“ starten"

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// openBrowser geht über explorer.exe, damit der Browser ohne Administratorrechte startet.
func openBrowser(url string) { exec.Command("explorer.exe", url).Start() }
