//go:build windows

package main

import (
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	pGetWindowTextW         = user32.NewProc("GetWindowTextW")
	pSystemParametersInfo   = user32.NewProc("SystemParametersInfoW")
	pGetUserDefaultUILangID = kernel32.NewProc("GetUserDefaultUILanguage")
)

// Which app is in use, so the settings window can show and jump to its profile.
var (
	lastAppMu sync.Mutex
	lastApp   string // last app in front that isn't the MouseForge window itself
)

func isOurWindow(hwnd uintptr) bool {
	buf := make([]uint16, 64)
	n, _, _ := pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), 64)
	return syscall.UTF16ToString(buf[:n]) == "MouseForge"
}

// profileForExeLocked: index of the first enabled app profile that lists exe, or 0 (Default).
func profileForExeLocked(exe string) int {
	for i, p := range cfg.Profiles {
		if i == 0 || !p.Enabled {
			continue
		}
		for _, a := range p.Apps {
			if strings.EqualFold(strings.TrimSpace(a), exe) {
				return i
			}
		}
	}
	return 0
}

func activeApp() (string, int) {
	lastAppMu.Lock()
	exe := lastApp
	lastAppMu.Unlock()
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return exe, profileForExeLocked(exe)
}

func activeAppWatcher() {
	for {
		if hwnd, _, _ := pGetForegroundWindow.Call(); hwnd != 0 {
			if exe := exeOfWindow(hwnd); exe != "" && !isOurWindow(hwnd) {
				lastAppMu.Lock()
				lastApp = exe
				lastAppMu.Unlock()
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// resetCursors puts back the normal Windows cursors, in case an older
// ButtonForge version (which could change the cursor) didn't exit cleanly.
func resetCursors() {
	pSystemParametersInfo.Call(0x0057 /*SPI_SETCURSORS*/, 0, 0, 0)
}

// windowsLanguage returns "pt" when Windows is set to Portuguese, else "en".
func windowsLanguage() string {
	id, _, _ := pGetUserDefaultUILangID.Call()
	if id&0x3FF == 0x16 { // LANG_PORTUGUESE
		return "pt"
	}
	return "en"
}

func lang() string {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if cfg.Language == "pt" {
		return "pt"
	}
	return "en"
}

// tr picks the English or Portuguese text for the tray and message boxes.
func tr(en, pt string) string {
	if lang() == "pt" {
		return pt
	}
	return en
}
