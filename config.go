//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

// Step is one thing an action does. A simple key combo is a single "keys" step;
// a macro is several steps in a row.
type Step struct {
	Type  string `json:"type"`  // keys | text | delay | mouse | run
	Value string `json:"value"` // "Ctrl+Z", "hello", "150", "Middle", "C:\\path\\app.exe"
	Args  string `json:"args,omitempty"`
}

type Mapping struct {
	Trigger string `json:"trigger"` // Left, Right, Middle, Back, Forward, WheelUp... or Key:Ctrl+F13
	Label   string `json:"label,omitempty"`
	Slot    string `json:"slot,omitempty"` // which spot on the mouse picture this is (e.g. "side3")
	Kind    string `json:"kind"`           // keys | text | macro | mouse | run | disable
	Mode    string `json:"mode"`           // tap | hold
	Enabled bool   `json:"enabled"`
	Steps   []Step `json:"steps"`
}

type Profile struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Apps     []string  `json:"apps"` // exe names, e.g. "chrome.exe"
	Enabled  bool      `json:"enabled"`
	Mappings []Mapping `json:"mappings"`
}

type Config struct {
	Enabled      bool      `json:"enabled"`
	Language     string    `json:"language,omitempty"` // en | pt
	FollowActive *bool     `json:"followActive,omitempty"`
	UpdateCheck  *bool     `json:"updateCheck,omitempty"` // look for new versions on GitHub // settings window jumps to the app you're using
	Profiles     []Profile `json:"profiles"`              // Profiles[0] is always the Default profile
	// UI holds settings-window preferences (theme, accent colour, collapsed sidebar…).
	// Only the UI reads it; it's stored as-is.
	UI json.RawMessage `json:"ui,omitempty"`
}

// compiled is a fast lookup table the hooks read on every click.
type compiled struct {
	enabled  bool
	def      map[string]*Mapping
	apps     map[string]map[string]*Mapping // exe (lowercase) -> trigger -> mapping
	keyTrigs map[string]bool                // every Key:... trigger in use
}

var (
	cfgMu     sync.Mutex
	cfg       Config
	active    atomic.Pointer[compiled]
	configDir string
)

func defaultConfig() Config {
	return Config{Enabled: true, Profiles: []Profile{{ID: "default", Name: "Default (all apps)", Enabled: true, Mappings: []Mapping{}}}}
}

func configPath() string { return filepath.Join(configDir, "config.json") }

func loadConfig() {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	configDir = filepath.Join(base, "MouseForge")
	os.MkdirAll(configDir, 0o755)
	// The app used to be called ButtonForge: bring its settings over once.
	if _, err := os.Stat(configPath()); os.IsNotExist(err) {
		if b, err := os.ReadFile(filepath.Join(base, "ButtonForge", "config.json")); err == nil {
			os.WriteFile(configPath(), b, 0o644)
		}
	}
	c := defaultConfig()
	if b, err := os.ReadFile(configPath()); err == nil {
		var loaded Config
		if json.Unmarshal(b, &loaded) == nil && len(loaded.Profiles) > 0 {
			c = loaded
		}
	}
	setConfig(c, false)
}

func getConfig() Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	b, _ := json.Marshal(cfg)
	var c Config
	json.Unmarshal(b, &c)
	return c
}

func setConfig(c Config, save bool) error {
	if len(c.Profiles) == 0 {
		c = defaultConfig()
	}
	if c.Language != "en" && c.Language != "pt" {
		c.Language = windowsLanguage()
	}
	c.Profiles[0].ID = "default"
	c.Profiles[0].Enabled = true
	for i := range c.Profiles {
		if c.Profiles[i].Mappings == nil {
			c.Profiles[i].Mappings = []Mapping{}
		}
		if c.Profiles[i].Apps == nil {
			c.Profiles[i].Apps = []string{}
		}
	}
	cfgMu.Lock()
	cfg = c
	cfgMu.Unlock()
	active.Store(compile(c))
	updateTray()
	if save {
		b, _ := json.MarshalIndent(c, "", "  ")
		tmp := configPath() + ".tmp"
		if err := os.WriteFile(tmp, b, 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, configPath())
	}
	return nil
}

func compile(c Config) *compiled {
	out := &compiled{enabled: c.Enabled, def: map[string]*Mapping{}, apps: map[string]map[string]*Mapping{}, keyTrigs: map[string]bool{}}
	add := func(dst map[string]*Mapping, m Mapping) {
		if !m.Enabled || m.Trigger == "" {
			return
		}
		mm := m
		if strings.HasPrefix(mm.Trigger, "Key:") {
			mm.Trigger = "Key:" + normalizeCombo(strings.TrimPrefix(mm.Trigger, "Key:"))
			out.keyTrigs[mm.Trigger] = true
		}
		dst[mm.Trigger] = &mm
	}
	claimed := map[string]bool{} // an app belongs to the first profile that lists it
	for i, p := range c.Profiles {
		if i == 0 {
			for _, m := range p.Mappings {
				add(out.def, m)
			}
			continue
		}
		if !p.Enabled {
			continue
		}
		for _, app := range p.Apps {
			app = strings.ToLower(strings.TrimSpace(app))
			if app == "" || claimed[app] {
				continue
			}
			claimed[app] = true
			if out.apps[app] == nil {
				out.apps[app] = map[string]*Mapping{}
			}
			for _, m := range p.Mappings {
				add(out.apps[app], m)
			}
		}
	}
	return out
}

// lookup finds the mapping for a trigger in the app that currently has focus,
// falling back to the Default profile.
func (c *compiled) lookup(trigger string) *Mapping {
	if len(c.apps) > 0 {
		if m, ok := c.apps[foregroundExe()][trigger]; ok {
			return m
		}
	}
	return c.def[trigger]
}

// ---- foreground app detection (cached per process id) ----

var (
	exeCacheMu sync.Mutex
	exeCache   = map[uint32]string{}
	exePaths   = map[string]string{} // exe name -> full path, for app icons
)

func foregroundExe() string {
	hwnd, _, _ := pGetForegroundWindow.Call()
	if hwnd == 0 {
		return ""
	}
	return exeOfWindow(hwnd)
}

func exeOfWindow(hwnd uintptr) string {
	var pid uint32
	pGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	exeCacheMu.Lock()
	name, ok := exeCache[pid]
	exeCacheMu.Unlock()
	if ok {
		return name
	}
	full := processPath(pid)
	name = strings.ToLower(filepath.Base(full))
	exeCacheMu.Lock()
	if full != "" && exePaths[name] != full {
		exePaths[name] = full
		exePathsDirty.Store(true)
	}
	if len(exeCache) > 500 {
		exeCache = map[uint32]string{}
	}
	exeCache[pid] = name
	exeCacheMu.Unlock()
	return name
}

func processPath(pid uint32) string {
	const PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
	h, _, _ := pOpenProcess.Call(PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer pCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, _ := pQueryFullProcessImageName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return ""
	}
	return syscallUTF16(buf[:size])
}
