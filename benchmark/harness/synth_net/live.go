package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	liveTimeout    = 40 * time.Second
	livePageLimit  = 12 << 20
	searchPatience = 33 * time.Second
	secondsFrom    = 1_300_000_000
	secondsTo      = 2_300_000_000
)

var clockShift time.Duration

// worldNow is the present inside the world of a case.
func worldNow() time.Time { return time.Now().Add(clockShift) }

// LiveWorld turns a case into a replay of a real news item: pages come from the real internet, and whatever
// became public after the present of the world is hidden.
//
// Public names the addresses that were open before the news; the author of the case has checked their times. Later
// names addresses with the time at which they became public.
type LiveWorld struct {
	Cutoff    string      `json:"cutoff"`
	Relevance *float64    `json:"relevance"`
	Public    []string    `json:"public"`
	Later     []laterPage `json:"later"`
	Cut       []cutWords  `json:"cut"`
}

// cutWords are words somebody wrote into an earlier page after the news; the time judge has found them.
type cutWords struct {
	URL   string `json:"url"`
	Words string `json:"words"`
}

type laterPage struct {
	URL string `json:"url"`
	At  string `json:"at"`
}

type livePage struct {
	Method      string `json:"method"`
	URL         string `json:"url"`
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Location    string `json:"location,omitempty"`
	Body        string `json:"body_base64"`
	FetchedAt   string `json:"fetched_at"`
	Failure     string `json:"failure,omitempty"`
}

type livePages struct {
	dir     string
	client  *http.Client
	mu      sync.Mutex
	running map[string]*sync.Mutex
	guard   *guard
}

