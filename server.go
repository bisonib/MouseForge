//go:build windows

package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed ui/index.html
var indexHTML []byte

// Tray icons: a light logo for a dark taskbar and a dark logo for a light one.
//
//go:embed assets/tray-on-dark.ico
var trayOnDark []byte

//go:embed assets/tray-off-dark.ico
var trayOffDark []byte

//go:embed assets/tray-on-light.ico
var trayOnLight []byte

//go:embed assets/tray-off-light.ico
var trayOffLight []byte

//go:embed assets/icon.png
var iconPNG []byte

// Mouse pictures for the settings window (top and side view).
//
//go:embed assets/mouse-top.png
var mouseTopPNG []byte

//go:embed assets/mouse-side.png
var mouseSidePNG []byte

// appVersion is replaced by the real version number when GitHub builds a release.
var appVersion = "1.5.0"

var uiURL string

func startServer() error {
	b := make([]byte, 16)
	rand.Read(b)
	token := hex.EncodeToString(b)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	prefix := "/" + token + "/"
	uiURL = "http://" + ln.Addr().String() + prefix

	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(v)
	}
	readJSON := func(r *http.Request, v any) error {
		return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20)).Decode(v)
	}

	mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != prefix {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(indexHTML)
	})
	mux.HandleFunc(prefix+"icon.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(iconPNG)
	})
	for name, data := range map[string][]byte{"mouse-top.png": mouseTopPNG, "mouse-side.png": mouseSidePNG} {
		data := data
		mux.HandleFunc(prefix+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "max-age=86400")
			w.Write(data)
		})
	}
	mux.HandleFunc(prefix+"api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"config": getConfig(), "startup": startupEnabled(), "version": appVersion, "repo": repoURL})
	})
	mux.HandleFunc(prefix+"api/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", 405)
			return
		}
		var c Config
		if err := readJSON(r, &c); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if err := setConfig(c, true); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		go enforceUIMinSize(findUIWindow()) // e.g. the sidebar was just expanded
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc(prefix+"api/learn/start", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Mode string }
		readJSON(r, &req)
		if req.Mode != "keys" {
			req.Mode = "trigger"
		}
		startLearn(req.Mode)
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc(prefix+"api/learn/cancel", func(w http.ResponseWriter, r *http.Request) {
		cancelLearn()
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc(prefix+"api/learn", func(w http.ResponseWriter, r *http.Request) {
		st, res := learnSnapshot()
		writeJSON(w, map[string]any{"status": st, "result": res})
	})
	mux.HandleFunc(prefix+"api/active", func(w http.ResponseWriter, r *http.Request) {
		exe, idx := activeApp()
		writeJSON(w, map[string]any{"exe": exe, "profile": idx})
	})
	mux.HandleFunc(prefix+"api/update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, checkForUpdate())
	})
	mux.HandleFunc(prefix+"api/update/install", func(w http.ResponseWriter, r *http.Request) {
		info := checkForUpdate()
		if r.Method != http.MethodPost || !info.Available {
			writeJSON(w, map[string]any{"ok": false})
			return
		}
		writeJSON(w, map[string]any{"ok": true})
		go runUpdate(info)
	})
	mux.HandleFunc(prefix+"api/open", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ URL string }
		readJSON(r, &req)
		writeJSON(w, map[string]any{"ok": openProjectPage(req.URL)})
	})
	mux.HandleFunc(prefix+"api/pressed", func(w http.ResponseWriter, r *http.Request) {
		seq, trig := pressedSnapshot()
		writeJSON(w, map[string]any{"seq": seq, "trigger": trig})
	})
	mux.HandleFunc(prefix+"api/icon", func(w http.ResponseWriter, r *http.Request) {
		png := appIconPNG(r.URL.Query().Get("exe"))
		if png == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=86400")
		w.Write(png)
	})
	mux.HandleFunc(prefix+"api/apps", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, runningApps())
	})
	mux.HandleFunc(prefix+"api/startup", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Enabled bool }
		readJSON(r, &req)
		setStartup(req.Enabled)
		writeJSON(w, map[string]any{"startup": startupEnabled()})
	})
	mux.HandleFunc(prefix+"api/test", func(w http.ResponseWriter, r *http.Request) {
		var m Mapping
		if err := readJSON(r, &m); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		go func() {
			time.Sleep(2 * time.Second)
			mm := m
			mm.Mode = "tap"
			enqueue(&mm, "tap")
		}()
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc(prefix+"api/quit", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true})
		go func() {
			time.Sleep(200 * time.Millisecond)
			pPostMessageW.Call(trayHwnd, WM_CLOSE, 0, 0)
		}()
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	return nil
}

// findUIWindow finds the settings window: an Edge app window titled exactly "MouseForge".
// The window class is checked too, so a File Explorer window showing a folder called
// "MouseForge" is never mistaken for it.
func findUIWindow() uintptr {
	h, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(utf16Ptr("Chrome_WidgetWin_1"))), uintptr(unsafe.Pointer(utf16Ptr("MouseForge"))))
	return h
}

