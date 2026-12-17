// Home TV for PC.
// A tiny local server that shows the Home TV screen in its own window
// (Microsoft Edge / Chrome "app" window) and passes TV streams through,
// so channels that block normal browsers still play.
package main

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web
var webFS embed.FS

const version = "6"

const (
	listenAddr = "127.0.0.1:17878"
	appURL     = "http://" + listenAddr + "/"
	defaultUA  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
)

var (
	lastSeen atomic.Int64
	uriAttr  = regexp.MustCompile(`URI="([^"]*)"`)
	client   = &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           icyDial, // also understands old radio servers ("ICY 200 OK")
			TLSHandshakeTimeout:   12 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
		},
	}
)

func main() {
	if len(os.Args) > 3 && os.Args[1] == "--check-all" { // used by GitHub, see checkall.go
		runCheckAll(os.Args[2], os.Args[3])
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "--live" { // used by GitHub, see live.go
		runLive(os.Args[2])
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "--feeds" { // used by GitHub, see feeds.go
		buildFeeds(os.Args[2])
		return
	}
	updated := len(os.Args) > 1 && os.Args[1] == "--updated"
	go removeOldCopy()
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		if runningVersion() == versionString() {
			// Same version already running: just open another window.
			openWindow()
			return
		}
		// An older Home TV is still running: close it and take over.
		stopOldCopy()
		for i := 0; i < 40 && err != nil; i++ {
			time.Sleep(250 * time.Millisecond)
			ln, err = net.Listen("tcp", listenAddr)
		}
		if err != nil {
			openWindow()
			return
		}
	}
	sub, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(sub))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("/config.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-cache")
		io.WriteString(w, "window.HOMETV_PLATFORM='pc';\n")
	})
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		touch()
		pinged.Store(true)
		io.WriteString(w, "hometv")
	})
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, versionString())
	})
	mux.HandleFunc("/api/update/check", updateCheckHandler)
	mux.HandleFunc("/api/update/install", updateInstallHandler)
	mux.HandleFunc("/api/update/status", updateStatusHandler)
	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "bye")
		go func() { time.Sleep(200 * time.Millisecond); os.Exit(0) }()
	})
	mux.HandleFunc("/api/check", checkHandler)
	mux.HandleFunc("/api/yt", ytHandler)
	mux.HandleFunc("/api/fetch", fetchHandler)
	mux.HandleFunc("/proxy", proxyHandler)

	go (&http.Server{Handler: mux}).Serve(ln)
	touch()
	if updated {
		// After an update the open window reloads by itself; open one only if it doesn't come back.
		go func() {
			time.Sleep(20 * time.Second)
			if !pinged.Load() {
				openWindow()
			}
		}()
	} else {
		openWindow()
	}

	// Close by itself a little while after the window is closed.
	for {
		time.Sleep(15 * time.Second)
		if time.Now().Unix()-lastSeen.Load() > 150 {
			os.Exit(0)
		}
	}
}

func touch() { lastSeen.Store(time.Now().Unix()) }

func okURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, false
	}
	return u, true
}

// fetchHandler downloads a playlist (.m3u) for the screen.
func fetchHandler(w http.ResponseWriter, r *http.Request) {
	touch()
	u, ok := okURL(r.URL.Query().Get("u"))
	if !ok {
		http.Error(w, "bad link", http.StatusBadRequest)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
	req.Header.Set("User-Agent", defaultUA)
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		http.Error(w, resp.Status, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, io.LimitReader(resp.Body, 60<<20))
}

// proxyHandler passes a stream through. HLS playlists are rewritten so every
// segment also goes through here (with the right User-Agent / Referer).
func proxyHandler(w http.ResponseWriter, r *http.Request) {
	touch()
	q := r.URL.Query()
	u, ok := okURL(q.Get("u"))
	if !ok {
		http.Error(w, "bad link", http.StatusBadRequest)
		return
	}
	ref := q.Get("ref")
	req, _ := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
	setHeaders(req, q.Get("ua"), ref)
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	final := resp.Request.URL
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	isPlaylist := looksLikePlaylist(resp.Header.Get("Content-Type"), final, br)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if isPlaylist && resp.StatusCode < 400 {
		body, _ := io.ReadAll(io.LimitReader(br, 20<<20))
		body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, rewritePlaylist(string(body), final, q.Get("ua"), ref))
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, br)
}

