package entryerrors

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const feedURL = "https://example.org/rss"

var seenAt = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

func xError(account any, reason string) contracts.EntryError {
	return FromReport(record.Record{"account": account, "reason": reason})
}

func runError(status int) contracts.EntryError {
	return FromReport(record.Record{
		"account": nil, "reason": RunFailure, "error": "Client error",
		"response": record.Record{"status": status, "reason_phrase": "Bad", "body": "", "body_bytes": 0},
	})
}

type polls struct {
	t        *testing.T
	reported map[string]string
	at       time.Time
}

func (p *polls) poll(readOK bool, errs ...contracts.EntryError) (reported []contracts.EntryError) {
	p.t.Helper()
	fresh, keys, seen, err := Fresh("S29", feedURL, errs, p.reported)
	if err != nil {
		p.t.Fatal(err)
	}
	if len(fresh) != len(keys) {
		p.t.Fatalf("%d errors with %d keys", len(fresh), len(keys))
	}
	p.reported, _ = Remember(p.reported, seen, readOK, p.at)
	return fresh
}

func TestPort_x_account_failures_are_keyed_by_account(t *testing.T) {
	p := &polls{t: t, at: seenAt}
	first := []contracts.EntryError{
		xError("alice", "MISSING_FROM_RUN"), xError("bob", "MISSING_FROM_RUN"), xError(nil, "RUN_DEGRADED"),
	}
	fresh := p.poll(true, first...)
	if len(fresh) != 3 {
		t.Fatalf("fresh = %v", fresh)
	}
	text := Notice{SourceID: "S29", SourceName: "X", FeedURL: feedURL, SeenAt: seenAt, Errors: fresh}.Message().Text
	for _, part := range []string{"аккаунт @alice", "аккаунт @bob", "весь запуск сбора X"} {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in %q", part, text)
		}
	}
	again := append(slices.Clone(first), xError("Alice", "MISSING_FROM_RUN"), xError("carol", "MISSING_FROM_RUN"))
	fresh = p.poll(true, again...)
	if len(fresh) != 1 || fresh[0].Extra["account"] != "carol" {
		t.Errorf("fresh = %v", fresh)
	}
}

func TestPort_failed_x_run_is_reported_once_per_failure_episode_and_status(t *testing.T) {
	for _, c := range []struct {
		statuses []int
		reported []int
	}{
		{[]int{400, 400}, []int{400}},
		{[]int{400, 201, 400}, []int{400, 400}},
		{[]int{400, 401}, []int{400, 401}},
	} {
		p := &polls{t: t, at: seenAt}
		var reported []int
		for _, status := range c.statuses {
			if status == 201 {
				p.poll(true)
				continue
			}
			for range p.poll(false, runError(status)) {
				reported = append(reported, status)
			}
		}
		if !slices.Equal(reported, c.reported) {
			t.Errorf("%v reported %v, want %v", c.statuses, reported, c.reported)
		}
	}
}

func TestPort_referenced_post_http_error_is_reported_once_per_referenced_post(t *testing.T) {
	unread := func(id, reason string) contracts.EntryError {
		return FromReport(record.Record{
			"account": "alice", "reason": reason, "referenced_post": record.Record{"relation": "linked", "id": id},
		})
	}
	p := &polls{t: t, at: seenAt}
	if fresh := p.poll(true, unread("40", "PUBLIC_POST_HTTP_404")); len(fresh) != 1 {
		t.Fatalf("fresh = %v", fresh)
	}
	fresh := p.poll(true, unread("40", "PUBLIC_POST_HTTP_403"), unread("41", "PUBLIC_POST_HTTP_404"))
	if len(fresh) != 1 || record.Path(fresh[0].Extra, "referenced_post", "id") != "41" {
		t.Errorf("fresh = %v", fresh)
	}
}

func TestPort_burst_of_broken_entries_is_one_message_clipped_to_telegram_limit(t *testing.T) {
	notice := Notice{SourceID: "S30", FeedURL: feedURL, SeenAt: seenAt}
	for i := range 60 {
		notice.Errors = append(notice.Errors, contracts.EntryError{
			EntryIndex: &i, Reason: "ENTRY_WITHOUT_ID_OR_URL",
			Entry: record.Record{"title": fmt.Sprintf("Broken entry %d %s", i, strings.Repeat("\U0001f680", 150))},
		})
	}
	message := notice.Message()
	if units := escapedUnits(message.Text); units > CaptionLimit {
		t.Errorf("the caption has %d units", units)
	}
	if !strings.Contains(message.Text, "Новых записей с ошибкой: 60\n\n1. ") ||
		!strings.HasSuffix(message.Text, "; в приложенном файле") {
		t.Errorf("caption = %q", message.Text)
	}
	if message.Document == nil || message.Document.Filename != "entry-errors.txt" ||
		!strings.Contains(message.Document.Text, "\n\n60. ") || strings.Contains(message.Document.Text, "и ещё") {
		t.Errorf("document = %+v", message.Document)
	}
}

func TestReportedErrorsKeepTheDateLastSeen(t *testing.T) {
	reported := map[string]string{
		"old": "2026-07-25", "edge": "2026-07-26", "seen": "2026-10-23", "apify:400": "2026-10-24",
	}
	before := maps.Clone(reported)
	next, changed := Remember(reported, []string{"seen", "new"}, false, seenAt)
	want := map[string]string{
		"edge": "2026-07-26", "seen": "2026-10-24", "new": "2026-10-24", "apify:400": "2026-10-24",
	}
	if !changed || !maps.Equal(next, want) || !maps.Equal(reported, before) {
		t.Errorf("next = %v, changed = %v, given = %v", next, changed, reported)
	}
	if _, changed = Remember(next, []string{"seen"}, false, seenAt.Add(time.Hour)); changed {
		t.Error("the same day rewrites the row")
	}
	next, changed = Remember(next, nil, true, seenAt)
	delete(want, "apify:400")
	if !changed || !maps.Equal(next, want) {
		t.Errorf("after a good run = %v", next)
	}
	if next, changed = Remember(nil, nil, true, seenAt); changed || next == nil {
		t.Errorf("nothing reported = %v, %v", next, changed)
	}
}

func TestNoticeKeyDependsOnTheErrorsAndTheTime(t *testing.T) {
	key, err := NoticeKey("S30", []string{"b", "a"}, seenAt)
	if err != nil {
		t.Fatal(err)
	}
	other, err := NoticeKey("S30", []string{"a", "b"}, seenAt)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := record.SHA256([]any{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "entry-errors:S30:" + digest + ":20261024T120000"; key != want || other != want {
		t.Errorf("keys = %q and %q, want %q", key, other, want)
	}
}

func TestXListRunErrorKeyAndReset(t *testing.T) {
	first := contracts.EntryError{Reason: XListFailure, Error: "X_LIST_HTTP_401"}
	second := contracts.EntryError{Reason: XListFailure, Error: "X_LIST_HTTP_403"}
	k1, err := Key("S29", "https://api.apify.com/v2/actors/a/run-sync", first)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := Key("S29", "https://api.apify.com/v2/actors/a/run-sync", second)
	if err != nil {
		t.Fatal(err)
	}
	if k1 != "xlist:X_LIST_HTTP_#" || k1 != k2 {
		t.Fatalf("keys = %q, %q", k1, k2)
	}
	next, changed := Remember(map[string]string{k1: "2026-10-24"}, nil, true, seenAt)
	if !changed || len(next) != 0 {
		t.Fatalf("after recovery: next=%v changed=%v", next, changed)
	}
}
