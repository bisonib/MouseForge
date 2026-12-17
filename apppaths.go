//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"
)

// Where each program's .exe lives, so app icons work even when the program isn't open.
// Paths are learned from open windows (exeOfWindow) or from Windows' "App Paths" list,
// and remembered in %APPDATA%\MouseForge\apppaths.json.

var (
	pExpandEnvironmentStringsW = kernel32.NewProc("ExpandEnvironmentStringsW")
	exePathsDirty              atomic.Bool
)

func appPathsFile() string { return filepath.Join(configDir, "apppaths.json") }

func loadExePaths() {
	b, err := os.ReadFile(appPathsFile())
	if err != nil {
		return
	}
	var m map[string]string
	if json.Unmarshal(b, &m) != nil {
		return
	}
	exeCacheMu.Lock()
	for k, v := range m {
		if _, ok := exePaths[k]; !ok {
			exePaths[k] = v
		}
	}
	exeCacheMu.Unlock()
}

// exePathsSaver writes the remembered paths to disk a few seconds after a new one is learned.
func exePathsSaver() {
	for {
		time.Sleep(5 * time.Second)
		if !exePathsDirty.Swap(false) {
			continue
		}
		exeCacheMu.Lock()
		b, _ := json.MarshalIndent(exePaths, "", "  ")
		exeCacheMu.Unlock()
		tmp := appPathsFile() + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil {
			os.Rename(tmp, appPathsFile())
		}
	}
}

// registryAppPath asks Windows where a program is installed
// (HKCU/HKLM\Software\Microsoft\Windows\CurrentVersion\App Paths\<exe>), e.g. chrome.exe.
func registryAppPath(exe string) string {
	const HKCU, HKLM = 0x80000001, 0x80000002
	const KEY_READ, KEY_WOW64_64KEY, KEY_WOW64_32KEY = 0x20019, 0x0100, 0x0200
	key := utf16Ptr(`Software\Microsoft\Windows\CurrentVersion\App Paths\` + exe)
	for _, root := range []uintptr{HKCU, HKLM} {
		for _, view := range []uintptr{KEY_WOW64_64KEY, KEY_WOW64_32KEY} {
			var h uintptr
			if r, _, _ := pRegOpenKeyExW.Call(root, uintptr(unsafe.Pointer(key)), 0, KEY_READ|view, uintptr(unsafe.Pointer(&h))); r != 0 {
				continue
			}
			buf := make([]uint16, 1024)
			size := uint32(len(buf) * 2)
			r, _, _ := pRegQueryValueExW.Call(h, 0, 0, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
			pRegCloseKey.Call(h)
			if r != 0 {
				continue
			}
			p := strings.Trim(strings.TrimSpace(syscallUTF16(buf)), `"`)
			if strings.Contains(p, "%") {
				out := make([]uint16, 1024)
				if n, _, _ := pExpandEnvironmentStringsW.Call(uintptr(unsafe.Pointer(utf16Ptr(p))), uintptr(unsafe.Pointer(&out[0])), 1024); n > 0 && n <= 1024 {
					p = syscallUTF16(out)
				}
			}
			if p != "" && strings.EqualFold(filepath.Base(p), exe) {
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	return ""
}