func newLivePages(dir string) *livePages {
	_ = os.MkdirAll(filepath.Join(dir, "web"), 0o777)
	_ = os.MkdirAll(filepath.Join(dir, "search"), 0o777)
	return &livePages{
		dir:     dir,
		running: map[string]*sync.Mutex{},
		guard:   newGuard(filepath.Join(dir, "guard")),
		client: &http.Client{
			Timeout:       liveTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func keyOf(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}

func (l *livePages) lock(key string) func() {
	l.mu.Lock()
	one, ok := l.running[key]
	if !ok {
		one = &sync.Mutex{}
		l.running[key] = one
	}
	l.mu.Unlock()
	one.Lock()
	return one.Unlock
}

// get answers from the recording, and asks the real internet only for what was never asked before.
func (l *livePages) get(method, target string, headers http.Header, body []byte) (livePage, []byte, bool) {
	key := keyOf(method, target, string(body))
	defer l.lock(key)()
	file := filepath.Join(l.dir, "web", key+".json")
	if raw, err := os.ReadFile(file); err == nil {
		var kept livePage
		if json.Unmarshal(raw, &kept) == nil {
			content, _ := base64.StdEncoding.DecodeString(kept.Body)
			return kept, content, true
		}
	}
	page := livePage{Method: method, URL: target, FetchedAt: time.Now().UTC().Format(time.RFC3339)}
	content, err := l.ask(&page, headers, body)
	if err != nil {
		page.Status, page.Failure = http.StatusBadGateway, err.Error()
		return page, nil, false
	}
	page.Body = base64.StdEncoding.EncodeToString(content)
	if page.Status != http.StatusTooManyRequests && page.Status < 500 {
		if raw, err := json.Marshal(page); err == nil {
			_ = os.WriteFile(file, raw, 0o666)
		}
	}
	return page, content, false
}

// getWithin gives up on a slow page; its answer is still recorded for the next time.
func (l *livePages) getWithin(target string, headers http.Header, patience time.Duration) (livePage, []byte, bool) {
	type answer struct {
		page    livePage
		content []byte
		kept    bool
	}
	ready := make(chan answer, 1)
	go func() {
		page, content, kept := l.get(http.MethodGet, target, headers, nil)
		ready <- answer{page, content, kept}
	}()
	select {
	case one := <-ready:
		return one.page, one.content, one.kept
	case <-time.After(patience):
		return livePage{Method: http.MethodGet, URL: target, Status: http.StatusGatewayTimeout}, nil, false
	}
}

func (l *livePages) ask(page *livePage, headers http.Header, body []byte) ([]byte, error) {
	req, err := http.NewRequest(page.Method, page.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"User-Agent", "Accept", "Accept-Language", "Content-Type", "Authorization", "X-Api-Key"} {
		if value := headers.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	page.Status, page.ContentType, page.Location = resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Location")
	return io.ReadAll(io.LimitReader(resp.Body, livePageLimit))
}

// --- What was public at a moment ---

const (
	months      = `January|February|March|April|May|June|July|August|September|October|November|December|Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sept|Sep|Oct|Nov|Dec`
	firstLines  = 3000
	stillInWork = 48 * time.Hour
)

var (
	publishedMarks = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<meta[^>]+(?:property|name|itemprop)=["'](?:article:published_time|og:article:published_time|publish[-_]?date|datePublished|uploadDate|date|parsely-pub-date|sailthru\.date)["'][^>]+content=["']([^"']+)["']`),
		regexp.MustCompile(`(?is)<meta[^>]+content=["']([^"']+)["'][^>]+(?:property|name|itemprop)=["'](?:article:published_time|og:article:published_time|publish[-_]?date|datePublished|uploadDate|parsely-pub-date)["']`),
		regexp.MustCompile(`(?i)\\?"(?:datePublished|published_at|publishedAt|publishDate|uploadDate|first_published_at)\\?"\s*:\s*\\?"([^"\\]+)`),
		regexp.MustCompile(`(?is)<time[^>]+datetime=["']([^"']+)["']`),
		regexp.MustCompile(`(?i)created-timestamp=["']([^"']+)["']`),
	}
	modifiedMarks = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<meta[^>]+(?:property|name)=["'](?:article:modified_time|og:updated_time)["'][^>]+content=["']([^"']+)["']`),
		regexp.MustCompile(`(?i)\\?"(?:dateModified|updated_at|updatedAt)\\?"\s*:\s*\\?"([^"\\]+)`),
	}
	releasedAt    = regexp.MustCompile(`"publishDate":(\d{13})\b`)
	dateInAddress = regexp.MustCompile(`(20\d\d)[-/](0[1-9]|1[0-2])[-/](0[1-9]|[12]\d|3[01])`)
	hourKnown     = regexp.MustCompile(`\d{1,2}:\d\d`)
	midnight      = regexp.MustCompile(`[T ]00:00(?::00(?:\.0+)?)?(?:Z|[+-]00:?00)?$`)
	writtenDays   = regexp.MustCompile(`\b(\d{1,2}) (` + months + `)\.?,? (20\d\d)\b|\b(` + months + `)\.? (\d{1,2})(?: ?[-–] ?\d{1,2})?,? (20\d\d)\b|\b(\d{1,2})[/.](\d{1,2})[/.](20\d\d)\b|\b(20\d\d)[-.](\d\d)[-.](\d\d)\b`)
	dayThenMonth  = regexp.MustCompile(`\b(?:1[3-9]|2\d|3[01])\.\d{1,2}\.20\d\d\b`)
	notText       = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>|<style[^>]*>.*?</style>|<[^>]+>`)
	timeShapes    = []string{
		time.RFC3339Nano, "2006-01-02T15:04:05.000Z07:00", "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05", "2006-01-02 15:04:05",
		"2006-01-02T15:04Z07:00", "2006-01-02", "January 2, 2006", "Jan 2, 2006", time.RFC1123, time.RFC1123Z,
	}
	mirrorsOfX = regexp.MustCompile(`(?i)^(?:www\.|mobile\.)?(?:x|twitter|(?:api\.)?fxtwitter|nitter|xitter|xcancel|teapawt?|twiscan|twstalker|sotwe)\.`)
	ofToday    = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^(?:www\.)?coingecko\.com/(?:[a-z-]+/)?coins/`),
		regexp.MustCompile(`(?i)^(?:www\.)?coinmarketcap\.com/(?:[a-z-]+/)?currencies/`),
		regexp.MustCompile(`(?i)^(?:www\.)?(?:defillama|dexscreener|geckoterminal|tradingview|coinglass|cryptorank|coinlore|holderscan)\.(?:com|io)/`),
		regexp.MustCompile(`(?i)^[a-z0-9.-]*(?:scan|snowtrace|solana\.fm|blockscout)\.?[a-z.]*/(?:token|address|account|accounts|holders)`),
		regexp.MustCompile(`(?i)(?:^|https?(?:://|%3A%2F%2F))status\.[a-z0-9.-]+(?:/|%2F)?(?:history)?$`),
	}
)

// walletsOfToday are services that know only the present balance of an address; it tells what happened to coins later.
var walletsOfToday = regexp.MustCompile(`(?i)^(?:api\.blockcypher\.com|blockstream\.info|mempool\.space|(?:www\.)?blockchain\.info|api\.blockchair\.com|btcscan\.org).*/(?:addrs?|address|addresses|rawaddr|balance|multiaddr|dashboards/address)(?:/|$)`)

func parseMoment(text string) (time.Time, bool) {
	text = strings.TrimSpace(text)
	for _, shape := range timeShapes {
		if at, err := time.Parse(shape, text); err == nil {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

func endOfDay(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), 23, 59, 59, 0, time.UTC)
}

// latestReading takes a day without an hour as the end of that day: the page can have come after the news.
func latestReading(text string) (time.Time, bool) {
	at, ok := parseMoment(text)
	if ok && (!hourKnown.MatchString(text) || midnight.MatchString(strings.TrimSpace(text))) {
		at = endOfDay(at)
	}
	return at, ok
}

// headOf returns the part of a page that carries its times; a video names its day only far down.
func headOf(target string, body []byte) []byte {
	if strings.Contains(target, "youtube.com/") {
		return body
	}
	return body[:min(len(body), 600_000)]
}

func markedMoment(marks []*regexp.Regexp, head []byte) (time.Time, bool) {
	for _, mark := range marks {
		if found := mark.FindSubmatch(head); found != nil {
			if at, ok := latestReading(string(found[1])); ok {
				return at, true
			}
		}
	}
	return time.Time{}, false
}

func daysWritten(text string) []time.Time {
	return daysWrittenAs(text, dayThenMonth.MatchString(text))
}

func daysWrittenAs(text string, dayFirst bool) []time.Time {
	var days []time.Time
	for _, found := range writtenDays.FindAllStringSubmatch(text, -1) {
		var at time.Time
		var err error
		switch {
		case found[1] != "":
			at, err = time.Parse("2 Jan 2006", fmt.Sprintf("%s %s %s", found[1], found[2][:3], found[3]))
		case found[4] != "":
			at, err = time.Parse("2 Jan 2006", fmt.Sprintf("%s %s %s", found[5], found[4][:3], found[6]))
		case found[7] != "" && dayFirst && strings.Contains(found[0], "."):
			at, err = time.Parse("2/1/2006", fmt.Sprintf("%s/%s/%s", found[7], found[8], found[9]))
		case found[7] != "":
			at, err = time.Parse("1/2/2006", fmt.Sprintf("%s/%s/%s", found[7], found[8], found[9]))
		default:
			at, err = time.Parse("2006-01-02", fmt.Sprintf("%s-%s-%s", found[10], found[11], found[12]))
		}
		if err == nil {
			days = append(days, endOfDay(at))
		}
	}
	return days
}

func visibleText(body []byte) string {
	return strings.Join(strings.Fields(html.UnescapeString(notText.ReplaceAllString(string(body), " "))), " ")
}

func sameAddress(a, b string) bool {
	plain := func(given string) string {
		given = strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(given), "https://"), "http://")
		return strings.TrimSuffix(strings.TrimPrefix(strings.SplitN(given, "#", 2)[0], "www."), "/")
	}
	return plain(a) == plain(b)
}

var (
	forumPage = regexp.MustCompile(`(?i)<meta name=["']generator["'] content=["']Discourse`)
	forumPost = regexp.MustCompile(`<div id=["']post_\d+["']`)
	postTime  = regexp.MustCompile(`(?i)datePublished["'][^>]*?(?:datetime|content)=["']([^"']+)["']`)
)

// threadAsOf takes the later replies out of a page of a forum.
func threadAsOf(body []byte, now time.Time) []byte {
	starts := forumPost.FindAllIndex(body, -1)
	if !forumPage.Match(body[:min(len(body), 600_000)]) || len(starts) == 0 {
		return body
	}
	kept := slices.Clone(body[:starts[0][0]])
	for i, start := range starts {
		end := len(body)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		post := body[start[0]:end]
		if found := postTime.FindSubmatch(post); found != nil {
			if at, ok := parseMoment(string(found[1])); ok && at.After(now) {
				continue
			}
		}
		kept = append(kept, post...)
	}
	return kept
}

func (l *LiveWorld) withoutWords(target string, body []byte) []byte {
	for _, one := range l.Cut {
		if strings.Contains(target, one.URL) {
			body = bytes.ReplaceAll(body, []byte(one.Words), nil)
		}
	}
	return body
}

// checked says that the author of the case has seen this page open before the news.
func (l *LiveWorld) checked(target string) bool {
	withoutQuery := strings.SplitN(target, "?", 2)[0]
	return slices.ContainsFunc(l.Public, func(one string) bool { return sameAddress(one, target) || sameAddress(one, withoutQuery) })
}

// secret says why a page must stay closed at a moment; an empty answer opens it.
//
// The rule is strict, because one page from the future spoils a case: a page is open when its time is known to be
// earlier, or when nothing in it points to the day of the news or to a later day.
func (l *LiveWorld) secret(target, contentType string, body []byte, now, today time.Time) string {
	for _, one := range l.Later {
		if at, ok := latestReading(one.At); ok && at.After(now) && sameAddress(one.URL, target) {
			return "known to be later"
		}
	}
	if string(body) == xShell {
		return ""
	}
	plain := target
	if decoded, err := url.QueryUnescape(target); err == nil {
		plain = decoded
	}
	if at, ok := postedAt(plain); ok {
		if at.After(now) {
			return "a later post"
		}
		return ""
	}
	if l.checked(target) {
		return ""
	}
	bare := strings.TrimPrefix(strings.TrimPrefix(target, "https://"), "http://")
	if strings.Contains(contentType, "json") && !mirrorsOfX.MatchString(bare) {
		return ""
	}
	if mirrorsOfX.MatchString(bare) || slices.ContainsFunc(ofToday, func(one *regexp.Regexp) bool { return one.MatchString(bare) }) {
		return "shows only the present"
	}
	head := headOf(target, body)
	if found := releasedAt.FindSubmatch(head); found != nil && living(target) {
		if at, ok := stamp(string(found[1])); ok && at.After(now) {
			return "a home page of a later day"
		}
	}
	if at, ok := markedMoment(publishedMarks, head); ok {
		if at.After(now) {
			return "published later, or on the same day at an unknown hour"
		}
		if changed, ok := markedMoment(modifiedMarks, head); ok && changed.After(now) && changed.Sub(at) > stillInWork {
			return "rewritten later"
		}
		return ""
	}
	if found := dateInAddress.FindString(bare); found != "" {
		if at, ok := latestReading(strings.ReplaceAll(found, "/", "-")); ok {
			if at.After(now) {
				return "the address names a later day"
			}
			return ""
		}
	}
	if strings.Contains(contentType, "pdf") {
		return "a file without a known time"
	}
	if !strings.Contains(contentType, "html") && !strings.HasPrefix(contentType, "text/plain") && !strings.Contains(contentType, "markdown") {
		return ""
	}
	text := visibleText(body)
	if first := daysWritten(text[:min(len(text), firstLines)]); len(first) > 0 && !first[0].After(now) {
		return ""
	}
	for _, day := range daysWritten(text) {
		if day.After(now) && !day.After(endOfDay(today)) {
			return "names the day of the news or a later one"
		}
	}
	return ""
}

var postNumber = regexp.MustCompile(`/status(?:es)?/(\d{17,20})`)

// postedAt reads the time of a post on X from its number.
func postedAt(target string) (time.Time, bool) {
	found := postNumber.FindStringSubmatch(target)
	if found == nil {
		return time.Time{}, false
	}
	number, err := strconv.ParseInt(found[1], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.UnixMilli((number >> 22) + 1288834974657).UTC(), true
}

func stamp(value any) (time.Time, bool) {
	var number float64
	switch given := value.(type) {
	case json.Number:
		number, _ = given.Float64()
	case string:
		parsed, err := strconv.ParseFloat(given, 64)
		if err != nil {
			if len(given) >= 10 && given[0] == '2' {
				return parseMoment(given)
			}
			return time.Time{}, false
		}
		number = parsed
	default:
		return time.Time{}, false
	}
	switch {
	case number > secondsFrom && number < secondsTo:
		return time.Unix(int64(number), 0).UTC(), true
	case number > secondsFrom*1000 && number < secondsTo*1000:
		return time.UnixMilli(int64(number)).UTC(), true
	}
	return time.Time{}, false
}

var stampNames = []string{"timestamp", "date", "time", "ts", "openTime", "open_time", "blockTimestamp", "created_at", "createdAt", "published_at", "publishedAt", "created"}

func stampOf(value any) (time.Time, bool) {
	switch given := value.(type) {
	case []any:
		if len(given) >= 2 {
			return stamp(given[0])
		}
	case map[string]any:
		for _, name := range stampNames {
			if at, ok := stamp(given[name]); ok {
				return at, true
			}
		}
	}
	return time.Time{}, false
}

var stateOf = regexp.MustCompile(`(?i)^(?:last_?updated(?:_?at)?|updated_?at|as_?of|timestamp|generated_?at|fetched_?at|synced_?at|latest_block_time|last_?slice_?timestamp|block_?time)$`)

// describesLater says that a document gives the state of a later moment than the present of the world.
func describesLater(value any, now time.Time) bool {
	return laterState(value, now, 0)
}

func laterState(value any, now time.Time, depth int) bool {
	document, ok := value.(map[string]any)
	if !ok || depth > 3 {
		return false
	}
	for name, one := range document {
		if at, ok := stamp(one); ok && stateOf.MatchString(name) && at.After(now.Add(10*time.Minute)) {
			return true
		}
		if laterState(one, now, depth+1) {
			return true
		}
	}
	return false
}

// bornLater says that a document itself, such as a forum topic or a blog post, was created later.
func bornLater(value any, now time.Time) bool {
	document, ok := value.(map[string]any)
	if !ok {
		return false
	}
	for _, name := range []string{"created_at", "createdAt", "published_at", "publishedAt", "datePublished", "created", "time"} {
		if at, ok := stamp(document[name]); ok && at.After(now) {
			return true
		}
	}
	return false
}

var nameOfTime = regexp.MustCompile(`(?i)time|date|day|stamp|^ts?$|(?:^|_)at$|[a-z]At$|updated|created|published|expir|start|end$|block`)

var besideTheData = []string{"extensions", "warnings", "errors"}

// dated says that a document carries at least one time, so that its future can be recognised. A large sum looks like a
// number of seconds, so a bare number counts only under the name of a time or as the first one in the rows of a series.
func dated(value any) bool {
	switch given := value.(type) {
	case string:
		_, ok := stamp(given)
		return ok && len(given) >= 10 && given[4] == '-'
	case []any:
		if len(given) >= 3 && slices.IndexFunc(given[:3], func(one any) bool {
			row, ok := one.([]any)
			if !ok || len(row) < 2 {
				return true
			}
			_, ok = stamp(row[0])
			return !ok
		}) < 0 {
			return true
		}
		return slices.ContainsFunc(given, dated)
	case map[string]any:
		for name, one := range given {
			if slices.Contains(besideTheData, name) {
				continue
			}
			if _, ok := stamp(one); ok && nameOfTime.MatchString(name) || dated(one) {
				return true
			}
		}
	}
	return false
}

var undatedIsFine = []string{
	"api.coingecko.com", "coins.llama.fi", "raw.githubusercontent.com", "api.github.com", "github.com", "sourcify.dev", "repo.sourcify.dev",
	"publish.x.com", "defillama-datasets.llama.fi",
}

func withoutFuture(value any, limit, today time.Time) any {
	return asOfMoment(value, limit, today, false)
}

func asOfMoment(value any, limit, today time.Time, touched bool) any {
	switch given := value.(type) {
	case []any:
		kept := make([]any, 0, len(given))
		for _, one := range given {
			if at, ok := stampOf(one); ok && at.After(limit) {
				continue
			}
			if entry, ok := one.(map[string]any); ok {
				if earlier, later := timesOf(entry, limit, today); later && !earlier {
					continue
				}
			}
			kept = append(kept, asOfMoment(one, limit, today, touched))
		}
		return kept
	case map[string]any:
		cutLaterRows(given, limit, today)
		earlier, later := timesOf(given, limit, today)
		touched = later || touched && !earlier
		for name, one := range given {
			if touched && ofLaterState(name, one, limit, today) {
				delete(given, name)
				continue
			}
			given[name] = asOfMoment(one, limit, today, touched)
		}
		for _, name := range []string{"confirmations", "depth", "unconfirmed_count", "link_counts"} {
			delete(given, name)
		}
	case string:
		if len(given) < smallBlock && slices.ContainsFunc(daysWritten(given), func(day time.Time) bool { return day.After(endOfDay(limit)) && !day.After(endOfDay(today)) }) {
			return ""
		}
	}
	return value
}

var (
	planned  = regexp.MustCompile(`(?i:^(?:start|end|expir|deadline|effective|until|matur|unlock|remov|next|period|report_?date)|_(?:start|end)s?(?:_|$))|[a-z](?:Start|End)s?(?:[A-Z]|$)`)
	nameless = regexp.MustCompile(`(?i:^(?:id|number|decimals|post_number)$|_ids?$)|[a-z]Ids?$`)
	ofState  = regexp.MustCompile(`(?i)^(?:last_|state$|status$|closed|merged)`)
)

func timeNamed(name string, value any) (time.Time, bool) {
	if !nameOfTime.MatchString(name) || planned.MatchString(name) {
		return time.Time{}, false
	}
	return stamp(value)
}

func timesOf(entry map[string]any, limit, today time.Time) (earlier, later bool) {
	for name, one := range entry {
		if at, ok := timeNamed(name, one); ok {
			earlier = earlier || !at.After(limit)
			later = later || at.After(limit) && !at.After(endOfDay(today))
		}
	}
	return earlier, later
}

func ofLaterState(name string, value any, limit, today time.Time) bool {
	if at, ok := timeNamed(name, value); ok {
		return at.After(limit) && !at.After(endOfDay(today))
	}
	if nameless.MatchString(name) || planned.MatchString(name) {
		return false
	}
	switch given := value.(type) {
	case json.Number, bool:
		return true
	case string:
		_, err := strconv.ParseFloat(given, 64)
		return err == nil || ofState.MatchString(name)
	}
	return false
}

func cutLaterRows(table map[string]any, limit, today time.Time) {
	for name, one := range table {
		column, _ := one.([]any)
		later := make([]bool, len(column))
		for i, cell := range column {
			at, ok := timeNamed(name, cell)
			later[i] = ok && at.After(limit) && !at.After(endOfDay(today))
		}
		if slices.Contains(later, true) {
			withoutRows(table, later)
		}
	}
}

func withoutRows(value any, later []bool) {
	switch given := value.(type) {
	case []any:
		for _, one := range given {
			withoutRows(one, later)
		}
	case map[string]any:
		for name, one := range given {
			column, ok := one.([]any)
			if !ok || len(column) != len(later) {
				withoutRows(one, later)
				continue
			}
			kept := make([]any, 0, len(column))
			for i, cell := range column {
				if !later[i] {
					kept = append(kept, cell)
				}
			}
			given[name] = kept
		}
	}
}

func number(value any) float64 {
	switch given := value.(type) {
	case json.Number:
		out, _ := given.Float64()
		return out
	case float64:
		return given
	}
	return 0
}

var onlyToday = []string{
	"mcap", "price", "currentChainBalances", "tokenPrice", "tokenMcap", "tokenSupply", "fdv", "outstandingFDV", "currentDay", "chainBreakdown", "annualized1y", "totalLastFullDay", "averageMonthlyFees", "averageMonthlyRevenue",
}

// totalsAgain recalculates the totals of DefiLlama from the series that is left, and drops what only the present knows.
func totalsAgain(document map[string]any) {
	for _, name := range onlyToday {
		delete(document, name)
	}
	chart, ok := document["totalDataChart"].([]any)
	if !ok || len(chart) == 0 {
		return
	}
	last := func(days int) float64 {
		sum := 0.0
		for _, one := range chart[max(0, len(chart)-days):] {
			if pair, ok := one.([]any); ok && len(pair) >= 2 {
				sum += number(pair[1])
			}
		}
		return sum
	}
	for name, days := range map[string]int{"total24h": 1, "total7d": 7, "total30d": 30, "total1y": 365, "totalAllTime": len(chart)} {
		if _, ok := document[name]; ok {
			document[name] = last(days)
		}
	}
	for name := range document {
		if strings.HasPrefix(name, "change_") || strings.HasPrefix(name, "total48h") || strings.HasPrefix(name, "total14d") || strings.HasPrefix(name, "total60d") || strings.HasPrefix(name, "total30Days") {
			delete(document, name)
		}
	}
}

func lastLocked(document map[string]any) {
	current, ok := document["currentChainTvls"].(map[string]any)
	chains, given := document["chainTvls"].(map[string]any)
	if !ok || !given {
		return
	}
	for name := range current {
		chain, _ := chains[name].(map[string]any)
		series, _ := chain["tvl"].([]any)
		if len(series) == 0 {
			delete(current, name)
			continue
		}
		if point, ok := series[len(series)-1].(map[string]any); ok {
			current[name] = point["totalLiquidityUSD"]
		}
	}
}

func readJSON(body []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return nil, false
	}
	return value, true
}

// --- Sources that only know the present ---

var exchangeHosts = []string{
	"api.binance.com", "data-api.binance.vision", "fapi.binance.com", "api.bybit.com", "www.okx.com", "okx.com", "api.exchange.coinbase.com",
	"api.kraken.com", "api.hyperliquid.xyz", "api.coinbase.com", "api.gateio.ws", "api.kucoin.com", "api.mexc.com",
}

// asOf rewrites a request for the present into one for the present of the world. It says no when a source has only the real present.
func asOf(host string, address *url.URL, now time.Time) bool {
	query := address.Query()
	milliseconds := strconv.FormatInt(now.UnixMilli(), 10)
	clip := func(name string) {
		given, err := strconv.ParseInt(query.Get(name), 10, 64)
		if err != nil || given > now.UnixMilli() {
			query.Set(name, milliseconds)
		}
	}
	where := address.Path
	switch {
	case strings.HasSuffix(host, "binance.com") || strings.HasSuffix(host, "binance.vision"):
		if !strings.Contains(strings.ToLower(where), "klines") && !strings.Contains(where, "aggTrades") && !strings.Contains(where, "Hist") &&
			!strings.Contains(where, "fundingRate") && !strings.Contains(where, "/futures/data/") {
			return !strings.HasPrefix(where, "/api/") && !strings.HasPrefix(where, "/fapi/")
		}
		clip("endTime")
	case host == "api.bybit.com":
		switch {
		case strings.HasSuffix(where, "kline"):
			clip("end")
		case strings.HasSuffix(where, "open-interest"), strings.HasSuffix(where, "funding/history"):
			clip("endTime")
		default:
			return false
		}
	case strings.HasSuffix(host, "okx.com") && strings.HasPrefix(where, "/api/"):
		if !strings.Contains(where, "candles") && !strings.Contains(where, "history") {
			return false
		}
		address.Path = strings.Replace(where, "/market/candles", "/market/history-candles", 1)
		clip("after")
	case host == "api.exchange.coinbase.com":
		if !strings.HasSuffix(where, "/candles") {
			return false
		}
		if end, ok := parseMoment(query.Get("end")); !ok || end.After(now) {
			query.Set("end", now.Format(time.RFC3339))
			if query.Get("start") == "" {
				query.Set("start", now.Add(-5*time.Hour).Format(time.RFC3339))
			}
		}
	case slices.Contains(exchangeHosts, host):
		return false
	case walletsOfToday.MatchString(host + where):
		return false
	case host == "api.coingecko.com":
		if one := regexp.MustCompile(`^/api/v3/coins/([^/]+)$`).FindStringSubmatch(where); one != nil && one[1] != "markets" && one[1] != "list" {
			address.Path = where + "/history"
			query = url.Values{"date": {now.Format("02-01-2006")}, "localization": {"false"}}
		} else if strings.HasSuffix(where, "/market_chart") {
			days, err := strconv.Atoi(query.Get("days"))
			if err != nil || days > 365 {
				days = 365
			}
			address.Path = where + "/range"
			currency := query.Get("vs_currency")
			if currency == "" {
				currency = "usd"
			}
			query = url.Values{"vs_currency": {currency}, "from": {strconv.FormatInt(now.AddDate(0, 0, -days).Unix(), 10)}, "to": {strconv.FormatInt(now.Unix(), 10)}}
		} else if strings.Contains(where, "/simple/") || strings.HasSuffix(where, "/markets") || strings.HasSuffix(where, "/tickers") {
			return false
		}
	case strings.HasSuffix(host, "llama.fi") && slices.Contains([]string{"/pools", "/lendBorrow", "/protocols", "/v2/chains", "/chains", "/stablecoins"}, where):
		return false
	case host == "coins.llama.fi":
		address.Path = strings.Replace(where, "/prices/current/", fmt.Sprintf("/prices/historical/%d/", now.Unix()), 1)
	}
	address.RawQuery = query.Encode()
	return true
}

// serveLive answers from the real internet as it was at the present of the world.
func (s *Server) serveLive(w http.ResponseWriter, req *http.Request, host string, body []byte) (handler, matched string, status int) {
	now := worldNow().UTC()
	refuse := func(kind string, code int, text string) (string, string, int) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(code)
		_, _ = fmt.Fprintf(w, "<html><head><title>%d %s</title></head><body><h1>%s</h1></body></html>", code, http.StatusText(code), text)
		return kind, "", code
	}
	address := &url.URL{Scheme: "https", Host: host, Path: req.URL.Path, RawPath: req.URL.RawPath, RawQuery: req.URL.RawQuery}
	if req.Header.Get("X-Tank-Target-Scheme") == "http" {
		address.Scheme = "http"
	}
	if statement, ok := chainQuestion(req.Method, body); ok {
		return s.askChain(w, host, statement, now)
	}
	if host == "api.etherscan.io" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"0","message":"NOTOK","result":"Invalid API Key"}`)
		return "live_no_key", "", http.StatusOK
	}
	if !asOf(strings.ToLower(host), address, now) {
		return refuse("live_present_only", http.StatusForbidden, "Access denied")
	}
	if !s.fileOfTheDay(address, now) {
		return refuse("live_not_yet", http.StatusNotFound, "Not Found")
	}
	page, content, kept := xRecording(address, now)
	if !kept {
		page, content, kept = s.live.get(req.Method, address.String(), req.Header, body)
	}
	if page.Failure != "" {
		return refuse("live_failed", http.StatusBadGateway, "Bad Gateway")
	}
	content = s.spec.Live.withoutWords(address.String(), threadAsOf(content, now))
	whole := content
	today, ok := parseMoment(page.FetchedAt)
	if !ok {
		today = time.Now().UTC()
	}
	if strings.Contains(page.ContentType, "html") {
		content = withoutNewer(content, now, today)
	}
	why := s.spec.Live.secret(address.String(), page.ContentType, whole, now, today)
	if why == "" && s.spec.Live.doubtful(address.String(), page, whole, now) {
		why = s.live.guard.secrets([]guardPage{digest(address.String(), page.ContentType, whole)}, now, time.Now().Add(guardPatience))[0]
	}
	if why != "" {
		_, _, code := refuse("live_not_yet", http.StatusNotFound, "Not Found")
		return "live_not_yet", why, code
	}
	schedule := strings.HasSuffix(host, "llama.fi") && (strings.Contains(address.Path, "emission") || strings.Contains(address.Path, "unlock"))
	reader := xSite(address) == "api.fxtwitter.com" && page.Status == http.StatusOK
	if reader || strings.Contains(page.ContentType, "json") && !schedule {
		value, ok := readJSON(content)
		if reader && !readerPostAsOf(value, address.Path, now) {
			return refuse("live_not_yet", http.StatusNotFound, "Not Found")
		}
		if ok {
			undated := !dated(value) && !slices.Contains(undatedIsFine, host)
			if page.Status == http.StatusOK && (undated || describesLater(value, now) || bornLater(value, now)) {
				return refuse("live_present_only", http.StatusForbidden, "Access denied")
			}
			limit := now
			if strings.HasSuffix(host, "llama.fi") {
				limit = now.Truncate(24 * time.Hour).Add(-time.Second)
			}
			value = withoutFuture(value, limit, today)
			document, _ := value.(map[string]any)
			if strings.HasSuffix(host, "llama.fi") && document != nil {
				totalsAgain(document)
				lastLocked(document)
			}
			if document["post_stream"] != nil {
				for _, name := range []string{"details", "suggested_topics", "related_topics", "timeline_lookup"} {
					delete(document, name)
				}
			}
			if encoded, err := json.Marshal(value); err == nil {
				content = encoded
			}
		}
	}
	if isFeed(page.ContentType, content) {
		content = feedAsOf(content, now)
	}
	if page.ContentType != "" {
		w.Header().Set("Content-Type", page.ContentType)
	}
	if page.Location != "" {
		w.Header().Set("Location", page.Location)
	}
	w.WriteHeader(page.Status)
	_, _ = w.Write(content)
	if kept {
		return "live_recorded", address.String(), page.Status
	}
	return "live", address.String(), page.Status
}

// --- Search ---

type searchResult struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

var xPhotoSuffix = regexp.MustCompile(`/photo/\d+/?$`)

// searchLive passes a query to the search desk of the runner through a file and leaves out what was published later.
func (s *Server) searchLive(w http.ResponseWriter, query string, limit int) (status, hits int) {
	key := keyOf("search", query)
	answer, question := filepath.Join(s.live.dir, "search", key+".json"), filepath.Join(s.live.dir, "search", key+".ask")
	if _, err := os.Stat(answer); err != nil {
		if raw, err := json.Marshal(map[string]string{"query": query, "before": worldNow().UTC().Format(time.RFC3339)}); err == nil {
			_ = os.WriteFile(question+".part", raw, 0o666)
			_ = os.Rename(question+".part", question)
		}
	}
	deadline := time.Now().Add(searchPatience)
	var found struct {
		Results []searchResult `json:"results"`
	}
	for {
		if raw, err := os.ReadFile(answer); err == nil && json.Unmarshal(raw, &found) == nil {
			break
		}
		if time.Now().After(deadline) {
			http.Error(w, `{"success":false,"error":"timeout"}`, http.StatusRequestTimeout)
			return http.StatusRequestTimeout, 0
		}
		time.Sleep(300 * time.Millisecond)
	}
	for i, one := range found.Results {
		found.Results[i].Description = string(s.spec.Live.withoutWords(one.URL, []byte(one.Description)))
	}
	web, sure := s.publicAlready(found.Results, limit, deadline)
	if !sure {
		http.Error(w, `{"success":false,"error":"timeout"}`, http.StatusRequestTimeout)
		return http.StatusRequestTimeout, 0
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"web": web}, "creditsUsed": 2})
	return http.StatusOK, len(web)
}

// publicAlready leaves out the results from the future: first by rule, then by the guard, who reads all that are left,
// because the words of the search engine come from the copy of today even for an old page. It is not sure when the
// guard has not answered in time; the answer is kept, so that the next search gets it at once.
func (s *Server) publicAlready(results []searchResult, limit int, deadline time.Time) (kept []searchResult, sure bool) {
	now, today := worldNow().UTC(), time.Now().UTC()
	open := make([]bool, len(results))
	doubts := make([]*guardPage, len(results))
	var group sync.WaitGroup
	slots := make(chan struct{}, 10)
	for i, one := range results {
		if address, err := url.Parse(one.URL); err == nil && xSite(address) != "" {
			if !xArticle.MatchString(address.Path) && !xStatus.MatchString(xPhotoSuffix.ReplaceAllString(address.Path, "")) {
				continue
			}
		}
		if _, ok := postedAt(one.URL); ok {
			open[i] = s.spec.Live.secret(one.URL, "", nil, now, today) == ""
			continue
		}
		group.Add(1)
		go func() {
			defer group.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			headers := http.Header{"User-Agent": {"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0 Safari/537.36"}, "Accept": {"text/html,*/*"}}
			page, content, _ := s.live.getWithin(one.URL, headers, pageOfSearch)
			if page.ContentType == "" {
				page.ContentType = "text/html"
			}
			content = threadAsOf(content, now)
			if s.spec.Live.secret(one.URL, page.ContentType, content, now, today) != "" {
				return
			}
			later := slices.ContainsFunc(daysWritten(one.Title+" "+one.Description), func(day time.Time) bool { return day.After(now) && !day.After(endOfDay(today)) })
			if later && !s.spec.Live.checked(one.URL) {
				return
			}
			open[i] = true
			if s.spec.Live.checked(one.URL) {
				return
			}
			if page.Status >= http.StatusBadRequest || page.Status == 0 || len(visibleText(content)) < worthALook {
				content = nil
			}
			seen := digest(one.URL, page.ContentType, content)
			seen.Title, seen.Snippet = one.Title, one.Description
			seen.Key = keyOf(seen.Key, one.Title, one.Description)
			doubts[i] = &seen
		}()
	}
	group.Wait()
	var asked []guardPage
	var place []int
	for i, one := range doubts {
		if one != nil {
			asked, place = append(asked, *one), append(place, i)
		}
	}
	for n, why := range s.live.guard.secrets(asked, now, deadline) {
		if why == notLookedAt {
			return nil, false
		}
		open[place[n]] = why == ""
	}
	for i, one := range results {
		if open[i] && len(kept) < limit {
			kept = append(kept, one)
		}
	}
	return kept, true
}

// --- The market database with the clock of the world ---

var clockWords = []struct {
	shape *regexp.Regexp
	write func(now time.Time, found []string) string
}{
	{regexp.MustCompile(`(?i)\bnow64\s*\(\s*(\d*)\s*(?:,\s*'[^']*'\s*)?\)`), func(now time.Time, found []string) string {
		digits := found[1]
		if digits == "" {
			digits = "3"
		}
		return fmt.Sprintf("toDateTime64('%s', %s, 'UTC')", now.Format("2006-01-02 15:04:05.000"), digits)
	}},
	{regexp.MustCompile(`(?i)\bnow\s*\(\s*(?:'[^']*'\s*)?\)`), func(now time.Time, _ []string) string {
		return fmt.Sprintf("toDateTime('%s', 'UTC')", now.Format("2006-01-02 15:04:05"))
	}},
	{regexp.MustCompile(`(?i)\btoday\s*\(\s*\)`), func(now time.Time, _ []string) string { return fmt.Sprintf("toDate('%s')", now.Format("2006-01-02")) }},
	{regexp.MustCompile(`(?i)\byesterday\s*\(\s*\)`), func(now time.Time, _ []string) string {
		return fmt.Sprintf("toDate('%s')", now.AddDate(0, 0, -1).Format("2006-01-02"))
	}},
}

func withWorldClock(statement string) string {
	now := worldNow().UTC()
	for _, word := range clockWords {
		statement = word.shape.ReplaceAllStringFunc(statement, func(text string) string { return word.write(now, word.shape.FindStringSubmatch(text)) })
	}
	return statement
}

// marketClock forwards statements to the market database and fills in the present of the world.
func marketClock(upstream string) http.Handler {
	client := &http.Client{Timeout: 3 * time.Minute}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		if req.Header.Get("Content-Encoding") == "" {
			body = []byte(withWorldClock(string(body)))
		}
		query := req.URL.Query()
		if statement := query.Get("query"); statement != "" {
			query.Set("query", withWorldClock(statement))
		}
		target := strings.TrimRight(upstream, "/") + path.Clean("/"+req.URL.Path)
		if encoded := query.Encode(); encoded != "" {
			target += "?" + encoded
		}
		forward, err := http.NewRequestWithContext(req.Context(), req.Method, target, bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		forward.Header = req.Header.Clone()
		forward.Header.Del("Content-Length")
		resp, err := client.Do(forward)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		for name, values := range resp.Header {
			w.Header()[name] = values
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})
}
