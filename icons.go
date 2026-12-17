//go:build windows

package main

import (
	"bytes"
	"image"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// App icons for the settings window: the icon of a program's .exe, as a PNG.
// Where an exe lives comes from its open windows, Windows' App Paths list, or the
// remembered paths in apppaths.json (see apppaths.go); otherwise the app gets a letter.

var (
	gdiDLL              = syscall.NewLazyDLL("gdi32.dll")
	pSHDefExtractIconW  = shell32.NewProc("SHDefExtractIconW")
	pGetIconInfo        = user32.NewProc("GetIconInfo")
	pDestroyIcon        = user32.NewProc("DestroyIcon")
	pGetDIBits          = gdiDLL.NewProc("GetDIBits")
	pDeleteObject       = gdiDLL.NewProc("DeleteObject")
	pCreateCompatibleDC = gdiDLL.NewProc("CreateCompatibleDC")
	pDeleteDC           = gdiDLL.NewProc("DeleteDC")
	pGetObjectW         = gdiDLL.NewProc("GetObjectW")

	iconMu    sync.Mutex
	iconCache = map[string][]byte{}
)

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type bitmap struct {
	Type       int32
	Width      int32
	Height     int32
	WidthBytes int32
	Planes     uint16
	BitsPixel  uint16
	Bits       uintptr
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

func appIconPNG(exe string) []byte {
	exe = strings.ToLower(strings.TrimSpace(exe))
	if exe == "" || strings.ContainsAny(exe, `\/`) {
		return nil
	}
	iconMu.Lock()
	if b, ok := iconCache[exe]; ok {
		iconMu.Unlock()
		return b
	}
	iconMu.Unlock()

	exeCacheMu.Lock()
	path := exePaths[exe]
	exeCacheMu.Unlock()
	if path == "" {
		runningApps() // looks at every open window, which fills in exePaths
		exeCacheMu.Lock()
		path = exePaths[exe]
		exeCacheMu.Unlock()
	}
	if path == "" {
		// Not open right now: ask Windows where it's installed (works for Chrome, Edge, Photoshop…).
		if path = registryAppPath(exe); path != "" {
			exeCacheMu.Lock()
			exePaths[exe] = path
			exeCacheMu.Unlock()
			exePathsDirty.Store(true)
		}
	}
	if path == "" {
		return nil // not found yet: try again another time
	}
	b := extractIconPNG(path, 48)
	iconMu.Lock()
	iconCache[exe] = b // nil too, so a file without an icon isn't retried every time
	iconMu.Unlock()
	return b
}

func extractIconPNG(path string, size int) []byte {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var hicon uintptr
	r, _, _ := pSHDefExtractIconW.Call(uintptr(unsafe.Pointer(utf16Ptr(path))), 0, 0, uintptr(unsafe.Pointer(&hicon)), 0, uintptr(size))
	if r != 0 || hicon == 0 {
		return nil
	}
	defer pDestroyIcon.Call(hicon)
	var ii iconInfo
	if ok, _, _ := pGetIconInfo.Call(hicon, uintptr(unsafe.Pointer(&ii))); ok == 0 {
		return nil
	}
	if ii.HbmMask != 0 {
		defer pDeleteObject.Call(ii.HbmMask)
	}
	if ii.HbmColor == 0 {
		return nil
	}
	defer pDeleteObject.Call(ii.HbmColor)
	var bm bitmap
	pGetObjectW.Call(ii.HbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	w, h := int(bm.Width), int(bm.Height)
	if w <= 0 || h <= 0 || w > 256 || h > 256 {
		return nil
	}
	hdc, _, _ := pCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return nil
	}
	defer pDeleteDC.Call(hdc)

	read := func(hbm uintptr) []byte {
		buf := make([]byte, w*h*4)
		hdr := make([]byte, 40+256*4) // BITMAPINFO with room for a colour table
		bih := (*bitmapInfoHeader)(unsafe.Pointer(&hdr[0]))
		*bih = bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
		if n, _, _ := pGetDIBits.Call(hdc, hbm, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&hdr[0])), 0); n == 0 {
			return nil
		}
		return buf
	}
	px := read(ii.HbmColor)
	if px == nil {
		return nil
	}
	hasAlpha := false
	for i := 3; i < len(px); i += 4 {
		if px[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var mask []byte
	if !hasAlpha && ii.HbmMask != 0 {
		mask = read(ii.HbmMask)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		b, g, r, a := px[i*4], px[i*4+1], px[i*4+2], px[i*4+3]
		if !hasAlpha {
			a = 255
			if mask != nil && mask[i*4] != 0 {
				a = 0
			}
		}
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = r, g, b, a
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}
