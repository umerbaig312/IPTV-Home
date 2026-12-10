package main

// Official YouTube live channels (Geo News, ARY News, ...).
// A channel is written as  yt:@handle1,@handle2|search words|official channel name
// We find the broadcast that is live right now, so it keeps working when the
// channel restarts its stream (which gives it a new video id).

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

type ytEntry struct {
	id   string
	when time.Time
}

var (
	ytCache       = map[string]ytEntry{}
	ytMu          sync.Mutex
	canonicalRe   = regexp.MustCompile(`<link rel="canonical" href="https://www\.youtube\.com/watch\?v=([\w-]{11})"`)
	videoRendRe   = regexp.MustCompile(`"videoRenderer":\{"videoId":"([\w-]{11})"`)
	ownerTextRe   = regexp.MustCompile(`"ownerText":\{"runs":\[\{"text":"((?:[^"\\]|\\.)*)"`)
	liveBadgeHint = []string{`"isLiveNow":true`, `"isLive":true`, `"style":"LIVE"`, `BADGE_STYLE_TYPE_LIVE_NOW`}
)

// "yt:" = a live channel, "ytv:ID" = one video (an episode, recipe, highlights)
func isYT(u string) bool { return strings.HasPrefix(u, "yt:") || strings.HasPrefix(u, "ytv:") }

// parseYT splits "yt:@a,@b|search words|Owner Name".
func parseYT(u string) (handles []string, query, owner string) {
	parts := strings.Split(strings.TrimPrefix(u, "yt:"), "|")
	for _, h := range strings.Split(parts[0], ",") {
		if h = strings.TrimSpace(h); h != "" {
			handles = append(handles, h)
		}
	}
	if len(parts) > 1 {
		query = strings.TrimSpace(parts[1])
	}
	if len(parts) > 2 {
		owner = strings.TrimSpace(parts[2])
	}
	return
}

// resolveYT returns the id of the live video for a yt: channel, or "".
func resolveYT(ctx context.Context, u string) string {
	if strings.HasPrefix(u, "ytv:") {
		return strings.TrimPrefix(u, "ytv:")
	}
	ytMu.Lock()
	if e, ok := ytCache[u]; ok && time.Since(e.when) < 20*time.Minute {
		ytMu.Unlock()
		return e.id
	}
	ytMu.Unlock()

	handles, query, owner := parseYT(u)
	id := ""
	for _, h := range handles {
		if id = liveFromHandle(ctx, h); id != "" {
			break
		}
	}
	if id == "" && query != "" {
		id = liveFromSearch(ctx, query, owner)
	}
	ytMu.Lock()
	ytCache[u] = ytEntry{id: id, when: time.Now()}
	ytMu.Unlock()
	return id
}

func ytGet(ctx context.Context, page string) string {
	req, err := http.NewRequestWithContext(ctx, "GET", page, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36")
	req.Header.Set("Accept-Language", "en-US,en;q=0.8")
	req.Header.Set("Cookie", "CONSENT=YES+1; SOCS=CAI")
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	return string(b)
}

// The /live page of a channel turns into the live video's page while it is live.
func liveFromHandle(ctx context.Context, handle string) string {
	h := strings.TrimPrefix(handle, "@")
	page := ytGet(ctx, "https://www.youtube.com/@"+url.PathEscape(h)+"/live")
	if page == "" {
		return ""
	}
	m := canonicalRe.FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	for _, hint := range liveBadgeHint {
		if strings.Contains(page, hint) {
			return m[1]
		}
	}
	return ""
}

// Search YouTube's "Live" results and take the first one from the official channel.
func liveFromSearch(ctx context.Context, query, owner string) string {
	page := ytGet(ctx, "https://www.youtube.com/results?search_query="+url.QueryEscape(query)+"&sp=EgJAAQ%253D%253D")
	if page == "" {
		return ""
	}
	want := norm(owner)
	locs := videoRendRe.FindAllStringSubmatchIndex(page, 25)
	for i, loc := range locs {
		id := page[loc[2]:loc[3]]
		end := len(page)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		block := page[loc[0]:end]
		if want == "" {
			return id
		}
		if om := ownerTextRe.FindStringSubmatch(block); om != nil {
			var name string
			if json.Unmarshal([]byte(`"`+om[1]+`"`), &name) != nil {
				name = om[1]
			}
			if n := norm(name); n == want || strings.HasPrefix(n, want) {
				return id
			}
		}
	}
	return ""
}

var accents = strings.NewReplacer("ü", "u", "ö", "o", "ä", "a", "é", "e", "è", "e", "á", "a", "í", "i", "ó", "o", "ú", "u", "ñ", "n", "ç", "c")

func norm(s string) string {
	s = accents.Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// /api/yt?u=yt:...  ->  {"id":"VIDEOID"} or 404
func ytHandler(w http.ResponseWriter, r *http.Request) {
	touch()
	u := r.URL.Query().Get("u")
	if !isYT(u) {
		http.Error(w, "bad", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	id := resolveYT(ctx, u)
	if id == "" {
		http.Error(w, "not live", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"id": id})
}
