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
	dramaClipRe   = regexp.MustCompile(`(?i)scene|moment|\bclip|recap|best of|highlight|funny|unforgettable|heart ?broken|reaction|#shorts|\bbts\b`)
	episodeHintRe = regexp.MustCompile(`(?i)episode|\bep\s?\.?\s?\d|\bepi\b|last episode|mega episode|قسط`)
)

// sameChannel: is the YouTube channel's real name the official one we want?
func sameChannel(real, want string) bool {
	r, w := norm(real), norm(want)
	// "Masala TV Recipes", "Chef Ranveer Brar", "TVONE PAKISTAN" are fine; "XpressTV" is not "Express TV"
	return r != "" && w != "" && (r == w || strings.HasPrefix(r, w) || strings.HasSuffix(r, w))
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
	for _, m := range chRendererRe.FindAllStringSubmatch(page, 20) {
		var title string
		if json.Unmarshal([]byte(`"`+m[2]+`"`), &title) != nil {
			title = m[2]
		}
		if sameChannel(title, s.Name) {
			return m[1]
		}
	}
	return ""
}

var (
	searchTitleRe = regexp.MustCompile(`"title":\{"runs":\[\{"text":"((?:[^"\\]|\\.)*)"`)
	lengthRe      = regexp.MustCompile(`"simpleText":"(\d+(?::\d{2}){1,2})"`)
	publishedRe   = regexp.MustCompile(`"publishedTimeText":\{"simpleText":"([^"]+)"`)
	agoRe         = regexp.MustCompile(`(\d+)\s+(second|minute|hour|day|week|month|year)s?\s+ago`)
)

func durationSecs(t string) int {
	n := 0
	for _, p := range strings.Split(t, ":") {
		v := 0
		fmt.Sscanf(p, "%d", &v)
		n = n*60 + v
	}
	return n
}

func agoSecs(t string) (int, bool) {
	m := agoRe.FindStringSubmatch(t)
	if m == nil {
		return 0, false
	}
	v := 0
	fmt.Sscanf(m[1], "%d", &v)
	unit := map[string]int{"second": 1, "minute": 60, "hour": 3600, "day": 86400, "week": 7 * 86400, "month": 30 * 86400, "year": 365 * 86400}[m[2]]
	return v * unit, true
}

