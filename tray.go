//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	NIM_ADD       = 0
	NIM_MODIFY    = 1
	NIM_DELETE    = 2
	NIF_MESSAGE   = 0x1
	NIF_ICON      = 0x2
	NIF_TIP       = 0x4
	WM_TRAY       = WM_APP + 1
	WM_UPDATETRAY = WM_APP + 2
	WM_OPENUI     = WM_APP + 3

	idOpen   = 1
	idToggle = 2
	idExit   = 3
)

var (
	trayHwnd       uintptr
	trayIconOn     uintptr
	trayIconOff    uintptr
	taskbarCreated uintptr
	wndProcCB      = syscall.NewCallback(wndProc)
)

func loadIconFile(name string, data []byte) uintptr {
	path := filepath.Join(configDir, name)
	os.WriteFile(path, data, 0o644)
	const IMAGE_ICON, LR_LOADFROMFILE, LR_DEFAULTSIZE = 1, 0x10, 0x40
	h, _, _ := pLoadImageW.Call(0, uintptr(unsafe.Pointer(utf16Ptr(path))), IMAGE_ICON, 0, 0, LR_LOADFROMFILE|LR_DEFAULTSIZE)
	return h
}

func createTrayWindow() {
	hInst, _, _ := pGetModuleHandleW.Call(0)
	cls := utf16Ptr("MouseForgeTray")
	wc := WNDCLASSEXW{LpfnWndProc: wndProcCB, HInstance: hInst, LpszClassName: cls}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	trayHwnd, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(utf16Ptr("MouseForge Tray"))),
		0, 0, 0, 0, 0, 0, 0, hInst, 0)
	taskbarCreated, _, _ = pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16Ptr("TaskbarCreated"))))
	trayIconOn = loadIconFile("icon.ico", iconOn)
	trayIconOff = loadIconFile("icon_off.ico", iconOff)
	trayNotify(NIM_ADD)
}

func trayData() NOTIFYICONDATAW {
	var nid NOTIFYICONDATAW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = trayHwnd
	nid.UID = 1
	nid.UFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP
	nid.UCallbackMessage = WM_TRAY
	tip := tr("MouseForge — on", "MouseForge — ligado")
	nid.HIcon = trayIconOn
	if c := active.Load(); c != nil && !c.enabled {
		tip = tr("MouseForge — paused", "MouseForge — pausado")
		nid.HIcon = trayIconOff
	}
	copy(nid.SzTip[:127], syscall.StringToUTF16(tip))
	return nid
}

func trayNotify(op uintptr) {
	nid := trayData()
	pShellNotifyIconW.Call(op, uintptr(unsafe.Pointer(&nid)))
}

// updateTray can be called from any goroutine.
func updateTray() {
	if trayHwnd != 0 {
		pPostMessageW.Call(trayHwnd, WM_UPDATETRAY, 0, 0)
	}
}

func showTrayMenu() {
	menu, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(menu)
	const MF_STRING, MF_CHECKED, MF_SEPARATOR = 0x0, 0x8, 0x800
	toggleFlags := uintptr(MF_STRING)
	if c := active.Load(); c != nil && c.enabled {
		toggleFlags |= MF_CHECKED
	}
	pAppendMenuW.Call(menu, MF_STRING, idOpen, uintptr(unsafe.Pointer(utf16Ptr(tr("Open MouseForge", "Abrir MouseForge")))))
	pAppendMenuW.Call(menu, toggleFlags, idToggle, uintptr(unsafe.Pointer(utf16Ptr(tr("Remapping enabled", "Remapeamento ativado")))))
	pAppendMenuW.Call(menu, MF_SEPARATOR, 0, 0)
	pAppendMenuW.Call(menu, MF_STRING, idExit, uintptr(unsafe.Pointer(utf16Ptr(tr("Exit", "Sair")))))
	var pt POINT
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(trayHwnd)
	const TPM_RETURNCMD, TPM_RIGHTBUTTON = 0x100, 0x2
	cmd, _, _ := pTrackPopupMenu.Call(menu, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, trayHwnd, 0)
	switch cmd {
	case idOpen:
		go openUI()
	case idToggle:
		c := getConfig()
		c.Enabled = !c.Enabled
		setConfig(c, true)
	case idExit:
		pDestroyWindow.Call(trayHwnd)
	}
}

func wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch {
	case msg == WM_TRAY:
		switch lParam & 0xFFFF {
		case WM_LBUTTONUP:
			go openUI()
		case WM_RBUTTONUP:
			showTrayMenu()
		}
		return 0
	case msg == WM_UPDATETRAY:
		trayNotify(NIM_MODIFY)
		return 0
	case msg == WM_OPENUI:
		go openUI()
		return 0
	case taskbarCreated != 0 && msg == taskbarCreated:
		trayNotify(NIM_ADD) // Explorer restarted
		return 0
	case msg == WM_DESTROY:
		trayNotify(NIM_DELETE)
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func messageLoop() {
	var msg MSG
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
