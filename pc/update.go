package main

// Self-update from the owner's GitHub releases.
// The GitHub build sets buildNum (same number as the Android app's version).

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

var buildNum = "0" // replaced by the GitHub build: -ldflags "-X main.buildNum=N"

var releaseBase = func() string {
	if b := os.Getenv("HOMETV_RELEASE_BASE"); b != "" { // only for testing
		return b
	}
	return "https://github.com/umerbaig312/iptv-home/releases/latest/download/"
}()

type updState struct {
	State string `json:"state"` // idle, downloading, restarting, error
	Pct   int    `json:"pct"`
	Err   string `json:"err,omitempty"`
}

var (
	updMu  sync.Mutex
	upd    = updState{State: "idle"}
	pinged atomic.Bool
)

func currentBuild() int { n, _ := strconv.Atoi(buildNum); return n }

func versionString() string { return version + "." + buildNum }

func setUpd(s updState) { updMu.Lock(); upd = s; updMu.Unlock() }

// GET /api/update/check -> {"current":N,"latest":M,"name":"1.M"}
func updateCheckHandler(w http.ResponseWriter, r *http.Request) {
	touch()
	c := http.Client{Timeout: 15 * time.Second, Transport: client.Transport}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", releaseBase+"version.json", nil)
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := c.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	var v struct {
		VersionCode int    `json:"versionCode"`
		VersionName string `json:"versionName"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&v) != nil {
		http.Error(w, "no version info", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"current": currentBuild(), "latest": v.VersionCode, "name": v.VersionName})
}

// POST /api/update/install -> starts the update in the background
func updateInstallHandler(w http.ResponseWriter, r *http.Request) {
	touch()
	updMu.Lock()
	busy := upd.State == "downloading" || upd.State == "restarting"
	if !busy {
		upd = updState{State: "downloading"}
	}
	updMu.Unlock()
	if !busy {
		go doUpdate()
	}
	io.WriteString(w, "ok")
}

// GET /api/update/status
func updateStatusHandler(w http.ResponseWriter, r *http.Request) {
	touch()
	updMu.Lock()
	s := upd
	updMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s)
}

func doUpdate() {
	fail := func(err error) { setUpd(updState{State: "error", Err: err.Error()}) }
	exe, err := os.Executable()
	if err != nil {
		fail(err)
		return
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	dir := filepath.Dir(exe)
	tmp := filepath.Join(dir, "HomeTV.new.exe")
	f, err := os.Create(tmp)
	if err != nil {
		fail(errors.New("can't write next to HomeTV.exe; move it to Desktop or Documents"))
		return
	}

	resp, err := client.Get(releaseBase + "HomeTV.exe")
	if err != nil {
		f.Close()
		os.Remove(tmp)
		fail(err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		f.Close()
		os.Remove(tmp)
		fail(errors.New(resp.Status))
		return
	}
	total := resp.ContentLength
	var done int64
	buf := make([]byte, 64<<10)
	var head []byte
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if len(head) < 4 {
				head = append(head, buf[:n]...)
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(tmp)
				fail(werr)
				return
			}
			done += int64(n)
			if total > 0 {
				setUpd(updState{State: "downloading", Pct: int(done * 100 / total)})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(tmp)
			fail(rerr)
			return
		}
	}
	f.Close()
	magic := []byte("MZ") // a Windows program
	if runtime.GOOS != "windows" {
		magic = []byte("\x7fELF")
	}
	if done < 1<<20 || !bytes.HasPrefix(head, magic) {
		os.Remove(tmp)
		fail(errors.New("download was not a Windows program"))
		return
	}

	os.Chmod(tmp, 0o755) // needed on Mac/Linux; harmless on Windows

	// A running .exe can't be overwritten on Windows, but it can be renamed.
	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		os.Remove(tmp)
		fail(err)
		return
	}
	if err := os.Rename(tmp, exe); err != nil {
		os.Rename(old, exe)
		fail(err)
		return
	}
	setUpd(updState{State: "restarting", Pct: 100})

	cmd := exec.Command(exe, "--updated")
	cmd.Dir = dir
	hideConsole(cmd)
	if err := cmd.Start(); err != nil {
		os.Rename(exe, tmp)
		os.Rename(old, exe)
		fail(err)
		return
	}
	// The new copy asks this one to quit (/api/quit). Just in case:
	go func() { time.Sleep(40 * time.Second); os.Exit(0) }()
}

// removeOldCopy deletes the previous version left behind by an update.
func removeOldCopy() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	for i := 0; i < 20; i++ {
		if _, err := os.Stat(exe + ".old"); os.IsNotExist(err) {
			return
		}
		if os.Remove(exe+".old") == nil {
			return
		}
		time.Sleep(3 * time.Second)
	}
}