// dramaEpisodes: drama channels upload many short clips every day, so their latest uploads are
// mostly clips. Instead, search inside the channel for "episode" and keep only full-length
// videos (15+ minutes) from the last 3 weeks, newest first.
func dramaEpisodes(ctx context.Context, s feedSource, channelID string) []feedItem {
	// 1) YouTube search sorted by upload date: newest first, with dates; only the official channel's videos
	sorted := ytGet(ctx, "https://www.youtube.com/results?search_query="+url.QueryEscape(s.Name+" episode")+"&sp=CAI%253D")
	if eps := parseEpisodes(sorted, s, true); len(eps) >= 3 {
		fmt.Printf("feed: %s: %d episodes from date-sorted search\n", s.Name, len(eps))
		return eps
	} else {
		fmt.Printf("feed: %s: date-sorted search gave %d (page %d KB)\n", s.Name, len(eps), len(sorted)/1024)
	}
	// 2) search inside the channel, then read each episode's real upload date from its own page
	cpage := ytGet(ctx, "https://www.youtube.com/channel/"+channelID+"/search?query=episode")
	cands := parseEpisodes(cpage, s, false)
	fmt.Printf("feed: %s: channel search page %d KB, %d full-length candidates\n", s.Name, len(cpage)/1024, len(cands))
	if len(cands) > 25 {
		cands = cands[:25]
	}
	type dated struct {
		it feedItem
		t  time.Time
	}
	var mu sync.Mutex
	var out []dated
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, c := range cands {
		wg.Add(1)
		sem <- struct{}{}
		go func(c feedItem) {
			defer wg.Done()
			defer func() { <-sem }()
			t, ok := uploadDate(ctx, c.ID)
			if !ok {
				fmt.Printf("feed: %s: no date found for %s\n", s.Name, c.ID)
				return
			}
			if time.Since(t) > 21*24*time.Hour {
				return
			}
			c.Pub = t.UTC().Format(time.RFC3339)
			mu.Lock()
			out = append(out, dated{c, t})
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	fmt.Printf("feed: %s: %d of %d candidates are from the last 3 weeks\n", s.Name, len(out), len(cands))
	sort.SliceStable(out, func(i, j int) bool { return out[i].t.After(out[j].t) })
	var res []feedItem
	for _, d := range out {
		res = append(res, d.it)
		if len(res) >= s.Max {
			break
		}
	}
	return res
}

var uploadDateRe = regexp.MustCompile(`"(?:publishDate|uploadDate)":"(\d{4}-\d{2}-\d{2}[^"]*)"|itemprop="(?:datePublished|uploadDate)" content="(\d{4}-\d{2}-\d{2}[^"]*)"`)

// uploadDate reads when a video was published, from its own page.
func uploadDate(ctx context.Context, id string) (time.Time, bool) {
	page := ytGet(ctx, "https://www.youtube.com/watch?v="+id)
	m := uploadDateRe.FindStringSubmatch(page)
	if m == nil {
		return time.Time{}, false
	}
	v := m[1]
	if v == "" {
		v = m[2]
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-07:00", "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	if len(v) >= 10 {
		if t, err := time.Parse("2006-01-02", v[:10]); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

var debugKeysRe = regexp.MustCompile(`"(\w*(?:[Tt]ime|[Dd]ate|[Ll]ength|owner|byline)\w*)":\{"(?:simpleText|runs)":(?:"|\[\{"text":")([^"]{0,40})`)

func debugPage(label, page string) {
	locs := videoRendRe.FindAllStringSubmatchIndex(page, 5)
	fmt.Printf("debug %s: videoRenderer=%d lockupViewModel=%d richItem=%d\n", label, len(videoRendRe.FindAllStringIndex(page, -1)),
		strings.Count(page, `"lockupViewModel"`), strings.Count(page, `"richItemRenderer"`))
	for i, loc := range locs {
		end := min(len(page), loc[0]+6000)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		block := page[loc[0]:end]
		var keys []string
		for _, m := range debugKeysRe.FindAllStringSubmatch(block, 12) {
			keys = append(keys, m[1]+"="+m[2])
		}
		t := searchTitleRe.FindStringSubmatch(block)
		title := ""
		if t != nil {
			title = t[1]
		}
		fmt.Printf("debug %s #%d: %.60s | %s\n", label, i, title, strings.Join(keys, " ; "))
	}
}

func parseEpisodes(page string, s feedSource, checkOwner bool) []feedItem {
	if s.Name == "HUM TV" && os.Getenv("FEEDS_DEBUG") != "" {
		debugPage(fmt.Sprintf("%s owner=%v", s.Name, checkOwner), page)
	}
	locs := videoRendRe.FindAllStringSubmatchIndex(page, -1)
	type ep struct {
		it  feedItem
		age int
	}
	var eps []ep
	seen := map[string]bool{}
	for i, loc := range locs {
		id := page[loc[2]:loc[3]]
		end := len(page)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		block := page[loc[0]:end]
		if seen[id] {
			continue
		}
		if checkOwner {
			om := ownerTextRe.FindStringSubmatch(block)
			if om == nil {
				continue
			}
			var owner string
			if json.Unmarshal([]byte(`"`+om[1]+`"`), &owner) != nil {
				owner = om[1]
			}
			if !sameChannel(owner, s.Name) {
				continue
			}
		}
		tm := searchTitleRe.FindStringSubmatch(block)
		if tm == nil {
			continue
		}
		var title string
		if json.Unmarshal([]byte(`"`+tm[1]+`"`), &title) != nil {
			title = tm[1]
		}
		secs := 0
		if li := strings.Index(block, `"lengthText"`); li >= 0 {
			if lm := lengthRe.FindStringSubmatch(block[li:min(len(block), li+600)]); lm != nil {
				secs = durationSecs(lm[1])
			}
		}
		age, dated := 0, false
		if pm := publishedRe.FindStringSubmatch(block); pm != nil {
			age, dated = agoSecs(pm[1])
		}
		if checkOwner && !dated {
			continue
		}
		if !dated {
			age = i // unknown date: keep the search order (dates are looked up afterwards)
		}
		if secs < 15*60 || notEpisodeRe.MatchString(title) || dramaClipRe.MatchString(title) || !episodeHintRe.MatchString(title) || (dated && age > 21*86400) {
			continue
		}
		seen[id] = true
		pub := time.Now().Add(-time.Duration(age) * time.Second).UTC().Format(time.RFC3339)
		eps = append(eps, ep{feedItem{Tab: s.Tab, Group: s.Group, Ch: s.Name, ID: id, Title: strings.TrimSpace(title), Pub: pub}, age})
	}
	sort.SliceStable(eps, func(i, j int) bool { return eps[i].age < eps[j].age })
	var out []feedItem
	for _, e := range eps {
		out = append(out, e.it)
		if len(out) >= s.Max {
			break
		}
	}
	return out
}

func latestVideos(ctx context.Context, s feedSource, channelID string) []feedItem {
	if s.Filter == "episodes" {
		if eps := dramaEpisodes(ctx, s, channelID); len(eps) > 0 {
			return eps
		}
		fmt.Println("feed:", s.Name, "channel search found no full episodes; using latest uploads")
	}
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
			ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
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