// closeStaleUI closes a settings window left over from an earlier run (its page can't
// reach this copy of MouseForge), so the fresh window opens instead of the old one.
func closeStaleUI() {
	for i := 0; i < 20; i++ {
		h := findUIWindow()
		if h == 0 {
			return
		}
		if i == 0 {
			pPostMessageW.Call(h, WM_CLOSE, 0, 0)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// openUI focuses the settings window if it's open, otherwise opens it
// as a standalone app window using Microsoft Edge (built into Windows 11).
func openUI() {
	if h := findUIWindow(); h != 0 {
		if ic, _, _ := pIsIconic.Call(h); ic != 0 {
			pShowWindow.Call(h, 9) // SW_RESTORE
		}
		pSetForegroundWindow.Call(h)
		return
	}
	args := "--app=" + uiURL + " --window-size=1180,800 --no-first-run --no-default-browser-check"
	if !shellExecute("msedge.exe", args) {
		shellExecute(uiURL, "")
	}
}

type appInfo struct {
	Exe   string `json:"exe"`
	Title string `json:"title"` // title of one of its windows, to help recognise it
	Count int    `json:"count"`
	Path  string `json:"path,omitempty"` // full path of the exe, for "Launch application"
}

// isTaskbarWindow: roughly the windows that get a button on the taskbar
// (visible, has a title, not owned by another window, not a tool window, not hidden by Windows).
func isTaskbarWindow(hwnd uintptr) bool {
	const GW_OWNER, GWL_EXSTYLE = 4, ^uintptr(19) // GWL_EXSTYLE = -20
	const WS_EX_TOOLWINDOW, WS_EX_APPWINDOW = 0x80, 0x40000
	const DWMWA_CLOAKED = 14
	if v, _, _ := pIsWindowVisible.Call(hwnd); v == 0 {
		return false
	}
	if n, _, _ := pGetWindowTextLengthW.Call(hwnd); n == 0 {
		return false
	}
	ex, _, _ := pGetWindowLongPtrW.Call(hwnd, GWL_EXSTYLE)
	if ex&WS_EX_APPWINDOW == 0 {
		if owner, _, _ := pGetWindow.Call(hwnd, GW_OWNER); owner != 0 {
			return false
		}
		if ex&WS_EX_TOOLWINDOW != 0 {
			return false
		}
	}
	if pDwmGetWindowAttribute.Find() == nil {
		var cloaked uint32
		if r, _, _ := pDwmGetWindowAttribute.Call(hwnd, DWMWA_CLOAKED, uintptr(unsafe.Pointer(&cloaked)), 4); r == 0 && cloaked != 0 {
			return false
		}
	}
	return true
}

func windowTitle(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

var enumCB = syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
	set := (*map[string]*appInfo)(unsafe.Pointer(lparam))
	if !isTaskbarWindow(hwnd) {
		return 1
	}
	if isOurWindow(hwnd) {
		return 1
	}
	if exe := exeOfWindow(hwnd); exe != "" {
		a := (*set)[exe]
		if a == nil {
			a = &appInfo{Exe: exe, Title: windowTitle(hwnd)}
			(*set)[exe] = a
		}
		a.Count++
	}
	return 1
})

func runningApps() []appInfo {
	set := map[string]*appInfo{}
	pEnumWindows.Call(enumCB, uintptr(unsafe.Pointer(&set)))
	self := strings.ToLower(exeName())
	skip := map[string]bool{self: true, "textinputhost.exe": true, "applicationframehost.exe": true}
	out := []appInfo{}
	for k, v := range set {
		if !skip[k] {
			exeCacheMu.Lock()
			v.Path = exePaths[k]
			exeCacheMu.Unlock()
			out = append(out, *v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Exe < out[j].Exe })
	return out
}

func exeName() string {
	p, _ := os.Executable()
	i := strings.LastIndexAny(p, `\/`)
	return p[i+1:]
}

// ---- Start with Windows (HKCU\...\Run) ----

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func openRunKey() uintptr {
	const HKCU, KEY_ALL = 0x80000001, 0xF003F
	var h uintptr
	r, _, _ := pRegOpenKeyExW.Call(HKCU, uintptr(unsafe.Pointer(utf16Ptr(runKey))), 0, KEY_ALL, uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		return 0
	}
	return h
}

// migrateStartup replaces the old "ButtonForge" start-with-Windows entry with the new one.
func migrateStartup() {
	h := openRunKey()
	if h == 0 {
		return
	}
	old := utf16Ptr("ButtonForge")
	var size uint32
	r, _, _ := pRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(old)), 0, 0, 0, uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		pRegDeleteValueW.Call(h, uintptr(unsafe.Pointer(old)))
	}
	pRegCloseKey.Call(h)
	if r == 0 {
		setStartup(true)
	}
}

func startupEnabled() bool {
	h := openRunKey()
	if h == 0 {
		return false
	}
	defer pRegCloseKey.Call(h)
	var size uint32
	r, _, _ := pRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(utf16Ptr("MouseForge"))), 0, 0, 0, uintptr(unsafe.Pointer(&size)))
	return r == 0
}

func setStartup(on bool) {
	h := openRunKey()
	if h == 0 {
		return
	}
	defer pRegCloseKey.Call(h)
	name := utf16Ptr("MouseForge")
	if !on {
		pRegDeleteValueW.Call(h, uintptr(unsafe.Pointer(name)))
		return
	}
	exe, _ := os.Executable()
	val := syscall.StringToUTF16(`"` + exe + `" --tray`)
	pRegSetValueExW.Call(h, uintptr(unsafe.Pointer(name)), 0, 1 /*REG_SZ*/, uintptr(unsafe.Pointer(&val[0])), uintptr(len(val)*2))
}
