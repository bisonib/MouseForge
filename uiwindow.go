//go:build windows

package main

import (
	"encoding/json"
	"syscall"
	"unsafe"
)

// The settings window is an Edge window, so MouseForge can't set a minimum size on it
// directly. Instead it watches for the end of a move/resize and, if the window was made
// narrower than the layout needs, widens it back. With the full sidebar the layout needs
// 1100 px (below that the sidebar folds to icons); with the compact sidebar chosen, 720 px.

var (
	pSetWinEventHook   = user32.NewProc("SetWinEventHook")
	pGetClientRect     = user32.NewProc("GetClientRect")
	pGetWindowRect     = user32.NewProc("GetWindowRect")
	pSetWindowPos      = user32.NewProc("SetWindowPos")
	pIsZoomed          = user32.NewProc("IsZoomed")
	pGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
	pMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")

	winEventCB = syscall.NewCallback(func(hook, event, hwnd, idObject, idChild, thread, ms uintptr) uintptr {
		if idObject == 0 && hwnd != 0 && hwnd == findUIWindow() {
			enforceUIMinSize(hwnd)
		}
		return 0
	})
)

type rect struct{ Left, Top, Right, Bottom int32 }

type monitorInfo struct {
	CbSize  uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

// watchUIWindowSize must run on the thread with the message loop (it delivers the events).
func watchUIWindowSize() {
	const EVENT_SYSTEM_MOVESIZEEND, WINEVENT_OUTOFCONTEXT = 0x000B, 0
	pSetWinEventHook.Call(EVENT_SYSTEM_MOVESIZEEND, EVENT_SYSTEM_MOVESIZEEND, 0, winEventCB, 0, 0, WINEVENT_OUTOFCONTEXT)
}

func uiMinWidth() int32 {
	cfgMu.Lock()
	raw := cfg.UI
	cfgMu.Unlock()
	var ui struct {
		Collapsed bool `json:"collapsed"`
	}
	json.Unmarshal(raw, &ui)
	if ui.Collapsed {
		return 720
	}
	return 1100
}

func enforceUIMinSize(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if z, _, _ := pIsZoomed.Call(hwnd); z != 0 {
		return // maximized: Windows decides the size
	}
	var cr, wr rect
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	dpi := int32(96)
	if pGetDpiForWindow.Find() == nil {
		if d, _, _ := pGetDpiForWindow.Call(hwnd); d != 0 {
			dpi = int32(d)
		}
	}
	need := (uiMinWidth()*dpi + 95) / 96 // page pixels → screen pixels
	clientW := cr.Right - cr.Left
	if clientW <= 0 || clientW >= need {
		return
	}
	x, y := wr.Left, wr.Top
	w, h := wr.Right-wr.Left+(need-clientW), wr.Bottom-wr.Top
	// keep it on the screen it's on
	const MONITOR_DEFAULTTONEAREST = 2
	if mon, _, _ := pMonitorFromWindow.Call(hwnd, MONITOR_DEFAULTTONEAREST); mon != 0 {
		mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
		if ok, _, _ := pGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			if x+w > mi.Work.Right {
				x = mi.Work.Right - w
			}
			if x < mi.Work.Left {
				x = mi.Work.Left
			}
		}
	}
	const SWP_NOZORDER, SWP_NOACTIVATE = 0x4, 0x10
	pSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), SWP_NOZORDER|SWP_NOACTIVATE)
}
