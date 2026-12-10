package main

// Latest full episodes / recipes / highlights from official YouTube channels.
// GitHub runs this together with the channel check and publishes feeds.json.
// The apps only download that small file (nothing heavy on the TV).

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type feedSource struct {
	Tab     string // "pk" or "in": which list it appears in
	Group   string // category inside that list
	Name    string // official channel name (also used to find it)
	Handles string // YouTube @handles to try first, comma separated
	Max     int    // how many latest videos to keep
	Filter  string // "episodes": keep only drama episodes
}

var feedSources = []feedSource{
	// Pakistani dramas: full episodes
	{"pk", "Dramas", "HUM TV", "@HUMTV,@humtvpakistan,@HUMTVofficial,@humtvpk", 15, "episodes"},
	{"pk", "Dramas", "ARY Digital", "@ARYDigitalasia,@ARYDigital", 15, "episodes"},
	{"pk", "Dramas", "HAR PAL GEO", "@HarPalGeo", 15, "episodes"},
	{"pk", "Dramas", "Green TV Entertainment", "@GreenTVEntertainment", 12, "episodes"},
	{"pk", "Dramas", "Express TV", "@ExpressTVGtv,@expresstv", 12, "episodes"},
	{"pk", "Dramas", "A-Plus Entertainment", "@APlusEntertainment,@aplusofficial", 10, "episodes"},
	{"pk", "Dramas", "TV One", "@TVOnePakistan,@tvonepk", 10, "episodes"},
	{"pk", "Dramas", "Aaj Entertainment", "@AajEntertainment", 10, "episodes"},
	{"pk", "Dramas", "PTV Home", "@PTVHomeOfficial,@ptvhome", 10, "episodes"},
	// Pakistani cooking
	{"pk", "Cooking", "Masala TV", "@MasalaTVRecipes,@masalatv", 12, ""},
	{"pk", "Cooking", "Food Fusion", "@FoodFusion", 12, ""},
	{"pk", "Cooking", "Kitchen With Amna", "@KitchenWithAmna", 10, ""},
	{"pk", "Cooking", "Cooking with Shireen", "@CookingwithShireen", 8, ""},
	// Pakistani sports: highlights
	{"pk", "Sports", "Pakistan Cricket", "@TheRealPCB,@pakistancricket", 12, ""},
	{"pk", "Sports", "PTV Sports", "@PTVSportsOfficial,@ptvsports", 10, ""},
	{"pk", "Sports", "Geo Super", "@GeoSuper", 8, ""},
	{"pk", "Sports", "A Sports", "@ASportsHD,@asports", 8, ""},
	// Indian cooking and sports
	{"in", "Cooking", "Ranveer Brar", "@RanveerBrar", 10, ""},
	{"in", "Cooking", "Kabita's Kitchen", "@KabitasKitchen", 10, ""},
	{"in", "Cooking", "Hebbars Kitchen", "@HebbarsKitchen", 10, ""},
	{"in", "Cooking", "Sanjeev Kapoor Khazana", "@SanjeevKapoorKhazana", 10, ""},
	{"in", "Sports", "BCCI", "@BCCI", 10, ""},
}

type feedItem struct {
	Tab   string `json:"tab"`
	Group string `json:"group"`
	Ch    string `json:"ch"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Pub   string `json:"pub"`
}

var (
	canonChRe     = regexp.MustCompile(`<link rel="canonical" href="https://www\.youtube\.com/channel/(UC[\w-]{22})"`)
	channelIDRe   = regexp.MustCompile(`"externalId":"(UC[\w-]{22})"`)
	chRendererRe  = regexp.MustCompile(`"channelRenderer":\{"channelId":"(UC[\w-]{22})","title":\{"simpleText":"((?:[^"\\]|\\.)*)"`)
	rssEntryRe    = regexp.MustCompile(`(?s)<entry>(.*?)</entry>`)
	rssChTitleRe  = regexp.MustCompile(`(?s)<author>\s*<name>(.*?)</name>`)
	rssVideoIDRe  = regexp.MustCompile(`<yt:videoId>([\w-]{11})</yt:videoId>`)
	rssTitleRe    = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	rssLinkRe     = regexp.MustCompile(`<link rel="alternate" href="([^"]+)"`)
	rssPubRe      = regexp.MustCompile(`<published>([^<]+)</published>`)
	notEpisodeRe  = regexp.MustCompile(`(?i)teaser|promo|\bost\b|behind the scenes|\bbts\b|#shorts|trailer|review|reaction|making of`)
	episodeHintRe = regexp.MustCompile(`(?i)episode|\bep\s?\.?\s?\d|\bepi\b|last episode|mega episode|قسط`)
)

// sameChannel: is the YouTube channel's real name the official one we want?
func sameChannel(real, want string) bool {
	r, w := norm(real), norm(want)
	return r != "" && w != "" && (strings.Contains(r, w) || strings.Contains(w, r))
}

