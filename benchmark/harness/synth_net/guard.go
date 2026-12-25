package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	guardPatience = 14 * time.Second
	pageOfSearch  = 7 * time.Second
	surelyOld     = 36 * time.Hour
	worthALook    = 200
	excerpt       = 3000
	notLookedAt   = "not looked at in time"
)

// guard passes pages to the time guard of the runner, a small model, through files, and remembers what it said.
type guard struct {
	dir     string
	mu      sync.Mutex
	read    map[string]bool
	secrecy map[string]string
}

// guardPage is what the guard sees of a page.
type guardPage struct {
	Key     string   `json:"key"`
	URL     string   `json:"url"`
	Title   string   `json:"title"`
	Snippet string   `json:"snippet,omitempty"`
	Stamps  []string `json:"stamps"`
	Days    []string `json:"days"`
	Text    string   `json:"text"`
}

func newGuard(dir string) *guard {
	_ = os.MkdirAll(dir, 0o777)
	return &guard{dir: dir, read: map[string]bool{}, secrecy: map[string]string{}}
}

// learn reads the answers that have come since the last time.
func (g *guard) learn() {
	files, _ := filepath.Glob(filepath.Join(g.dir, "*.json"))
	for _, file := range files {
		if g.read[file] {
			continue
		}
		raw, err := os.ReadFile(file)
		var told struct {
			Pages []struct {
				Key  string `json:"key"`
				Open bool   `json:"open"`
				Why  string `json:"why"`
			} `json:"pages"`
		}
		if err != nil || json.Unmarshal(raw, &told) != nil {
			continue
		}
		g.read[file] = true
		for _, one := range told.Pages {
			if one.Open {
				g.secrecy[one.Key] = ""
			} else {
				g.secrecy[one.Key] = "guard: " + one.Why
			}
		}
	}
}

// secrets says for every page why it must stay closed; an empty answer opens it.
func (g *guard) secrets(pages []guardPage, now, deadline time.Time) []string {
	answers := make([]string, len(pages))
	for asked := false; ; time.Sleep(200 * time.Millisecond) {
		g.mu.Lock()
		g.learn()
		var unknown []guardPage
		for i, one := range pages {
			why, known := g.secrecy[one.Key]
			answers[i] = why
			if !known {
				answers[i] = notLookedAt
				unknown = append(unknown, one)
			}
		}
		g.mu.Unlock()
		if len(unknown) == 0 || time.Now().After(deadline) {
			return answers
		}
		if !asked {
			asked = true
			keys := make([]string, len(unknown))
			for i, one := range unknown {
				keys[i] = one.Key
			}
			file := filepath.Join(g.dir, keyOf(keys...)+".ask")
			if raw, err := json.Marshal(map[string]any{"present": now.Format("2006-01-02 15:04"), "pages": unknown}); err == nil {
				_ = os.WriteFile(file+".part", raw, 0o666)
				_ = os.Rename(file+".part", file)
			}
		}
	}
}

var (
	hasDigit    = regexp.MustCompile(`\d`)
	titleOfPage = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	mainParts   = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<article\b.*?</article>`), regexp.MustCompile(`(?is)<main\b.*?</main>`), regexp.MustCompile(`(?is)<h1\b.*`),
	}
	lastTouched = regexp.MustCompile(`(?i)(?:last )?(?:updated|modified|as of|refreshed)[^.<>]{0,45}`)
	inArchive   = regexp.MustCompile(`^https?://web\.archive\.org/web/(\d{14})`)
)

