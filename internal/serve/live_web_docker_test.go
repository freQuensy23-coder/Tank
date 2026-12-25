//go:build docker && live

package serve_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

const (
	recordedSearches = "bank.json"
	leastScore       = 2.5
	fewestResults    = 5
)

var (
	tether = tale{file: "tether-ethena.json", source: "S21", host: "tether.io", dated: true}

	searchWord = regexp.MustCompile(`[a-z0-9]{3,}`)
)

type searchPage struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`

	words map[string]bool
	score float64
}

func wordsOf(text string) []string { return searchWord.FindAllString(strings.ToLower(text), -1) }

func searchPages(t *testing.T) (pages []searchPage, often map[string]int) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv(liveCases), recordedSearches))
	must(t, err)
	must(t, json.Unmarshal(raw, &pages))
	often = map[string]int{}
	for i, one := range pages {
		pages[i].words = map[string]bool{}
		for _, word := range wordsOf(one.Title + " " + one.Description + " " + one.URL) {
			if !pages[i].words[word] {
				pages[i].words[word] = true
				often[word]++
			}
		}
	}
	return pages, often
}

func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, _ := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return fmt.Errorf("%s is not public", address)
	}
	return nil
}

func (l *live) openWeb() func(out http.ResponseWriter, req *http.Request, host string) bool {
	t := l.w.t
	pages, often := searchPages(t)
	log, err := os.OpenFile(filepath.Join(l.folder, "web.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	must(t, err)
	t.Cleanup(func() { _ = log.Close() })
	note := func(format string, args ...any) {
		_, _ = fmt.Fprintf(log, "%s "+format+"\n", append([]any{clock.System{}.Now().UTC().Format(time.TimeOnly)}, args...)...)
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, Control: publicOnly}
	client := &http.Client{
		Timeout: time.Minute, Transport: &http.Transport{DialContext: dialer.DialContext, DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(out http.ResponseWriter, req *http.Request, host string) bool {
		if strings.Contains(host, "firecrawl") {
			l.w.step(req.Context(), "firecrawl")
			searched(out, req, pages, often, note)
			return true
		}
		if !strings.Contains(host, ".") || strings.Contains(host, ":") || host == "api.telegram.org" || host == codexHost ||
			strings.HasSuffix(host, ".services.ai.azure.com") || l.w.owns(host, req.URL.Path) {
			return false
		}
		passed(out, req, host, client, note)
		return true
	}
}

func (w *world) owns(host, path string) bool {
	if !slices.Contains(w.sites, host) {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains([]string{"/feed/", "/latest.rss"}, path) ||
		slices.ContainsFunc(w.entries, func(e entry) bool { return e.host == host && strings.HasSuffix(e.link, path) })
}

func searched(
	out http.ResponseWriter, req *http.Request, pages []searchPage, often map[string]int, note func(string, ...any),
) {
	var asked struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	_ = json.NewDecoder(req.Body).Decode(&asked)
	found := []searchPage{}
	for _, one := range pages {
		for _, word := range wordsOf(asked.Query) {
			if one.words[word] {
				one.score += math.Log(1 + float64(len(pages))/float64(often[word]))
			}
		}
		if one.score > leastScore {
			found = append(found, one)
		}
	}
	slices.SortStableFunc(found, func(a, b searchPage) int { return cmp.Compare(b.score, a.score) })
	found = found[:min(len(found), max(asked.Limit, fewestResults))]
	note("SEARCH %d %q", len(found), asked.Query)
	out.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(out).Encode(object{"success": true, "creditsUsed": 2, "data": object{"web": found}})
}

func passed(out http.ResponseWriter, req *http.Request, host string, client *http.Client, note func(string, ...any)) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		note("REFUSED %s %s%s", req.Method, host, req.URL.Path)
		http.NotFound(out, req)
		return
	}
	asked, err := http.NewRequestWithContext(req.Context(), req.Method, "https://"+host+req.URL.RequestURI(), nil)
	if err != nil {
		http.Error(out, "bad address", http.StatusBadGateway)
		return
	}
	for _, name := range []string{"Accept", "Accept-Encoding", "Accept-Language", "User-Agent"} {
		if value := req.Header.Get(name); value != "" {
			asked.Header.Set(name, value)
		}
	}
	answer, err := client.Do(asked)
	if err != nil {
		note("FAILED %s%s %v", host, req.URL.Path, err)
		http.Error(out, "unreachable", http.StatusBadGateway)
		return
	}
	defer func() { _ = answer.Body.Close() }()
	for name, values := range answer.Header {
		if !slices.Contains([]string{"Connection", "Transfer-Encoding", "Keep-Alive"}, name) {
			out.Header()[name] = values
		}
	}
	out.WriteHeader(answer.StatusCode)
	size, _ := io.Copy(out, answer.Body)
	note("%d %d %s%s", answer.StatusCode, size, host, req.URL.Path)
}

func TestLiveResearchReadsTheRealWeb(t *testing.T) {
	w, l := newLiveWorld(t, "tether", tether)
	s, _ := w.first(l)
	s.idle("the first analysis", 1)
	s.until("the card", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE kind = 'CARD' AND status = 'SENT'`) == "1"
	})
	s.until("the report", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE dedup_key LIKE 'report:%:0' AND status = 'SENT'`) == "1"
	})
	s.idle("the research", 2)
	t.Logf("watches %s", w.text(`SELECT coalesce(json_agg(x), '[]') FROM watches x`))
	if w.text(`SELECT count(*) FROM watches WHERE kind = 'SCHEDULE' AND status = 'ARMED' AND every_min <= 45`) != "0" {
		s.until("the first tick", func() bool {
			return w.text(`SELECT count(*) FROM agent_messages WHERE kind = 'INPUT' AND content->'payload'->>'kind' = 'SCHEDULE_WAKE'`) == "1"
		})
		s.idle("the first tick", 3)
	}
	s.process.stop()
	w.whole()
	l.extended()
	l.kept()
	for _, sent := range w.messages(alertsChat) {
		t.Logf("%s", sent.body)
	}
}