func setHeaders(req *http.Request, ua, ref string) {
	if ua == "" {
		ua = defaultUA
	}
	req.Header.Set("User-Agent", ua)
	if ref != "" {
		req.Header.Set("Referer", ref)
		if ru, err := url.Parse(ref); err == nil && ru.Host != "" {
			req.Header.Set("Origin", ru.Scheme+"://"+ru.Host)
		}
	}
}

func looksLikePlaylist(ct string, u *url.URL, br *bufio.Reader) bool {
	ct = strings.ToLower(ct)
	p := strings.ToLower(u.Path)
	if strings.Contains(ct, "mpegurl") || strings.HasSuffix(p, ".m3u8") || strings.HasSuffix(p, ".m3u") {
		return true
	}
	if strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/") {
		return false
	}
	head, _ := br.Peek(10)
	return bytes.HasPrefix(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), []byte("#EXTM3U"))
}

// ---------- channel health check ----------

type checkReq struct {
	U   string `json:"u"`
	UA  string `json:"ua"`
	Ref string `json:"ref"`
}

type checkRes struct {
	OK bool `json:"ok"`
	H  int  `json:"h"`  // best picture height found (1080 = Full HD), 0 = unknown
	Ms int  `json:"ms"` // how long the check took
}

// checkHandler tests many channels at once: POST [{u,ua,ref},...] -> [{ok,h,ms},...]
func checkHandler(w http.ResponseWriter, r *http.Request) {
	touch()
	var reqs []checkReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&reqs); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(reqs) > 200 {
		reqs = reqs[:200]
	}
	res := make([]checkRes, len(reqs))
	sem := make(chan struct{}, 32)
	var wg sync.WaitGroup
	for i := range reqs {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			res[i] = probe(r.Context(), reqs[i])
		}(i)
	}
	wg.Wait()
	// If everything failed, maybe the internet is down: don't call all channels broken.
	if len(res) >= 5 && !anyOK(res) && !online() {
		http.Error(w, "offline", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

func anyOK(res []checkRes) bool {
	for _, r := range res {
		if r.OK {
			return true
		}
	}
	return false
}

func online() bool {
	c := http.Client{Timeout: 8 * time.Second}
	for _, u := range []string{"https://www.gstatic.com/generate_204", "http://www.msftconnecttest.com/connecttest.txt", "https://iptv-org.github.io/"} {
		if resp, err := c.Get(u); err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return true
			}
		}
	}
	return false
}

var resolutionRe = regexp.MustCompile(`RESOLUTION=\d+x(\d+)`)

// probe checks a channel the way a player would: opens the playlist,
// picks a quality, opens that, and downloads the start of the first video piece.
func probe(parent context.Context, c checkReq) checkRes {
	start := time.Now()
	if isYT(c.U) {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		if resolveYT(ctx, c.U) != "" {
			return checkRes{OK: true, Ms: int(time.Since(start).Milliseconds())}
		}
		return checkRes{OK: false}
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	fail := checkRes{OK: false}
	u, ok := okURL(c.U)
	if !ok {
		return fail
	}
	body, final, isPl, err := probeGet(ctx, u.String(), c, 2<<20, "")
	if err != nil {
		return fail
	}
	if !isPl { // a plain video stream that is sending data
		return checkRes{OK: true, Ms: int(time.Since(start).Milliseconds())}
	}
	text := string(body)
	height := 0
	if strings.Contains(text, "#EXT-X-STREAM-INF") {
		lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
		first := ""
		for i := 0; i < len(lines); i++ {
			l := strings.TrimSpace(lines[i])
			if !strings.HasPrefix(l, "#EXT-X-STREAM-INF") {
				continue
			}
			if m := resolutionRe.FindStringSubmatch(l); m != nil {
				if h, _ := strconv.Atoi(m[1]); h > height {
					height = h
				}
			}
			for j := i + 1; j < len(lines); j++ {
				n := strings.TrimSpace(lines[j])
				if n != "" && !strings.HasPrefix(n, "#") {
					if first == "" {
						first = n
					}
					break
				}
			}
		}
		if first == "" {
			return fail
		}
		vu, err := final.Parse(first)
		if err != nil {
			return fail
		}
		body, final, isPl, err = probeGet(ctx, vu.String(), c, 2<<20, "")
		if err != nil || !isPl {
			return fail
		}
		text = string(body)
	}
	// Protected (DRM) channels can't be played.
	if strings.Contains(text, "SAMPLE-AES") || strings.Contains(text, "skd://") || strings.Contains(text, "urn:uuid:") {
		return fail
	}
	seg := ""
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			seg = l
			break
		}
	}
	if seg == "" {
		return fail
	}
	su, err := final.Parse(seg)
	if err != nil {
		return fail
	}
	if _, _, _, err = probeGet(ctx, su.String(), c, 4096, "bytes=0-4095"); err != nil {
		return fail
	}
	return checkRes{OK: true, H: height, Ms: int(time.Since(start).Milliseconds())}
}

