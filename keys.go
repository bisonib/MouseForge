//go:build windows

package main

import (
	"fmt"
	"strings"
	"syscall"
)

func syscallUTF16(b []uint16) string { return syscall.UTF16ToString(b) }

const (
	VK_SHIFT    = 0x10
	VK_CONTROL  = 0x11
	VK_MENU     = 0x12
	VK_LSHIFT   = 0xA0
	VK_RSHIFT   = 0xA1
	VK_LCONTROL = 0xA2
	VK_RCONTROL = 0xA3
	VK_LMENU    = 0xA4
	VK_RMENU    = 0xA5
	VK_LWIN     = 0x5B
	VK_RWIN     = 0x5C
	VK_ESCAPE   = 0x1B
)

var vkNames = map[uint16]string{}
var nameToVK = map[string]uint16{}

func init() {
	add := func(vk uint16, name string, aliases ...string) {
		vkNames[vk] = name
		nameToVK[strings.ToLower(name)] = vk
		for _, a := range aliases {
			nameToVK[strings.ToLower(a)] = vk
		}
	}
	for c := 'A'; c <= 'Z'; c++ {
		add(uint16(c), string(c))
	}
	for c := '0'; c <= '9'; c++ {
		add(uint16(c), string(c))
	}
	for i := 1; i <= 24; i++ {
		add(uint16(0x70+i-1), fmt.Sprintf("F%d", i))
	}
	for i := 0; i <= 9; i++ {
		add(uint16(0x60+i), fmt.Sprintf("Num%d", i), fmt.Sprintf("Numpad%d", i))
	}
	add(0x08, "Backspace", "Back", "BS")
	add(0x09, "Tab")
	add(0x0D, "Enter", "Return")
	add(0x13, "Pause", "Break")
	add(0x14, "CapsLock", "Caps")
	add(0x1B, "Esc", "Escape")
	add(0x20, "Space", "Spacebar")
	add(0x21, "PageUp", "PgUp")
	add(0x22, "PageDown", "PgDn")
	add(0x23, "End")
	add(0x24, "Home")
	add(0x25, "Left", "LeftArrow")
	add(0x26, "Up", "UpArrow")
	add(0x27, "Right", "RightArrow")
	add(0x28, "Down", "DownArrow")
	add(0x2C, "PrintScreen", "PrtSc", "PrintScr")
	add(0x2D, "Insert", "Ins")
	add(0x2E, "Delete", "Del")
	add(0x5D, "Menu", "Apps", "ContextMenu")
	add(0x6A, "NumMultiply", "Num*")
	add(0x6B, "NumAdd", "Num+")
	add(0x6D, "NumSubtract", "Num-")
	add(0x6E, "NumDecimal", "Num.")
	add(0x6F, "NumDivide", "Num/")
	add(0x90, "NumLock")
	add(0x91, "ScrollLock")
	add(0xA6, "BrowserBack")
	add(0xA7, "BrowserForward")
	add(0xA8, "BrowserRefresh")
	add(0xAC, "BrowserHome")
	add(0xAD, "VolumeMute", "Mute")
	add(0xAE, "VolumeDown", "VolDown")
	add(0xAF, "VolumeUp", "VolUp")
	add(0xB0, "MediaNext", "NextTrack")
	add(0xB1, "MediaPrev", "PrevTrack", "MediaPrevious")
	add(0xB2, "MediaStop")
	add(0xB3, "MediaPlayPause", "PlayPause", "Play")
	add(0xBA, ";", "Semicolon")
	add(0xBB, "=", "Equals", "Plus")
	add(0xBC, ",", "Comma")
	add(0xBD, "-", "Minus", "Dash")
	add(0xBE, ".", "Period", "Dot")
	add(0xBF, "/", "Slash")
	add(0xC0, "`", "Backtick", "Tilde")
	add(0xDB, "[", "LBracket")
	add(0xDC, "\\", "Backslash")
	add(0xDD, "]", "RBracket")
	add(0xDE, "'", "Quote", "Apostrophe")
}

// Modifier bits
const (
	modCtrl = 1 << iota
	modShift
	modAlt
	modWin
)

func isModifierVK(vk uint16) bool {
	switch vk {
	case VK_SHIFT, VK_CONTROL, VK_MENU, VK_LSHIFT, VK_RSHIFT, VK_LCONTROL, VK_RCONTROL, VK_LMENU, VK_RMENU, VK_LWIN, VK_RWIN:
		return true
	}
	return false
}

func comboString(mods int, vk uint16) string {
	var parts []string
	if mods&modCtrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&modShift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&modAlt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&modWin != 0 {
		parts = append(parts, "Win")
	}
	if vk != 0 {
		name, ok := vkNames[vk]
		if !ok {
			name = fmt.Sprintf("VK%02X", vk)
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, "+")
}

// parseCombo turns "Ctrl+Shift+T" into modifier bits and a key code.
// A combo may be only modifiers (e.g. "Ctrl") — then vk is 0.
func parseCombo(s string) (mods int, vk uint16, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, false
	}
	// allow "+" itself as the final key, e.g. "Ctrl++"
	var parts []string
	if strings.HasSuffix(s, "++") {
		parts = append(strings.Split(strings.TrimSuffix(s, "++"), "+"), "Plus")
	} else {
		parts = strings.Split(s, "+")
	}
	for _, p := range parts {
		k := strings.ToLower(strings.TrimSpace(p))
		switch k {
		case "":
			continue
		case "ctrl", "control", "lctrl", "rctrl":
			mods |= modCtrl
		case "shift", "lshift", "rshift":
			mods |= modShift
		case "alt", "lalt", "ralt", "altgr":
			mods |= modAlt
		case "win", "windows", "lwin", "rwin", "super", "meta":
			mods |= modWin
		default:
			if v, found := nameToVK[k]; found {
				vk = v
			} else if len(k) > 2 && strings.HasPrefix(k, "vk") {
				var n int
				if _, err := fmt.Sscanf(k[2:], "%x", &n); err == nil && n > 0 && n < 256 {
					vk = uint16(n)
				} else {
					return 0, 0, false
				}
			} else {
				return 0, 0, false
			}
		}
	}
	return mods, vk, mods != 0 || vk != 0
}

func normalizeCombo(s string) string {
	mods, vk, ok := parseCombo(s)
	if !ok {
		return s
	}
	return comboString(mods, vk)
}

func currentMods() int {
	m := 0
	for _, vk := range []uint16{VK_LCONTROL, VK_RCONTROL, VK_LSHIFT, VK_RSHIFT, VK_LMENU, VK_RMENU, VK_LWIN, VK_RWIN} {
		if physDown[vk].Load() && keyDown(vk) {
			m |= modBitOf(vk)
		}
	}
	return m
}

func isExtendedVK(vk uint16) bool {
	switch vk {
	case 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x2C, 0x2D, 0x2E,
		VK_RCONTROL, VK_RMENU, VK_LWIN, VK_RWIN, 0x5D, 0x6F, 0x90:
		return true
	}
	return vk >= 0xA6 && vk <= 0xB7 // browser + media keys
}
