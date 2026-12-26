package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	elevateHint = "bitte mit Rechtsklick „Als Administrator ausführen“ starten"
	windowTitle = "HeimVPN"
	windowClass = "webview" // legt go-webview2 fest
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	// Ohne Konsole landen Meldungen in einem Hinweisfenster und im Protokoll.
	detached  bool
	oldOutput = []*os.File{os.Stdout, os.Stderr} // bleiben gemerkt, sonst schließt Go später ihre neu vergebenen Nummern
)

// Bibliotheken kommen nur aus dem Windows-Ordner. Sonst liefe eine untergeschobene DLL aus dem Download-Ordner mit
// Administratorrechten mit.
func init() { windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32) }

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// openBrowser geht über explorer.exe, damit der Browser ohne Administratorrechte startet.
func openBrowser(url string) { exec.Command("explorer.exe", url).Start() }

// ownConsole gilt beim Start per Doppelklick: Dann gehört das Konsolenfenster nur diesem Programm.
func ownConsole() bool {
	var pids [2]uint32
	count, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return count == 1
}

func report(err error) {
	if detached {
		message(err.Error(), windows.MB_ICONERROR)
		return
	}
	fmt.Fprintln(os.Stderr, "\nFehler:", err)
	if ownConsole() {
		fmt.Fprintln(os.Stderr, "\nZum Schließen Enter drücken.")
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
}

func message(text string, icon uint32) {
	windows.MessageBox(0, windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr(windowTitle), icon|windows.MB_SETFOREGROUND)
}

func dataDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "HeimVPN")
	return dir, os.MkdirAll(dir, 0o700)
}

// detachConsole schließt das Konsolenfenster, wenn HeimVPN ein eigenes Fenster zeigen kann. Das Protokoll wird bei
// jedem Start neu begonnen.
func detachConsole() {
	if version, err := webviewloader.GetInstalledVersion(); err != nil || version == "" {
		return // WebView2 fehlt, dann läuft HeimVPN im Browser und die Konsole bleibt
	}
	dir, err := dataDir()
	if err != nil {
		return
	}
	file, err := os.Create(filepath.Join(dir, "heimvpn.log"))
	if err != nil {
		return
	}
	if ownConsole() {
		kernel32.NewProc("FreeConsole").Call()
	}
	os.Stdout, os.Stderr = file, file
	log.SetOutput(file)
	windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd())) // auch für Abstürze
	detached = true
}

func findWindow() uintptr {
	window, _, _ := user32.NewProc("FindWindowW").Call(
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(windowClass))), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(windowTitle))))
	return window
}

// focusWindow holt das Fenster eines schon laufenden HeimVPN nach vorn.
func focusWindow() bool {
	const restore = 9
	window := findWindow()
	if window == 0 {
		return false
	}
	user32.NewProc("ShowWindow").Call(window, restore)
	user32.NewProc("SetForegroundWindow").Call(window)
	return true
}

// showWindow zeigt die Oberfläche und kehrt zurück, wenn der Nutzer das Fenster schließt.
func showWindow(url string, disconnect func() error) bool {
	if !detached {
		return false
	}
	dir, err := dataDir()
	if err != nil {
		return false
	}
	// Ohne das zeichnet Windows das Fenster auf hochauflösenden Bildschirmen unscharf.
	const perMonitorV2 = ^uintptr(3)
	user32.NewProc("SetProcessDpiAwarenessContext").Call(perMonitorV2)
	dpi, _, _ := user32.NewProc("GetDpiForSystem").Call()
	scale := func(size uint) uint { return size * uint(max(dpi, 96)) / 96 }

	dark := darkTheme()
	if dark {
		os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "0xFF1E1E1E") // sonst blitzt das Fenster beim Öffnen weiß auf
	}
	view := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true, DataPath: filepath.Join(dir, "Fenster"),
		WindowOptions: webview2.WindowOptions{Title: windowTitle, Width: scale(476), Height: scale(200), Center: true},
	})
	if view == nil {
		openBrowser(url)
		message("Das eigene Fenster ließ sich nicht öffnen, HeimVPN läuft jetzt im Browser.\n\nOK trennt die Verbindung und beendet HeimVPN.", windows.MB_ICONINFORMATION)
		return true
	}
	window := uintptr(view.Window())
	view.SetSize(int(scale(376)), int(scale(140)), webview2.HintMin)
	setIcon(window)
	colorTitleBar(window, dark)
	handleMessages(window, disconnect)
	view.Bind("pageReady", func() { focusPage(window) })
	view.Bind("fitHeight", func(height int) { fitHeight(window, int32(height)) })
	view.Navigate(url)
	view.Run()
	return true
}

