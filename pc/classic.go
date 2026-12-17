package main

// Classic PTV dramas and "Purane Gaane" (old songs) radio, collected by GitHub
// together with the other feeds. Only PTV's own verified YouTube channels are used.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Classic PTV dramas. Name as people know it, plus other spellings used in video titles.
var classicDramas = []struct{ Name, Also string }{
	{"Waris", ""},
	{"Dhoop Kinare", "Dhoop Kinaray"},
	{"Tanhaiyan", "Tanhaiyaan"},
	{"Ankahi", "An Kahi"},
	{"Andhera Ujala", ""},
	{"Alif Noon", ""},
	{"Sunehray Din", "Sunehre Din"},
	{"Alpha Bravo Charlie", ""},
	{"Fifty Fifty", ""},
	{"Khuda Ki Basti", ""},
	{"Jangloos", ""},
	{"Sona Chandi", ""},
	{"Aangan Terha", "Angan Terha"},
	{"Guest House", ""},
	{"Dhuwan", "Dhuan"},
	{"Samundar", ""},
	{"Andhi", ""},
	{"Shama", ""},
	{"Afshan", ""},
	{"Uncle Urfi", ""},
	{"Ainak Wala Jin", ""},
	{"Hawain", "Hawaien"},
	{"Pas e Aaina", "Pas-e-Aaina"},
	{"Dasht", ""},
	{"Marvi", ""},
	{"Lahore Gate", ""},
	{"Family Front", ""},
	{"Kath Putli", ""},
	{"Neelay Haath", ""},
	{"Sheeda Talli", ""},
}

var (
	ownerBlockRe = regexp.MustCompile(`"ownerText":\{"runs":\[\{"text":"((?:[^"\\]|\\.)*)"`)
	verifiedRe   = regexp.MustCompile(`BADGE_STYLE_TYPE_VERIFIED|CHECK_CIRCLE_THICK|"Verified"`)
	epNumRe      = regexp.MustCompile(`(?i)(?:episode|epi|ep|qist|قسط)\s*[#.:-]?\s*(\d{1,3})`)
)

