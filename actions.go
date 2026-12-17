//go:build windows

package main

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"
)

// Jobs run on a worker goroutine so the mouse hook can return instantly.
type job struct {
	m     *Mapping
	phase string // "tap", "down", "up"
}

var jobs = make(chan job, 256)

func worker() {
	for j := range jobs {
		func() {
			defer func() { recover() }()
			runJob(j)
		}()
	}
}

func runJob(j job) {
	m := j.m
	if m.Kind == "disable" || len(m.Steps) == 0 {
		return
	}
	if j.phase == "down" || j.phase == "up" {
		// hold mode: only the first step, pressed on down and released on up
		s := m.Steps[0]
		switch s.Type {
		case "keys":
			mods, vk, ok := parseCombo(s.Value)
			if !ok {
				return
			}
			if j.phase == "down" {
				pressCombo(mods, vk, true, false)
			} else {
				pressCombo(mods, vk, false, true)
			}
		case "mouse":
			mouseButton(s.Value, j.phase == "down", j.phase == "up")
		}
		return
	}
	for _, s := range m.Steps {
		runStep(s)
	}
}

func runStep(s Step) {
	switch s.Type {
	case "keys":
		if mods, vk, ok := parseCombo(s.Value); ok {
			pressCombo(mods, vk, true, true)
		}
	case "text":
		typeText(s.Value)
	case "delay":
		ms, _ := strconv.Atoi(strings.TrimSpace(s.Value))
		if ms > 0 {
			if ms > 60000 {
				ms = 60000
			}
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
	case "mouse":
		mouseButton(s.Value, true, true)
	case "run":
		if strings.TrimSpace(s.Value) != "" {
			shellExecute(strings.TrimSpace(s.Value), s.Args)
		}
	}
}

// ---- keyboard output ----

func kbEvent(vk uint16, up bool) keyboardInput {
	scan, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0)
	var flags uint32
	if up {
		flags |= KEYEVENTF_KEYUP
	}
	if isExtendedVK(vk) {
		flags |= KEYEVENTF_EXTENDEDKEY
	}
	return keyboardInput{Typ: INPUT_KEYBOARD, WVk: vk, WScan: uint16(scan), DwFlags: flags, DwExtraInfo: injectedMarker}
}

func sendKeys(in []keyboardInput) {
	if len(in) == 0 {
		return
	}
	pSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
}

type modKey struct {
	bit int
	vk  uint16
}

var modOrder = []modKey{{modCtrl, VK_LCONTROL}, {modShift, VK_LSHIFT}, {modAlt, VK_LMENU}, {modWin, VK_LWIN}}

// physicallyHeld returns which modifier keys are down right now, as exact key codes.
func physicallyHeld() []uint16 {
	var held []uint16
	for _, vk := range []uint16{VK_LCONTROL, VK_RCONTROL, VK_LSHIFT, VK_RSHIFT, VK_LMENU, VK_RMENU, VK_LWIN, VK_RWIN} {
		if physDown[vk].Load() && keyDown(vk) {
			held = append(held, vk)
		}
	}
	return held
}

func modBitOf(vk uint16) int {
	switch vk {
	case VK_LCONTROL, VK_RCONTROL:
		return modCtrl
	case VK_LSHIFT, VK_RSHIFT:
		return modShift
	case VK_LMENU, VK_RMENU:
		return modAlt
	case VK_LWIN, VK_RWIN:
		return modWin
	}
	return 0
}

