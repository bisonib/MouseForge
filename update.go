//go:build windows

package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Where new versions are published. The app only asks GitHub "what is the
// newest version?" — it never downloads or runs anything by itself. The
// Download button just opens the release page in your browser.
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
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&rel) != nil || rel.TagName == "" {
		return info
	}
	info.Latest = strings.TrimPrefix(rel.TagName, "v")
	info.URL = rel.HTMLURL
	info.Available = newerThan(rel.TagName, appVersion)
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
