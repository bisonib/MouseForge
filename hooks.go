//go:build windows

package main

import (
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Physical state of modifier keys, tracked from real (not injected-by-us) input.
var physDown [256]atomic.Bool

// Buttons/keys whose "down" we swallowed; their "up" must be swallowed too.
// Only touched on the hook thread, so no lock is needed.
var (
	mouseHeld = map[string]*Mapping{}
	keyHeld   = map[uint16]*Mapping{}
)

// ---- Learn mode: the UI asks "what did the user just press?" ----

type learnState struct {
	mu      sync.Mutex
	mode    string // "", "trigger", "keys"
	result  string
	status  string // idle | waiting | done | cancelled
	started time.Time
}

var learn = &learnState{status: "idle"}

func startLearn(mode string) {
	learn.mu.Lock()
	learn.mode, learn.result, learn.status, learn.started = mode, "", "waiting", time.Now()
	learn.mu.Unlock()
}

func cancelLearn() {
	learn.mu.Lock()
	if learn.status == "waiting" {
		learn.status = "cancelled"
	}
	learn.mode = ""
	learn.mu.Unlock()
}

func learnMode() string {
	learn.mu.Lock()
	defer learn.mu.Unlock()
	if learn.mode != "" && time.Since(learn.started) > 20*time.Second {
		learn.mode, learn.status = "", "cancelled"
	}
	return learn.mode
}

func learnCapture(v string) {
	learn.mu.Lock()
	learn.result, learn.status, learn.mode = v, "done", ""
	learn.mu.Unlock()
}

func learnSnapshot() (string, string) {
	learnMode() // applies timeout
	learn.mu.Lock()
	defer learn.mu.Unlock()
	return learn.status, learn.result
}

// ---- hooks ----

func enqueue(m *Mapping, phase string) {
	select {
	case jobs <- job{m: m, phase: phase}:
	default: // never block the hook
	}
}

func holdable(m *Mapping) bool {
	return m.Mode == "hold" && len(m.Steps) > 0 && (m.Steps[0].Type == "keys" || m.Steps[0].Type == "mouse") &&
		(m.Kind == "keys" || m.Kind == "mouse")
}

func classifyMouse(msg uint32, info *MSLLHOOKSTRUCT) (trig string, down bool, wheel bool) {
	switch msg {
	case WM_LBUTTONDOWN:
		return "Left", true, false
	case WM_LBUTTONUP:
		return "Left", false, false
	case WM_RBUTTONDOWN:
		return "Right", true, false
	case WM_RBUTTONUP:
		return "Right", false, false
	case WM_MBUTTONDOWN:
		return "Middle", true, false
	case WM_MBUTTONUP:
		return "Middle", false, false
	case WM_XBUTTONDOWN, WM_XBUTTONUP:
		name := "Back"
		if info.MouseData>>16 == 2 {
			name = "Forward"
		}
		return name, msg == WM_XBUTTONDOWN, false
	case WM_MOUSEWHEEL:
		if int16(info.MouseData>>16) > 0 {
			return "WheelUp", true, true
		}
		return "WheelDown", true, true
	case WM_MOUSEHWHEEL:
		if int16(info.MouseData>>16) > 0 {
			return "WheelRight", true, true
		}
		return "WheelLeft", true, true
	}
	return "", false, false
}

func mouseProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) == 0 {
		info := (*MSLLHOOKSTRUCT)(unsafe.Pointer(lParam))
		if info.DwExtraInfo != injectedMarker && handleMouse(uint32(wParam), info) {
			return 1
		}
	}
	r, _, _ := pCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r
}

// ---- Live "button pressed" signal for the settings window's mouse picture ----
// Only recorded while the settings window is asking (it polls api/pressed), and it's
// just two atomic stores, so it adds nothing noticeable to the hooks.
var (
	pressSeq        atomic.Uint64
	pressTrig       atomic.Pointer[string]
	pressWatchUntil atomic.Int64
)

func notePress(trig string) {
	// Left click is how you use the settings window itself, so flashing it on
	// every click would be noise.
	if trig == "Left" {
		return
	}
	if time.Now().UnixNano() < pressWatchUntil.Load() {
		pressTrig.Store(&trig)
		pressSeq.Add(1)
	}
}