// pressCombo sends a key combo. Modifiers that are physically held but are not
// part of the combo (for example the Ctrl+Alt that Razer Synapse sends for a
// side button) are released first and put back afterwards, so "Ctrl+Z" really
// arrives as Ctrl+Z.
func pressCombo(mods int, vk uint16, down, up bool) {
	var seq []keyboardInput
	var stray []uint16
	for _, h := range physicallyHeld() {
		if mods&modBitOf(h) == 0 {
			stray = append(stray, h)
		}
	}
	if down {
		if len(stray) > 0 {
			// a harmless "mask" key stops a lone Alt/Win release from opening menus
			seq = append(seq, kbEvent(0xE8, false), kbEvent(0xE8, true))
			for _, s := range stray {
				seq = append(seq, kbEvent(s, true))
			}
		}
		for _, mk := range modOrder {
			if mods&mk.bit != 0 {
				seq = append(seq, kbEvent(mk.vk, false))
			}
		}
		if vk != 0 {
			seq = append(seq, kbEvent(vk, false))
		}
	}
	if up {
		if vk != 0 {
			seq = append(seq, kbEvent(vk, true))
		}
		if mods&(modAlt|modWin) != 0 {
			seq = append(seq, kbEvent(0xE8, false), kbEvent(0xE8, true))
		}
		for i := len(modOrder) - 1; i >= 0; i-- {
			if mods&modOrder[i].bit != 0 {
				seq = append(seq, kbEvent(modOrder[i].vk, true))
			}
		}
	}
	sendKeys(seq)
	// restore stray modifiers that are still physically held
	if down && up && len(stray) > 0 {
		var back []keyboardInput
		needMask := false
		for _, s := range stray {
			if physDown[s].Load() {
				back = append(back, kbEvent(s, false))
				if modBitOf(s)&(modAlt|modWin) != 0 {
					needMask = true
				}
			}
		}
		if needMask {
			// so the later physical Alt/Win release doesn't pop open a menu
			back = append(back, kbEvent(0xE8, false), kbEvent(0xE8, true))
		}
		sendKeys(back)
	}
}

func typeText(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, r := range text {
		if r == '\n' {
			sendKeys([]keyboardInput{kbEvent(0x0D, false), kbEvent(0x0D, true)})
			continue
		}
		if r == '\t' {
			sendKeys([]keyboardInput{kbEvent(0x09, false), kbEvent(0x09, true)})
			continue
		}
		var units []uint16
		if r > 0xFFFF {
			a, b := utf16.EncodeRune(r)
			units = []uint16{uint16(a), uint16(b)}
		} else {
			units = []uint16{uint16(r)}
		}
		var seq []keyboardInput
		for _, u := range units {
			seq = append(seq, keyboardInput{Typ: INPUT_KEYBOARD, WScan: u, DwFlags: KEYEVENTF_UNICODE, DwExtraInfo: injectedMarker})
		}
		for _, u := range units {
			seq = append(seq, keyboardInput{Typ: INPUT_KEYBOARD, WScan: u, DwFlags: KEYEVENTF_UNICODE | KEYEVENTF_KEYUP, DwExtraInfo: injectedMarker})
		}
		sendKeys(seq)
		time.Sleep(2 * time.Millisecond)
	}
}

// ---- mouse output ----

func mouseButton(name string, down, up bool) {
	var dFlag, uFlag, data uint32
	switch strings.ToLower(name) {
	case "left":
		dFlag, uFlag = MOUSEEVENTF_LEFTDOWN, MOUSEEVENTF_LEFTUP
	case "right":
		dFlag, uFlag = MOUSEEVENTF_RIGHTDOWN, MOUSEEVENTF_RIGHTUP
	case "middle":
		dFlag, uFlag = MOUSEEVENTF_MIDDLEDOWN, MOUSEEVENTF_MIDDLEUP
	case "back":
		dFlag, uFlag, data = MOUSEEVENTF_XDOWN, MOUSEEVENTF_XUP, 1
	case "forward":
		dFlag, uFlag, data = MOUSEEVENTF_XDOWN, MOUSEEVENTF_XUP, 2
	case "doubleclick":
		mouseButton("left", true, true)
		mouseButton("left", true, true)
		return
	case "wheelup", "wheeldown", "wheelleft", "wheelright":
		if !down {
			return
		}
		n := strings.ToLower(name)
		flag := uint32(MOUSEEVENTF_WHEEL)
		delta := int32(120)
		if n == "wheeldown" || n == "wheelleft" {
			delta = -120
		}
		if n == "wheelleft" || n == "wheelright" {
			flag = MOUSEEVENTF_HWHEEL
		}
		sendMouse([]mouseInput{{Typ: INPUT_MOUSE, MouseData: uint32(delta), DwFlags: flag, DwExtraInfo: injectedMarker}})
		return
	default:
		return
	}
	var seq []mouseInput
	if down {
		seq = append(seq, mouseInput{Typ: INPUT_MOUSE, MouseData: data, DwFlags: dFlag, DwExtraInfo: injectedMarker})
	}
	if up {
		seq = append(seq, mouseInput{Typ: INPUT_MOUSE, MouseData: data, DwFlags: uFlag, DwExtraInfo: injectedMarker})
	}
	sendMouse(seq)
}

func sendMouse(in []mouseInput) {
	if len(in) == 0 {
		return
	}
	pSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
}
