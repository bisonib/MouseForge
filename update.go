//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

// Where new versions are published. MouseForge asks GitHub for the newest
// release; when there is one it asks the user, and on "Yes" downloads the new
// MouseForge.exe from that release, swaps it in place of the running one and
// restarts (see installUpdate). It only ever downloads from this project's releases.
const (
	repoOwner = "bisonib"
	repoName  = "MouseForge"
	repoURL   = "https://github.com/" + repoOwner + "/" + repoName
)

type updateInfo struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	URL       string `json:"url"`
	Available bool   `json:"available"`
	asset     string // download address of MouseForge.exe (or .zip) in the release
	digest    string // "sha256:…" GitHub reports for that file, if any
}

var (
	updMu      sync.Mutex
	updCached  *updateInfo
	updChecked time.Time
)

func updateChecksOn() bool {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return cfg.UpdateCheck == nil || *cfg.UpdateCheck
}

// versionParts turns "v1.12.3" into [1 12 3].
func versionParts(v string) [3]int {
	var out [3]int
	for i, p := range strings.SplitN(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".", 3) {
		n, _ := strconv.Atoi(strings.TrimFunc(p, func(r rune) bool { return r < '0' || r > '9' }))
		out[i] = n
	}
	return out
}

func newerThan(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func checkForUpdate() updateInfo {
	info := updateInfo{Current: appVersion}
	if !updateChecksOn() {
		return info
	}
	updMu.Lock()
	defer updMu.Unlock()
	if updCached != nil && time.Since(updChecked) < 6*time.Hour {
		return *updCached
	}
	client := &http.Client{Timeout: 8 * time.Second}
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/"+repoOwner+"/"+repoName+"/releases/latest", nil)
	req.Header.Set("User-Agent", "MouseForge/"+appVersion)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return info
	}
	defer resp.Body.Close()
	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&rel) != nil || rel.TagName == "" {
		return info
	}
	info.Latest = strings.TrimPrefix(rel.TagName, "v")
	info.URL = rel.HTMLURL
	info.Available = newerThan(rel.TagName, appVersion)
	for _, want := range []string{"mouseforge.exe", "mouseforge.zip"} { // prefer the plain exe
		for _, a := range rel.Assets {
			if info.asset == "" && strings.ToLower(a.Name) == want {
				info.asset, info.digest = a.URL, a.Digest
			}
		}
	}
	updCached, updChecked = &info, time.Now()
	return info
}

// openProjectPage opens a page of the MouseForge GitHub project in the browser.
// Anything outside the project is refused.
func openProjectPage(url string) bool {
	if url != repoURL && !strings.HasPrefix(url, repoURL+"/") {
		return false
	}
	return shellExecute(url, "")
}

// ---- automatic update ----

var (
	updAsked    string // version the user was already asked about in this run
	updRunning  sync.Mutex
	updatePopup sync.Mutex
)

// updateWatcher checks for a new version shortly after start and then every
// few hours, and asks the user (once per version per run) whether to update now.
func updateWatcher() {
	time.Sleep(15 * time.Second)
	for {
		promptForUpdate()
		time.Sleep(6 * time.Hour)
	}
}

func promptForUpdate() {
	if !updatePopup.TryLock() {
		return
	}
	defer updatePopup.Unlock()
	info := checkForUpdate()
	if !info.Available || info.asset == "" || updAsked == info.Latest {
		return
	}
	updAsked = info.Latest
	text := tr(
		fmt.Sprintf("A new version of MouseForge is available: %s (you have %s).\n\nUpdate now? It takes a few seconds and MouseForge restarts by itself. Your settings are kept.", info.Latest, info.Current),
		fmt.Sprintf("Uma nova versão do MouseForge está disponível: %s (você tem a %s).\n\nAtualizar agora? Leva alguns segundos e o MouseForge reinicia sozinho. Suas configurações continuam.", info.Latest, info.Current))
	const MB_YESNO, MB_ICONQUESTION, MB_SETFOREGROUND, MB_TOPMOST, IDYES = 0x4, 0x20, 0x10000, 0x40000, 6
	r, _, _ := pMessageBoxW.Call(0, uintptr(unsafe.Pointer(utf16Ptr(text))), uintptr(unsafe.Pointer(utf16Ptr(tr("MouseForge update", "Atualização do MouseForge")))), MB_YESNO|MB_ICONQUESTION|MB_SETFOREGROUND|MB_TOPMOST)
	if r == IDYES {
		runUpdate(info)
	}
}