func pressedSnapshot() (uint64, string) {
	pressWatchUntil.Store(time.Now().Add(2 * time.Second).UnixNano())
	t := ""
	if p := pressTrig.Load(); p != nil {
		t = *p
	}
	return pressSeq.Load(), t
}

func handleMouse(msg uint32, info *MSLLHOOKSTRUCT) bool {
	trig, down, wheel := classifyMouse(msg, info)
	if trig == "" {
		return false
	}
	if down || wheel {
		notePress(trig)
	}
	if !down && !wheel {
		if m, ok := mouseHeld[trig]; ok {
			delete(mouseHeld, trig)
			if m != nil && holdable(m) {
				enqueue(m, "up")
			}
			return true
		}
		return false
	}
	// Left click is never learned so you can still click Cancel in the window.
	if learnMode() == "trigger" && trig != "Left" {
		learnCapture(trig)
		if !wheel {
			mouseHeld[trig] = nil
		}
		return true
	}
	c := active.Load()
	if c == nil || !c.enabled {
		return false
	}
	m := c.lookup(trig)
	if m == nil {
		return false
	}
	if wheel {
		enqueue(m, "tap")
		return true
	}
	mouseHeld[trig] = m
	if holdable(m) {
		enqueue(m, "down")
	} else {
		enqueue(m, "tap")
	}
	return true
}

func keyboardProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) == 0 {
		info := (*KBDLLHOOKSTRUCT)(unsafe.Pointer(lParam))
		if info.DwExtraInfo != injectedMarker && handleKey(uint32(wParam), info) {
			return 1
		}
	}
	r, _, _ := pCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r
}

func handleKey(msg uint32, info *KBDLLHOOKSTRUCT) bool {
	vk := uint16(info.VkCode)
	down := msg == WM_KEYDOWN || msg == WM_SYSKEYDOWN
	if vk > 255 {
		return false
	}
	if isModifierVK(vk) {
		physDown[vk].Store(down)
		return false // modifiers always pass through
	}
	if !down {
		if m, ok := keyHeld[vk]; ok {
			delete(keyHeld, vk)
			if m != nil && holdable(m) {
				enqueue(m, "up")
			}
			return true
		}
		return false
	}
	if _, ok := keyHeld[vk]; ok {
		return true // auto-repeat of a key we already swallowed
	}
	mods := currentMods()
	if vk == 'P' && mods == modCtrl|modShift|modAlt { // emergency pause / resume
		keyHeld[vk] = nil
		go func() {
			c := getConfig()
			c.Enabled = !c.Enabled
			setConfig(c, true)
		}()
		return true
	}
	combo := comboString(mods, vk)
	if mode := learnMode(); mode != "" {
		if vk == VK_ESCAPE {
			cancelLearn()
		} else if mode == "trigger" {
			learnCapture("Key:" + combo)
		} else {
			learnCapture(combo)
		}
		keyHeld[vk] = nil
		return true
	}
	c := active.Load()
	if c == nil || !c.enabled {
		return false
	}
	trig := "Key:" + combo
	if !c.keyTrigs[trig] {
		return false
	}
	notePress(trig)
	m := c.lookup(trig)
	if m == nil {
		return false
	}
	keyHeld[vk] = m
	if holdable(m) {
		enqueue(m, "down")
	} else {
		enqueue(m, "tap")
	}
	return true
}

var (
	mouseHook, kbHook uintptr
	mouseCB           = syscall.NewCallback(mouseProc)
	kbCB              = syscall.NewCallback(keyboardProc)
)

// installHooks must be called on the thread that runs the message loop.
func installHooks() error {
	hInst, _, _ := pGetModuleHandleW.Call(0)
	var err error
	mouseHook, _, err = pSetWindowsHookExW.Call(WH_MOUSE_LL, mouseCB, hInst, 0)
	if mouseHook == 0 {
		return err
	}
	kbHook, _, err = pSetWindowsHookExW.Call(WH_KEYBOARD_LL, kbCB, hInst, 0)
	if kbHook == 0 {
		return err
	}
	return nil
}
