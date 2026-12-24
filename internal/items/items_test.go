package items

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func text(s string) *string { return &s }

func TestIDIsStableAndLooksLikeAnItemID(t *testing.T) {
	id := ID("S01", "a")
	if id != "ITM-Q1AAHMHXTZNQZXBKXEX6SY7Z10" || !regexp.MustCompile(`^ITM-[0-9A-HJKMNP-TV-Z]{26}$`).MatchString(id) {
		t.Fatal(id)
	}
	if ID("S01", "a") != id || ID("S01", "b") == id || ID("S0", "1a") == id || ID("S02", "a") == id {
		t.Fatal("ids do not follow the identity of the publication")
	}
	web := "web-" + strings.Repeat("0", 32)
	if ID("WEB", web) != web {
		t.Fatal("a page keeps the id it was given")
	}
	if got := ID("WEB", "x"); !regexp.MustCompile(`^web-[0-9a-f]{32}$`).MatchString(got) {
		t.Fatal(got)
	}
}

func TestExternalIDIsKeptUntilItIsTooLongForTheIndex(t *testing.T) {
	kept := []string{"", " 2001 ", "okx|SWAP|x", strings.Repeat("a", 1000), strings.Repeat("ю", 1000)}
	for _, raw := range kept {
		if ExternalID(raw) != raw {
			t.Errorf("%.20q was changed", raw)
		}
	}
	for _, raw := range []string{strings.Repeat("a", 1001), strings.Repeat("字", 1000)} {
		if got := ExternalID(raw); got != record.SHA256Bytes([]byte(raw)) {
			t.Errorf("%.20q became %s", raw, got)
		}
	}
	if got := ExternalID("a\x00b"); got != "ab" {
		t.Errorf("got %q", got)
	}
}

func TestContentHashRefusesWhatIsNotText(t *testing.T) {
	for _, row := range []record.Record{{"title": nil}, {"text": []any{}}} {
		_, err := ContentHash(row)
		var kinded fault.Kinded
		if !errors.As(err, &kinded) || kinded.ErrorKind() != string(fault.TypeError) {
			t.Errorf("%v: %v", row, err)
		}
	}
}

func TestViewHidesWhatOnlyTankUses(t *testing.T) {
	hidden := []string{"repository", "assets", "cms", "media", "recaptured", "published_reason"}
	meta := record.Record{"tags": []any{"x"}, "item_id": "forged", "text": "forged", "published_at": "forged"}
	for _, name := range hidden {
		meta[name] = "secret"
	}
	item := rows.Item{
		ItemID: "ITM-1", SourceID: "S25", ExternalID: "e", Meta: meta, Status: rows.ItemWithAgent,
		Relevance: new(float64), ObservedAt: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
	}
	view := View(item)
	left := []string{
		"deferrable", "extraction_status", "observation_count", "observed_feeds", "status", "filter_score",
		"outcome", "route", "session_id", "external_id",
	}
	for _, name := range append(hidden, left...) {
		if _, shown := view[name]; shown {
			t.Errorf("%s is shown", name)
		}
	}
	if view["item_id"] != "ITM-1" || view["text"] != nil || view["title"] != "" || view["published_at"] != nil {
		t.Errorf("columns lost against meta: %v", view)
	}
	record.List(view, "tags")[0] = "changed"
	if record.List(meta, "tags")[0] != "x" {
		t.Error("the view shares its lists with the item")
	}
}

func TestViewShowsTheResultOfEarlierWork(t *testing.T) {
	for _, c := range []struct {
		status   rows.ItemStatus
		outcome  *string
		decision any
		reason   any
	}{
		{rows.ItemDone, text("NO_EVENT: advertising"), "NO_EVENT", "advertising"},
		{rows.ItemDone, text("SESSION_FAILED"), nil, nil},
		{rows.ItemFailed, text("AGENT_INCOMPLETE"), nil, "AGENT_INCOMPLETE"},
		{rows.ItemFailed, text("SESSION_FAILED"), nil, "SESSION_FAILED"},
		{rows.ItemFailed, text("ReadTimeout"), nil, nil},
		{rows.ItemDone, nil, nil, nil},
	} {
		view := View(rows.Item{SourceID: "S01", Status: c.status, Outcome: c.outcome, Route: &rows.Route{Reanalysis: 2}})
		if view["extraction_decision"] != c.decision || view["extraction_reason"] != c.reason {
			t.Errorf("%s %v: %v %v", c.status, c.outcome, view["extraction_decision"], view["extraction_reason"])
		}
		if n, _ := record.Int(view, "reanalysis_attempt"); n != 2 {
			t.Error("the number of the analysis is missing")
		}
	}
}

func TestSearchQuery(t *testing.T) {
	for _, c := range []struct {
		text, want string
		ok         bool
	}{
		{"", "", true},
		{" \t\u00a0", "", true},
		{"btc", "'btc':*", true},
		{"BTC/USDT  Perpetual", "'btc/usdt':* & 'perpetual':*", true},
		{"etf ETF", "'etf':*", true},
		{"SEC's", "'sec''s':*", true},
		{`a\b & ! ?!`, `'a\\b':*`, true},
		{"?! -- _", "", false},
		{"Ёлка", "'ёлка':*", true},
		{"ΟΔΟΣ İSTANBUL", "'οδοσ':* & 'istanbul':*", true},
		{"x\x00y", "'xy':*", true},
	} {
		if got, ok := SearchQuery(c.text); got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v", c.text, got, ok)
		}
	}
}

func TestClipHitsKeepsEveryHit(t *testing.T) {
	long := strings.Repeat("Слово \"x\"\n🙂 ", 3000)
	views := []record.Record{{"item_id": "0", "text": "short", "url": "u"}}
	for range 18 {
		views = append(views, record.Record{"item_id": "1", "text": long, "url": "u"})
	}
	views = append(views, record.Record{"item_id": "2", "text": "", "quoted": long, "title": long})
	const limit = 36000
	clipped := ClipHits(views, limit)
	if len(clipped) != len(views) || encodedSize(clipped) > limit+len(views)+1 {
		t.Fatalf("%d hits, %d bytes", len(clipped), encodedSize(clipped))
	}
	if record.Str(clipped[0], "text") != "short" || record.Str(views[1], "text") != long {
		t.Error("a short hit or the source was changed")
	}
	share := limit / len(views)
	for _, hit := range clipped[1:19] {
		body := record.Str(hit, "text")
		if !strings.HasSuffix(body, " …") || !strings.HasPrefix(long, strings.TrimSuffix(body, " …")) || !utf8.ValidString(body) {
			t.Fatalf("%.40q", body)
		}
		if size := encodedSize(hit); size > share || size < share-20 {
			t.Errorf("%d bytes of %d are used", size, share)
		}
	}
	same := ClipHits(views[:1], limit)
	if record.Str(same[0], "text") != "short" || ClipHits(nil, limit) != nil {
		t.Error("hits that fit were changed")
	}
}

func TestClipHitsWithoutRoomLeavesOnlyTheMark(t *testing.T) {
	hit := ClipHits([]record.Record{{"url": strings.Repeat("u", 100), "text": strings.Repeat("t", 100)}}, 50)[0]
	if record.Str(hit, "text") != " …" {
		t.Fatal(hit)
	}
}