// channelName reads a channel's real name from its feed.
func channelName(ctx context.Context, id string) string {
	page := ytGet(ctx, "https://www.youtube.com/feeds/videos.xml?channel_id="+id)
	if m := rssChTitleRe.FindStringSubmatch(page); m != nil {
		return html.UnescapeString(strings.TrimSpace(m[1]))
	}
	return ""
}

// findChannelID: from the @handle page, else from YouTube's channel search.
// Every candidate must carry the official name (an @handle can belong to someone else).
func findChannelID(ctx context.Context, s feedSource) string {
	for _, h := range strings.Split(s.Handles, ",") {
		h = strings.TrimPrefix(strings.TrimSpace(h), "@")
		if h == "" {
			continue
		}
		page := ytGet(ctx, "https://www.youtube.com/@"+url.PathEscape(h))
		id := ""
		if m := canonChRe.FindStringSubmatch(page); m != nil {
			id = m[1]
		} else if m := channelIDRe.FindStringSubmatch(page); m != nil {
			id = m[1]
		}
		if id == "" {
			continue
		}
		if real := channelName(ctx, id); sameChannel(real, s.Name) {
			return id
		} else {
			fmt.Printf("feed: %q: @%s is %q, not the official channel\n", s.Name, h, real)
		}
	}
	page := ytGet(ctx, "https://www.youtube.com/results?search_query="+url.QueryEscape(s.Name)+"&sp=EgIQAg%253D%253D")
	want := norm(s.Name)
	for _, m := range chRendererRe.FindAllStringSubmatch(page, 20) {
		var title string
		if json.Unmarshal([]byte(`"`+m[2]+`"`), &title) != nil {
			title = m[2]
		}
		if n := norm(title); n == want || strings.HasPrefix(n, want) || sameChannel(title, s.Name) {
			return m[1]
		}
	}
	return ""
}


func latestVideos(ctx context.Context, s feedSource, channelID string) []feedItem {
	// "UULF..." = the channel's full-length videos only (no Shorts, no live); falls back to all uploads
	page := ytGet(ctx, "https://www.youtube.com/feeds/videos.xml?playlist_id=UULF"+strings.TrimPrefix(channelID, "UC"))
	if !strings.Contains(page, "<entry>") {
		page = ytGet(ctx, "https://www.youtube.com/feeds/videos.xml?channel_id="+channelID)
	}
	if m := rssChTitleRe.FindStringSubmatch(page); m != nil {
		fmt.Printf("feed: %q is YouTube channel %q\n", s.Name, html.UnescapeString(strings.TrimSpace(m[1])))
	}
	var out []feedItem
	for _, e := range rssEntryRe.FindAllStringSubmatch(page, -1) {
		body := e[1]
		id := rssVideoIDRe.FindStringSubmatch(body)
		title := rssTitleRe.FindStringSubmatch(body)
		if id == nil || title == nil {
			continue
		}
		if l := rssLinkRe.FindStringSubmatch(body); l != nil && strings.Contains(l[1], "/shorts/") {
			continue // skip Shorts
		}
		t := strings.TrimSpace(html.UnescapeString(title[1]))
		if s.Filter == "episodes" && (notEpisodeRe.MatchString(t) || !episodeHintRe.MatchString(t)) {
			fmt.Printf("feed: %s skipped: %s\n", s.Name, t)
			continue
		}
		pub := ""
		if p := rssPubRe.FindStringSubmatch(body); p != nil {
			pub = p[1]
		}
		out = append(out, feedItem{Tab: s.Tab, Group: s.Group, Ch: s.Name, ID: id[1], Title: t, Pub: pub})
		if len(out) >= s.Max {
			break
		}
	}
	return out
}

func buildFeeds(outPath string) {
	var mu sync.Mutex
	var items []feedItem
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, s := range feedSources {
		wg.Add(1)
		sem <- struct{}{}
		go func(s feedSource) {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			id := findChannelID(ctx, s)
			if id == "" {
				fmt.Println("feed: channel not found:", s.Name)
				return
			}
			v := latestVideos(ctx, s, id)
			fmt.Printf("feed: %s (%s): %d videos\n", s.Name, id, len(v))
			mu.Lock()
			items = append(items, v...)
			mu.Unlock()
		}(s)
	}
	wg.Wait()
	// newest first
	sort.SliceStable(items, func(i, j int) bool { return items[i].Pub > items[j].Pub })
	f, err := os.Create(outPath)
	if err != nil {
		fmt.Println(err)
		return
	}
	json.NewEncoder(f).Encode(map[string]any{"t": time.Now().Unix(), "items": items})
	f.Close()
	fmt.Println("feeds:", len(items), "videos")
}