// runUpdate installs the update, or explains what went wrong and opens the
// download page so the user can still get it by hand.
func runUpdate(info updateInfo) {
	if err := installUpdate(info); err != nil {
		messageBox(tr("MouseForge couldn't update itself:\n", "O MouseForge não conseguiu se atualizar:\n")+err.Error()+
			tr("\n\nThe download page will open so you can get the new version by hand.", "\n\nA página de download vai abrir para você baixar a versão nova manualmente."), "MouseForge")
		openProjectPage(info.URL)
	}
}

// installUpdate downloads the new exe, checks it, puts it in place of the
// running one (Windows allows renaming a running exe), starts it and quits.
func installUpdate(info updateInfo) error {
	if !updRunning.TryLock() {
		return nil // already updating
	}
	defer updRunning.Unlock()
	if !strings.HasPrefix(info.asset, repoURL+"/releases/download/") {
		return errors.New(tr("the release has no MouseForge.exe to download", "a versão nova não tem um MouseForge.exe para baixar"))
	}
	data, err := download(info.asset)
	if err != nil {
		return err
	}
	if want, ok := strings.CutPrefix(info.digest, "sha256:"); ok {
		sum := sha256.Sum256(data)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), want) {
			return errors.New(tr("the download was damaged (checksum doesn't match)", "o download veio corrompido (a verificação não bate)"))
		}
	}
	if strings.HasSuffix(strings.ToLower(info.asset), ".zip") {
		if data, err = exeFromZip(data); err != nil {
			return err
		}
	}
	if len(data) < 1<<20 || !bytes.HasPrefix(data, []byte("MZ")) {
		return errors.New(tr("the downloaded file isn't a valid program", "o arquivo baixado não é um programa válido"))
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	newPath, oldPath := self+".new", self+".old"
	os.Remove(oldPath)
	if err := os.WriteFile(newPath, data, 0o755); err != nil {
		return errors.New(tr("Windows didn't allow saving the new version next to MouseForge.exe (", "o Windows não deixou salvar a versão nova ao lado do MouseForge.exe (") + err.Error() + ")")
	}
	if err := os.Rename(self, oldPath); err != nil {
		os.Remove(newPath)
		return err
	}
	if err := os.Rename(newPath, self); err != nil {
		os.Rename(oldPath, self) // put the old one back
		os.Remove(newPath)
		return err
	}

	// Close the settings window (the new copy opens a fresh one), start the new copy, quit.
	args := "--updated"
	if h, _, _ := pFindWindowW.Call(0, uintptr(unsafe.Pointer(utf16Ptr("MouseForge")))); h != 0 {
		pPostMessageW.Call(h, WM_CLOSE, 0, 0)
	} else {
		args += " --tray"
	}
	if !shellExecute(self, args) {
		os.Rename(self, newPath)
		os.Rename(oldPath, self)
		os.Remove(newPath)
		return errors.New(tr("the new version couldn't be started", "não foi possível abrir a versão nova"))
	}
	pPostMessageW.Call(trayHwnd, WM_CLOSE, 0, 0)
	return nil
}

func download(url string) ([]byte, error) {
	client := &http.Client{Timeout: 2 * time.Minute}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "MouseForge/"+appVersion)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(tr("couldn't download (check your internet connection)", "não foi possível baixar (verifique sua internet)"))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf(tr("the download failed (error %d)", "o download falhou (erro %d)"), resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 100<<20))
}

func exeFromZip(data []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if strings.EqualFold(f.Name, "MouseForge.exe") {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(io.LimitReader(rc, 100<<20))
		}
	}
	return nil, errors.New(tr("MouseForge.exe wasn't found in the download", "o MouseForge.exe não foi encontrado no download"))
}

// cleanupOldVersion deletes the copy left behind by the last update.
// The old copy may still be closing, so it tries for a little while.
func cleanupOldVersion() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	os.Remove(self + ".new")
	for i := 0; i < 30; i++ {
		if err := os.Remove(self + ".old"); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(time.Second)
	}
}
