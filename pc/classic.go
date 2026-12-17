package main

// Classic PTV dramas and "Purane Gaane" (old songs) radio, collected by GitHub
// together with the other feeds. Only PTV's own verified YouTube channels are used.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	// more PTV classics: kept only if PTV's own verified channel has the episodes
	{"Ana", ""},
	{"Aahat", ""},
	{"Kashkol", ""},
	{"Dhundle Raste", "Dhundlay Rastay"},
	{"Nijaat", ""},
	{"Kohar", ""},
	{"Aroosa", ""},
	{"Dewarein", "Deewarain"},
	{"Khwaja and Son", "Khawaja and Son"},
	{"Sach Gup", ""},
	{"Panah", ""},
	{"Zair Zabar Pesh", ""},
	{"Shehzori", ""},
	{"Rozi", ""},
	{"Kiran Kahani", ""},
	{"Mirza and Sons", ""},
	{"Hazaron Raaste", "Hazaron Rastay"},
	{"Aanch", ""},
	{"Nadan Nadia", ""},
	{"Taleem-e-Balighan", "Taleem e Balighan"},
	{"Raat", ""},
	{"Gesu", ""},
	{"Aisa Bhi Hota Hai", ""},
	{"Babar", ""},
	{"Shikast", ""},
	{"Laag", ""},
	{"Ghar Ek Nagar", ""},
	{"Thori Si Khushiyan", ""},
	{"Sitara Aur Mehrunnisa", ""},
	{"Pyas", ""},
	{"Dil Diya Dehleez", ""},
	{"Mehndi", ""},
	{"Bandhan", ""},
	{"Zard Dopehar", ""},
	{"Choti Choti Batain", ""},
	{"Dasht e Tanhai", ""},
	{"Badaltay Mausam", ""},
	{"Dil Dil Pakistan", ""},
	{"Jo Chalay To Jaan Se Guzar Gaye", ""},
	{"Sheeshay Ka Mahal", ""},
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
	for _, q := range []string{name + " PTV drama episode", name + " PTV classic drama", name + " PTV Home episode 1"} {
		var page string
		var locs [][]int
		for try := 0; try < 3; try++ { // YouTube sometimes answers with an empty page when asked too fast
			page = ytGet(ctx, "https://www.youtube.com/results?search_query="+url.QueryEscape(q))
			locs = videoRendRe.FindAllStringSubmatchIndex(page, -1)
			if len(locs) > 0 || ctx.Err() != nil {
				break
			}
			time.Sleep(time.Duration(3+try*4) * time.Second)
		}
		var nOwner, nName, nLen, nEp int
		owners := map[string]bool{}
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
				if strings.HasPrefix(norm(owner), "ptv") {
					owners[owner+" (no tick)"] = true
				}
				nOwner++
				continue
			}
			owners[owner] = true
			nt := norm(title)
			ok := false
			for _, n := range names {
				if strings.Contains(nt, n) {
					ok = true
				}
			}
			if !ok || notEpisodeRe.MatchString(title) {
				nName++
				continue
			}
			secs := 0
			if li := strings.Index(block, `"lengthText"`); li >= 0 {
				if lm := lengthRe.FindStringSubmatch(block[li:min(len(block), li+600)]); lm != nil {
					secs = durationSecs(lm[1])
				}
			}
			if secs < 12*60 {
				nLen++
				continue
			}
			ep := 0
			if em := epNumRe.FindStringSubmatch(title); em != nil {
				ep, _ = strconv.Atoi(em[1])
			}
			if ep == 0 {
				nEp++
				continue
			}
			if _, dup := byEp[ep]; !dup {
				byEp[ep] = classicItem{Drama: name, Ep: ep, ID: id, Title: title, Ch: owner}
			}
		}
		var on []string
		for o := range owners {
			on = append(on, o)
		}
		fmt.Printf("classic:   %q page=%dKB videos=%d notPTV=%d otherTitle=%d short=%d noEpNumber=%d ptvOwners=%v\n", q, len(page)/1024, len(locs), nOwner, nName, nLen, nEp, on)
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
	sem := make(chan struct{}, 2)
	for _, d := range classicDramas {
		wg.Add(1)
		sem <- struct{}{}
		go func(name, also string) {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
			defer cancel()
			eps := classicEpisodes(ctx, name, also)
			if len(eps) < 3 { // one or two stray episodes are not a drama you can watch
				eps = nil
			}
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
	"old punjabi", "punjabi folk", "old songs", "oldies hindi", "hindi oldies", "golden era", "vividh bharati", "classic bollywood",
}

type rbStation struct {
	Name        string `json:"name"`
	URLResolved string `json:"url_resolved"`
	Favicon     string `json:"favicon"`
	CountryCode string `json:"countrycode"`
	HLS         int    `json:"hls"`
}

var rbHosts = []string{"de1.api.radio-browser.info", "de2.api.radio-browser.info", "fi1.api.radio-browser.info", "nl1.api.radio-browser.info", "at1.api.radio-browser.info", "all.api.radio-browser.info"}

// rbSearch asks radio-browser.info (tries each mirror until one answers).
func rbSearch(params url.Values) []rbStation {
	params.Set("hidebroken", "true")
	params.Set("order", "votes")
	params.Set("reverse", "true")
	if params.Get("limit") == "" {
		params.Set("limit", "60")
	}
	for _, h := range rbHosts {
		req, err := http.NewRequest("GET", "https://"+h+"/json/stations/search?"+params.Encode(), nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "HomeTV/1.0 (personal family app)")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		var list []rbStation
		if resp.StatusCode == 200 && json.Unmarshal(b, &list) == nil {
			return list
		}
	}
	return nil
}

// Hindi/Urdu/Punjabi songs only: leave out other languages, devotional and news stations
var notOurSongsRe = regexp.MustCompile(`(?i)tamil|telugu|kannada|malayalam|marathi|bengali|bangla|gujarati|garba|odia|oriya|assam|bhakti|devotional|bhajan|news|talk|sport|vijayawada|hyderabad|kolkata|sarvaani|\bbhal\b|\bblast\b|\bcool\b|shyamlatal|reading|quran|recitation|disco`)

// where Hindi/Urdu song stations come from (for searches by name over the whole world)
var songCountries = map[string]bool{"IN": true, "PK": true, "GB": true, "US": true, "CA": true, "AE": true, "FJ": true, "AU": true}

// Station names that mean old / classic music
var songNameWords = []string{"old", "purane", "purani", "retro", "evergreen", "classic", "golden", "ghazal", "qawwali", "sufi", "vintage", "oldies", "nostalgia", "rafi", "lata", "kishore", "mukesh", "noor jehan", "mehdi"}

func buildSongs() []songStation {
	seen, seenName := map[string]bool{}, map[string]bool{}
	var cands []songStation
	add := func(list []rbStation, why string, word string) {
		var wordRe *regexp.Regexp
		if word != "" { // the word must stand on its own in the name ("rafi" not "Grafica")
			wordRe = regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(word) + `\b`)
		}
		n := 0
		for _, s := range list {
			if wordRe != nil && (!wordRe.MatchString(s.Name) || !songCountries[strings.ToUpper(s.CountryCode)]) {
				continue
			}
			if nk := norm(s.Name); seenName[nk] {
				continue
			} else {
				seenName[nk] = true
			}
			if notOurSongsRe.MatchString(s.Name) {
				continue
			}
			if s.URLResolved == "" || seen[s.URLResolved] || !(strings.HasPrefix(s.URLResolved, "http://") || strings.HasPrefix(s.URLResolved, "https://")) {
				continue
			}
			seen[s.URLResolved] = true
			n++
			cands = append(cands, songStation{Name: strings.TrimSpace(s.Name), URL: s.URLResolved, Logo: s.Favicon, CC: strings.ToUpper(s.CountryCode), HLS: s.HLS})
		}
		fmt.Printf("songs: %s: %d found, %d new\n", why, len(list), n)
	}
	for _, tag := range songTags { // tag contains the word (not exact)
		add(rbSearch(url.Values{"tag": {tag}}), "tag "+tag, "")
	}
	for _, cc := range []string{"PK", "IN"} {
		for _, w := range songNameWords {
			add(rbSearch(url.Values{"name": {w}, "countrycode": {cc}}), cc+" name "+w, "")
		}
	}
	for _, w := range []string{"ghazal", "qawwali", "nusrat", "sufi", "purane", "purani", "rafi", "lata", "kishore", "bollywood old", "old hindi", "hindi retro", "bollywood retro", "bollywood gold", "bollywood classic"} {
		add(rbSearch(url.Values{"name": {w}, "limit": {"40"}}), "name "+w, w)
	}
	for _, lang := range []string{"hindi", "urdu", "punjabi"} {
		add(rbSearch(url.Values{"tag": {"oldies"}, "language": {lang}}), "oldies in "+lang, "")
		add(rbSearch(url.Values{"tag": {"retro"}, "language": {lang}}), "retro in "+lang, "")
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
	if len(ok) > 120 {
		ok = ok[:120]
	}
	fmt.Println("songs: working stations:", len(ok))
	return ok
}