func probeGet(ctx context.Context, raw string, c checkReq, limit int64, rng string) ([]byte, *url.URL, bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, nil, false, err
	}
	setHeaders(req, c.UA, c.Ref)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, nil, false, errors.New(resp.Status)
	}
	br := bufio.NewReaderSize(resp.Body, 16<<10)
	isPl := looksLikePlaylist(resp.Header.Get("Content-Type"), resp.Request.URL, br)
	if !isPl && limit > 16<<10 {
		limit = 16 << 10 // a live audio/video stream never ends: a small piece is enough
	}
	data, _ := io.ReadAll(io.LimitReader(br, limit))
	if len(data) == 0 {
		return nil, nil, false, errors.New("empty")
	}
	if isPl && !bytes.Contains(data[:min(len(data), 64)], []byte("#EXTM3U")) {
		return nil, nil, false, errors.New("not a playlist")
	}
	return data, resp.Request.URL, isPl, nil
}

// ---------- replacing an older running copy ----------

func runningVersion() string {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(appURL + "api/version")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "old"
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 32))
	return strings.TrimSpace(string(b))
}

func stopOldCopy() {
	c := http.Client{Timeout: 2 * time.Second}
	if resp, err := c.Get(appURL + "api/quit"); err == nil {
		ok := resp.StatusCode == 200
		resp.Body.Close()
		if ok {
			return
		}
	}
	killPortOwner() // very first versions had no "quit" button
}

func rewritePlaylist(body string, base *url.URL, ua, ref string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			if strings.Contains(t, `URI="`) {
				lines[i] = uriAttr.ReplaceAllStringFunc(t, func(m string) string {
					return `URI="` + wrap(base, m[5:len(m)-1], ua, ref) + `"`
				})
			}
			continue
		}
		lines[i] = wrap(base, t, ua, ref)
	}
	return strings.Join(lines, "\n")
}

func wrap(base *url.URL, s, ua, ref string) string {
	u, err := base.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return s // e.g. data: or skd: keys stay as they are
	}
	out := "/proxy?u=" + url.QueryEscape(u.String())
	if ua != "" {
		out += "&ua=" + url.QueryEscape(ua)
	}
	if ref != "" {
		out += "&ref=" + url.QueryEscape(ref)
	}
	return out
}

// openWindow shows the app in its own window, without browser tabs or address bar.
func openWindow() {
	switch runtime.GOOS {
	case "windows":
		pf, pf86, local := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")
		candidates := []string{
			filepath.Join(pf86, `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(pf, `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(pf, `Google\Chrome\Application\chrome.exe`),
			filepath.Join(pf86, `Google\Chrome\Application\chrome.exe`),
			filepath.Join(local, `Google\Chrome\Application\chrome.exe`),
		}
		profile := filepath.Join(local, "HomeTV", "window")
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				cmd := exec.Command(c, "--app="+appURL, "--user-data-dir="+profile,
					"--no-first-run", "--no-default-browser-check", "--window-size=1280,780",
					"--autoplay-policy=no-user-gesture-required")
				hideConsole(cmd)
				if cmd.Start() == nil {
					return
				}
			}
		}
		exec.Command("rundll32", "url.dll,FileProtocolHandler", appURL).Start()
	case "darwin":
		exec.Command("open", appURL).Start()
	default:
		exec.Command("xdg-open", appURL).Start()
	}
}
