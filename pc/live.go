package main

// "--live live.json": run by GitHub every 20 minutes. Looks at the official sports
// channels' YouTube and lists big cricket matches that are being streamed live right now
// (two of the big teams in the title). The apps show them on the front page.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Official sports channels that stream matches on YouTube. Same format as the app's yt: links.
var liveSportsChannels = []struct{ Name, URL string }{
	{"PTV Sports", "yt:@PTVSportsOfficial,@ptvsports|PTV Sports live|PTV Sports"},
	{"A Sports", "yt:@ASportsHD|A Sports live|A Sports"},
	{"Ten Sports", "yt:@TenSportsPK|Ten Sports live|Ten Sports"},
	{"Geo Super", "yt:@GeoSuper|Geo Super live|Geo Super"},
	{"Pakistan Cricket", "yt:@TheRealPCB,@pakistancricket|Pakistan Cricket live|Pakistan Cricket"},
	{"ICC", "yt:@ICC|ICC live|ICC"},
}

var bigTeams = []struct {
	Name string
	Re   *regexp.Regexp
}{
	{"Pakistan", regexp.MustCompile(`(?i)\bpakistan\b|\bpak\b`)},
	{"India", regexp.MustCompile(`(?i)\bindia\b|\bind\b`)},
	{"Australia", regexp.MustCompile(`(?i)\baustralia\b|\baus\b`)},
	{"England", regexp.MustCompile(`(?i)\bengland\b|\beng\b`)},
	{"New Zealand", regexp.MustCompile(`(?i)\bnew zealand\b|\bnz\b`)},
	{"South Africa", regexp.MustCompile(`(?i)\bsouth africa\b|\brsa\b|\bsa\b`)},
	{"Sri Lanka", regexp.MustCompile(`(?i)\bsri lanka\b|\bsl\b`)},
	{"Bangladesh", regexp.MustCompile(`(?i)\bbangladesh\b|\bban\b`)},
	{"West Indies", regexp.MustCompile(`(?i)\bwest indies\b|\bwi\b`)},
	{"Afghanistan", regexp.MustCompile(`(?i)\bafghanistan\b|\bafg\b`)},
}

var (
	metaTitleRe = regexp.MustCompile(`<meta name="title" content="([^"]*)"`)
	notMatchRe  = regexp.MustCompile(`(?i)highlights|press conference|preview|analysis|show|podcast|reaction|replay`)
)

type liveMatch struct {
	Teams string `json:"teams"` // e.g. "Pakistan vs India"
	Title string `json:"title"`
	Ch    string `json:"ch"`
	URL   string `json:"url"` // ytv:VIDEOID (plays in the app)
}

// liveTitle returns the live video id and its title for a channel's handle.
func liveTitle(ctx context.Context, u string) (string, string) {
	handles, _, _ := parseYT(u)
	for _, h := range handles {
		page := ytGet(ctx, "https://www.youtube.com/@"+url.PathEscape(strings.TrimPrefix(h, "@"))+"/live")
		m := canonicalRe.FindStringSubmatch(page)
		if m == nil {
			continue
		}
		live := false
		for _, hint := range liveBadgeHint {
			if strings.Contains(page, hint) {
				live = true
			}
		}
		if !live {
			continue
		}
		title := ""
		if t := metaTitleRe.FindStringSubmatch(page); t != nil {
			title = strings.TrimSpace(unescapeHTML(t[1]))
		}
		return m[1], title
	}
	return "", ""
}

func unescapeHTML(s string) string {
	r := strings.NewReplacer("&amp;", "&", "&#39;", "'", "&quot;", `"`, "&lt;", "<", "&gt;", ">")
	return r.Replace(s)
}

// teamsIn finds which big teams a title mentions, in the order they appear.
func teamsIn(title string) []string {
	type hit struct {
		name string
		at   int
	}
	var hits []hit
	for _, t := range bigTeams {
		if loc := t.Re.FindStringIndex(title); loc != nil {
			hits = append(hits, hit{t.Name, loc[0]})
		}
	}
	for i := 0; i < len(hits); i++ {
		for j := i + 1; j < len(hits); j++ {
			if hits[j].at < hits[i].at {
				hits[i], hits[j] = hits[j], hits[i]
			}
		}
	}
	var out []string
	for _, h := range hits {
		out = append(out, h.name)
	}
	return out
}

func runLive(outPath string) {
	var mu sync.Mutex
	var matches []liveMatch
	var wg sync.WaitGroup
	for _, c := range liveSportsChannels {
		wg.Add(1)
		go func(name, u string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			id, title := liveTitle(ctx, u)
			if id == "" {
				fmt.Println("live:", name, "not live")
				return
			}
			teams := teamsIn(title)
			fmt.Printf("live: %s is live: %q (teams %v)\n", name, title, teams)
			if len(teams) < 2 || notMatchRe.MatchString(title) {
				return
			}
			mu.Lock()
			matches = append(matches, liveMatch{Teams: teams[0] + " vs " + teams[1], Title: title, Ch: name, URL: "ytv:" + id})
			mu.Unlock()
		}(c.Name, c.URL)
	}
	wg.Wait()
	f, err := os.Create(outPath)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	json.NewEncoder(f).Encode(map[string]any{"t": time.Now().Unix(), "matches": matches})
	f.Close()
	fmt.Println("live matches:", len(matches))
}
