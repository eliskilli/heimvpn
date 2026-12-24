package server

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReplaceFileIgnoresUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	path := filepath.Join(t.TempDir(), "heimvpn")
	if err := replaceFile(path, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o755 {
		t.Fatalf("der Dienst kann das Programm nicht starten: %v", info.Mode().Perm())
	}
}