type classicItem struct {
	Drama string `json:"drama"`
	Ep    int    `json:"ep"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Ch    string `json:"ch"`
}

// isOfficialPTV: PTV's own channels ("PTV Home", "PTV Official", "PTV Drama", ...) with YouTube's verified tick.
func isOfficialPTV(owner, block string) bool {
	return strings.HasPrefix(norm(owner), "ptv") && verifiedRe.MatchString(block)
}

func classicEpisodes(ctx context.Context, name, also string) []classicItem {
	names := []string{norm(name)}
	if also != "" {
		names = append(names, norm(also))
	}
	byEp := map[int]classicItem{}
	for _, q := range []string{name + " PTV drama episode", name + " PTV classic drama"} {
		page := ytGet(ctx, "https://www.youtube.com/results?search_query="+url.QueryEscape(q))
		locs := videoRendRe.FindAllStringSubmatchIndex(page, -1)
		for i, loc := range locs {
			id := page[loc[2]:loc[3]]
			end := len(page)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			block := page[loc[0]:end]
			om := ownerBlockRe.FindStringSubmatch(block)
			tm := searchTitleRe.FindStringSubmatch(block)
			if om == nil || tm == nil {
				continue
			}
			owner, title := unquoteJSON(om[1]), unquoteJSON(tm[1])
			if !isOfficialPTV(owner, block) {
				continue
			}
			nt := norm(title)
			ok := false
			for _, n := range names {
				if strings.Contains(nt, n) {
					ok = true
				}
			}
			if !ok || notEpisodeRe.MatchString(title) {
				continue
			}
			secs := 0
			if li := strings.Index(block, `"lengthText"`); li >= 0 {
				if lm := lengthRe.FindStringSubmatch(block[li:min(len(block), li+600)]); lm != nil {
					secs = durationSecs(lm[1])
				}
			}
			if secs < 12*60 {
				continue
			}
			ep := 0
			if em := epNumRe.FindStringSubmatch(title); em != nil {
				ep, _ = strconv.Atoi(em[1])
			}
			if ep == 0 {
				continue
			}
			if _, dup := byEp[ep]; !dup {
				byEp[ep] = classicItem{Drama: name, Ep: ep, ID: id, Title: title, Ch: owner}
			}
		}
	}
	var out []classicItem
	for _, it := range byEp {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ep < out[j].Ep })
	return out
}

func unquoteJSON(s string) string {
	var v string
	if json.Unmarshal([]byte(`"`+s+`"`), &v) != nil {
		return s
	}
	return v
}

func buildClassics() []classicItem {
	var mu sync.Mutex
	var all []classicItem
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, d := range classicDramas {
		wg.Add(1)
		sem <- struct{}{}
		go func(name, also string) {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			eps := classicEpisodes(ctx, name, also)
			fmt.Printf("classic: %s: %d episodes\n", name, len(eps))
			mu.Lock()
			all = append(all, eps...)
			mu.Unlock()
		}(d.Name, d.Also)
	}
	wg.Wait()
	return all
}

// ---------- Purane Gaane: radio stations that play old songs nonstop ----------

type songStation struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Logo string `json:"logo"`
	CC   string `json:"cc"`
	HLS  int    `json:"hls"`
}

var songTags = []string{
	"old hindi songs", "bollywood oldies", "retro bollywood", "old bollywood", "evergreen hindi", "purane gaane",
	"ghazal", "ghazals", "qawwali", "sufi", "old urdu songs", "pakistani old songs", "urdu songs",
	"lata mangeshkar", "mohammed rafi", "kishore kumar", "noor jehan", "mehdi hassan", "nusrat fateh ali khan",
	"old punjabi", "punjabi folk", "old songs",
}

func buildSongs() []songStation {
	seen := map[string]bool{}
	var cands []songStation
	hosts := []string{"de1.api.radio-browser.info", "nl1.api.radio-browser.info", "at1.api.radio-browser.info"}
	for _, tag := range songTags {
		var list []struct {
			Name        string `json:"name"`
			URLResolved string `json:"url_resolved"`
			Favicon     string `json:"favicon"`
			CountryCode string `json:"countrycode"`
			HLS         int    `json:"hls"`
			Votes       int    `json:"votes"`
		}
		for _, h := range hosts {
			resp, err := client.Get("https://" + h + "/json/stations/bytag/" + url.PathEscape(tag) + "?hidebroken=true&order=votes&reverse=true&limit=40")
			if err != nil {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			resp.Body.Close()
			if json.Unmarshal(b, &list) == nil {
				break
			}
		}
		for _, s := range list {
			if s.URLResolved == "" || seen[s.URLResolved] || !(strings.HasPrefix(s.URLResolved, "http://") || strings.HasPrefix(s.URLResolved, "https://")) {
				continue
			}
			seen[s.URLResolved] = true
			cands = append(cands, songStation{Name: strings.TrimSpace(s.Name), URL: s.URLResolved, Logo: s.Favicon, CC: strings.ToUpper(s.CountryCode), HLS: s.HLS})
		}
	}
	fmt.Println("songs: candidate stations:", len(cands))
	// keep only stations that really play right now
	var mu sync.Mutex
	var ok []songStation
	var wg sync.WaitGroup
	sem := make(chan struct{}, 24)
	for _, c := range cands {
		wg.Add(1)
		sem <- struct{}{}
		go func(c songStation) {
			defer wg.Done()
			defer func() { <-sem }()
			if probe(context.Background(), checkReq{U: c.URL}).OK {
				mu.Lock()
				ok = append(ok, c)
				mu.Unlock()
			}
		}(c)
	}
	wg.Wait()
	// Pakistan and India first (the songs he knows), then the rest
	rank := func(cc string) int {
		switch cc {
		case "PK":
			return 0
		case "IN":
			return 1
		}
		return 2
	}
	sort.SliceStable(ok, func(i, j int) bool { return rank(ok[i].CC) < rank(ok[j].CC) })
	if len(ok) > 80 {
		ok = ok[:80]
	}
	fmt.Println("songs: working stations:", len(ok))
	return ok
}
