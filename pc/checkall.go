package main

// "--check-all": run by GitHub every few hours. Tests every channel in the
// built-in lists (and the YouTube channels) and writes a small results file
// that the TV app downloads, so the TV never has to test channels itself.
//
//   HomeTV --check-all status.json web/index.html

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
)

var checkLists = []string{
	"https://iptv-org.github.io/iptv/countries/pk.m3u",
	"https://iptv-org.github.io/iptv/countries/in.m3u",
	"https://iptv-org.github.io/iptv/index.m3u",
}

// fnvHash must match the app's JavaScript (FNV-1a 32-bit over UTF-16 code units).
func fnvHash(s string) string {
	h := uint32(0x811c9dc5)
	for _, u := range utf16.Encode([]rune(s)) {
		h ^= uint32(u)
		h *= 0x01000193
	}
	return fmt.Sprintf("%08x", h)
}

// yt('Name', 'Group', '@handles'[, 'owner'[, 'search words']])
var ytLineRe = regexp.MustCompile(`yt\('((?:[^'\\]|\\.)*)',\s*'((?:[^'\\]|\\.)*)',\s*'((?:[^'\\]|\\.)*)'(?:,\s*'((?:[^'\\]|\\.)*)')?(?:,\s*'((?:[^'\\]|\\.)*)')?\)`)

func ytFromIndex(path string) []checkReq {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []checkReq
	for _, m := range ytLineRe.FindAllStringSubmatch(string(b), -1) {
		if m[1] == "' + name + '" {
			continue
		}
		full := m[0]
		name, handles := m[1], m[3]
		owner := name
		// owner given (even empty) when there is a 4th argument
		if strings.Count(full, "'")/2 >= 4 {
			owner = m[4]
		}
		q := m[5]
		if q == "" {
			q = name + " live"
		}
		out = append(out, checkReq{U: "yt:" + handles + "|" + q + "|" + owner})
	}
	return out
}

func parseM3UForCheck(text string) []checkReq {
	var out []checkReq
	var ua, ref string
	inEntry := false
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	attrRe := regexp.MustCompile(`([\w-]+)="([^"]*)"`)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case l == "":
		case strings.HasPrefix(l, "#EXTINF"):
			inEntry, ua, ref = true, "", ""
			for _, a := range attrRe.FindAllStringSubmatch(l, -1) {
				switch strings.ToLower(a[1]) {
				case "http-referrer", "http-referer":
					ref = a[2]
				case "http-user-agent":
					ua = a[2]
				}
			}
		case strings.HasPrefix(l, "#EXTVLCOPT:"):
			kv := strings.SplitN(strings.TrimPrefix(l, "#EXTVLCOPT:"), "=", 2)
			if len(kv) == 2 {
				switch strings.ToLower(kv[0]) {
				case "http-referrer", "http-referer":
					ref = kv[1]
				case "http-user-agent":
					ua = kv[1]
				}
			}
		case strings.HasPrefix(l, "#"):
		default:
			if inEntry && (strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")) {
				out = append(out, checkReq{U: l, UA: ua, Ref: ref})
			}
			inEntry = false
		}
	}
	return out
}

func runCheckAll(outPath, indexPath string) {
	start := time.Now()
	seen := map[string]bool{}
	var all []checkReq
	add := func(rs []checkReq) {
		for _, r := range rs {
			if !seen[r.U] {
				seen[r.U] = true
				all = append(all, r)
			}
		}
	}
	add(ytFromIndex(indexPath))
	lists := checkLists
	if l := os.Getenv("HOMETV_CHECK_LISTS"); l != "" { // only for testing
		lists = strings.Split(l, ",")
	}
	for _, u := range lists {
		resp, err := client.Get(u)
		if err != nil {
			fmt.Println("list failed:", u, err)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 60<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			fmt.Println("list failed:", u, resp.Status)
			continue
		}
		add(parseM3UForCheck(string(b)))
	}
	fmt.Println("channels to check:", len(all))

	ok := map[string]int{}
	var bad []string
	var mu sync.Mutex
	var done int64
	sem := make(chan struct{}, 96)
	var wg sync.WaitGroup
	for _, r := range all {
		wg.Add(1)
		sem <- struct{}{}
		go func(r checkReq) {
			defer wg.Done()
			defer func() { <-sem }()
			res := probe(context.Background(), r)
			mu.Lock()
			if res.OK {
				ok[fnvHash(r.U)] = res.H
			} else {
				bad = append(bad, fnvHash(r.U))
			}
			mu.Unlock()
			if n := atomic.AddInt64(&done, 1); n%500 == 0 {
				fmt.Println("checked", n)
			}
		}(r)
	}
	wg.Wait()
	out := map[string]any{"t": time.Now().Unix(), "ok": ok, "bad": bad}
	f, err := os.Create(outPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	json.NewEncoder(f).Encode(out)
	f.Close()
	fmt.Printf("done in %s: %d working, %d not working\n", time.Since(start).Round(time.Second), len(ok), len(bad))
}