// digest takes from a page what tells its time: stamps, days in the text and the beginning of the main part.
func digest(target, contentType string, content []byte) guardPage {
	seen := guardPage{URL: target, Stamps: []string{}, Days: []string{}}
	head := headOf(target, content)
	for name, marks := range map[string][]*regexp.Regexp{"published": publishedMarks, "modified": modifiedMarks} {
		for _, mark := range marks {
			for _, found := range mark.FindAllSubmatch(head, 3) {
				if stamp := name + " " + string(found[1][:min(len(found[1]), 40)]); !slices.Contains(seen.Stamps, stamp) {
					seen.Stamps = append(seen.Stamps, stamp)
				}
			}
		}
	}
	slices.Sort(seen.Stamps)
	if found := titleOfPage.FindSubmatch(head); found != nil {
		seen.Title = visibleText(found[1])
	}
	part := content
	if strings.Contains(contentType, "html") {
		for _, shape := range mainParts {
			if found := shape.Find(content); len(visibleText(found)) >= 2*worthALook {
				part = found
				break
			}
		}
	}
	text, everything := visibleText(part), visibleText(content)
	for _, touched := range lastTouched.FindAllString(everything, 40) {
		if hasDigit.MatchString(touched) && !slices.Contains(seen.Stamps, touched) && len(seen.Stamps) < 14 {
			seen.Stamps = append(seen.Stamps, strings.ToValidUTF8(touched, ""))
		}
	}
	for _, day := range daysWritten(everything) {
		if written := day.Format("2006-01-02"); !slices.Contains(seen.Days, written) && len(seen.Days) < 12 {
			seen.Days = append(seen.Days, written)
		}
	}
	seen.Text = strings.ToValidUTF8(text[:min(len(text), excerpt)], "")
	seen.Key = keyOf(target, seen.Text)
	return seen
}

func readable(contentType string) bool {
	return strings.Contains(contentType, "html") || strings.HasPrefix(contentType, "text/plain") || strings.Contains(contentType, "markdown")
}

var changesDaily = regexp.MustCompile(`(?i)^/?$|^/[a-z]{1,12}/?$|/(?:dashboards?|stats|statistics|markets?|explore|transparency|analytics|index)(?:[/.?]|$)`)

// living says that an address looks like a home page, a section or a dashboard. Its date is that of the site, not of
// the figures on it.
func living(target string) bool {
	address, err := url.Parse(target)
	return err == nil && changesDaily.MatchString(address.Path)
}

// doubtful says that a page which no rule closes has to be read by the guard: it carries no time, or one so close to
// the present that a wrong time zone would matter.
func (l *LiveWorld) doubtful(target string, page livePage, content []byte, now time.Time) bool {
	if l.checked(target) || page.Status >= http.StatusBadRequest && page.Status != http.StatusGatewayTimeout {
		return false
	}
	if _, ok := postedAt(target); ok {
		return false
	}
	if !readable(page.ContentType) {
		return false
	}
	if found := inArchive.FindStringSubmatch(target); found != nil {
		if at, err := time.Parse("20060102150405", found[1]); err == nil && at.Before(now) {
			return false
		}
	}
	if at, ok := markedMoment(publishedMarks, headOf(target, content)); ok && now.Sub(at) > surelyOld && !living(target) {
		return false
	}
	return page.Status == http.StatusGatewayTimeout || len(visibleText(content)) >= worthALook
}

// showRecorded prints for every recorded page what the rule says about it and what the guard would see.
func showRecorded(world *LiveWorld, dir string) error {
	cutoff, ok := parseMoment(world.Cutoff)
	if !ok {
		return fmt.Errorf("the case has no moment: %q", world.Cutoff)
	}
	now, today := cutoff.Add(10*time.Minute), time.Now().UTC()
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		var page livePage
		if err != nil || json.Unmarshal(raw, &page) != nil || page.Status != http.StatusOK || !readable(page.ContentType) {
			continue
		}
		content, _ := base64.StdEncoding.DecodeString(page.Body)
		content = threadAsOf(content, now)
		at, stamped := markedMoment(publishedMarks, headOf(page.URL, content))
		row := map[string]any{"rule": world.secret(page.URL, page.ContentType, content, now, today), "doubtful": world.doubtful(page.URL, page, content, now), "page": digest(page.URL, page.ContentType, content)}
		if stamped {
			row["published"] = at.Format(time.RFC3339)
		}
		if err := out.Encode(row); err != nil {
			return err
		}
	}
	return nil
}
