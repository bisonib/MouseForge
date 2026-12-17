//go:build windows

// MouseForge — a modern mouse button remapper for Windows.
package main

import (
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

func init() {
	// Hooks and the tray window must live on one fixed OS thread with a message loop.
	runtime.LockOSThread()
}

func main() {
	justUpdated := false
	for _, a := range os.Args[1:] {
		if a == "--updated" {
			justUpdated = true
		}
	}
	mtx, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(utf16Ptr("Local\\MouseForgeSingleInstance"))))
	// Right after an update the old copy may still be closing: wait for it.
	for i := 0; justUpdated && err == syscall.Errno(183) && i < 100; i++ {
		pCloseHandle.Call(mtx)
		time.Sleep(200 * time.Millisecond)
		mtx, _, err = pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(utf16Ptr("Local\\MouseForgeSingleInstance"))))
	}
	if err == syscall.Errno(183) { // ERROR_ALREADY_EXISTS: already running → just open its window
		if h, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(utf16Ptr("MouseForgeTray"))), 0); h != 0 {
			pPostMessageW.Call(h, WM_OPENUI, 0, 0)
		}
		return
	}

	loadConfig()
	loadExePaths()
	go exePathsSaver()
	resetCursors()
	go worker()
	go func() { // forget cached process names now and then (process ids get reused)
		for range time.Tick(30 * time.Second) {
			exeCacheMu.Lock()
			exeCache = map[uint32]string{}
			exeCacheMu.Unlock()
		}
	}()

	if err := startServer(); err != nil {
		messageBox(tr("MouseForge could not start its settings window:\n", "O MouseForge não conseguiu abrir a janela de configurações:\n")+err.Error(), "MouseForge")
		return
	}
	if err := installHooks(); err != nil {
		messageBox(tr("MouseForge could not hook the mouse:\n", "O MouseForge não conseguiu acessar o mouse:\n")+err.Error(), "MouseForge")
		return
	}
	migrateStartup()
	if startupEnabled() {
		setStartup(true) // keep the path current if the exe was moved
	}
	createTrayWindow()
	go activeAppWatcher()
	go cleanupOldVersion()
	if justUpdated {
		go messageBox(tr("MouseForge was updated to version ", "O MouseForge foi atualizado para a versão ")+appVersion+".", "MouseForge")
	}
	go updateWatcher()

	startHidden := false
	for _, a := range os.Args[1:] {
		if a == "--tray" {
			startHidden = true
		}
	}
	if !startHidden {
		go func() {
			closeStaleUI() // we just started, so any open settings window is from an earlier run
			openUI()
		}()
	} else {
		go closeStaleUI()
	}
	messageLoop()
}