func setIcon(window uintptr) {
	const (
		imageIcon  = 1
		setIconMsg = 0x80
		resource   = 1 // so nummeriert go-winres das Symbol, siehe build.sh
	)
	var self windows.Handle
	windows.GetModuleHandleEx(0, nil, &self)
	for kind, metric := range []uintptr{49, 11} { // SM_CXSMICON für die Titelleiste, SM_CXICON für die Taskleiste
		size, _, _ := user32.NewProc("GetSystemMetrics").Call(metric)
		icon, _, _ := user32.NewProc("LoadImageW").Call(uintptr(self), resource, imageIcon, size, size, 0)
		if icon != 0 {
			user32.NewProc("SendMessageW").Call(window, setIconMsg, uintptr(kind), icon)
		}
	}
}

// darkTheme sagt, ob in Windows dunkle Apps eingestellt sind.
func darkTheme() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

// colorTitleBar gibt der Titelleiste die Hintergrundfarbe der Oberfläche.
func colorTitleBar(window uintptr, darkTheme bool) {
	const (
		darkMode     = 20
		captionColor = 35 // erst ab Windows 11, vorher ohne Wirkung
	)
	dark, color := uint32(0), uint32(0xffffff) // --grund aus index.html
	if darkTheme {
		dark, color = 1, 0x1e1e1e
	}
	set := dwmapi.NewProc("DwmSetWindowAttribute")
	set.Call(window, darkMode, uintptr(unsafe.Pointer(&dark)), 4)
	set.Call(window, captionColor, uintptr(unsafe.Pointer(&color)), 4)
}

// fitHeight macht das Fenster so hoch wie seinen Inhalt, höchstens bis zur Taskleiste. Reicht der Platz nach unten
// nicht, rückt es nach oben.
func fitHeight(window uintptr, content int32) {
	const (
		nearest  = 2
		noZOrder = 0x04
		noFocus  = 0x10
	)
	if maximized, _, _ := user32.NewProc("IsZoomed").Call(window); maximized != 0 {
		return
	}
	var outer, inner windows.Rect
	screen := struct {
		size          uint32
		monitor, work windows.Rect
		flags         uint32
	}{}
	screen.size = uint32(unsafe.Sizeof(screen))
	monitor, _, _ := user32.NewProc("MonitorFromWindow").Call(window, nearest)
	user32.NewProc("GetWindowRect").Call(window, uintptr(unsafe.Pointer(&outer)))
	user32.NewProc("GetClientRect").Call(window, uintptr(unsafe.Pointer(&inner)))
	if ok, _, _ := user32.NewProc("GetMonitorInfoW").Call(monitor, uintptr(unsafe.Pointer(&screen))); ok == 0 {
		return
	}
	frame := outer.Bottom - outer.Top - inner.Bottom
	height := min(content+frame, screen.work.Bottom-screen.work.Top)
	top := max(min(outer.Top, screen.work.Bottom-height), screen.work.Top)
	user32.NewProc("SetWindowPos").Call(window, 0, uintptr(outer.Left), uintptr(top), uintptr(outer.Right-outer.Left), uintptr(height), noZOrder|noFocus)
}

// focusPage gibt der Seite im Fenster die Tastatur. go-webview2 macht das nur, wenn das Fenster aktiviert wird.
func focusPage(window uintptr) {
	const activate = 6
	user32.NewProc("SendMessageW").Call(window, activate, 1, 0)
}

// handleMessages ergänzt zwei Dinge, die go-webview2 fehlen. Bekommt der Fensterrahmen die Tastatur, reicht er sie an
// die Seite weiter. Und bevor Windows herunterfährt oder den Nutzer abmeldet, trennt HeimVPN sauber: Sonst bliebe die
// Notsperre stehen, denn mit „Schnellstart“ übersteht sie das Ausschalten.
func handleMessages(window uintptr, disconnect func() error) {
	const (
		windowProc = ^uintptr(3) // GWLP_WNDPROC, also -4
		setFocus   = 0x07
		endSession = 0x16
	)
	var previous uintptr
	handler := syscall.NewCallback(func(window, msg, w, l uintptr) uintptr {
		if msg == endSession && w != 0 {
			if err := disconnect(); err != nil {
				log.Print(err)
			}
			return 0
		}
		result, _, _ := user32.NewProc("CallWindowProcW").Call(previous, window, msg, w, l)
		if msg == setFocus {
			focusPage(window)
		}
		return result
	})
	previous, _, _ = user32.NewProc("GetWindowLongPtrW").Call(window, windowProc)
	user32.NewProc("SetWindowLongPtrW").Call(window, windowProc, handler)
}
