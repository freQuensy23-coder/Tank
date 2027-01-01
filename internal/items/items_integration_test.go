//go:build integration

package items_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

var now = testkit.Now()

func ptr[T any](v T) *T { return &v }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func inTx(t *testing.T, s *store.Store, fn func(ctx context.Context, tx store.Tx) error) {
	t.Helper()
	must(t, s.InTx(testkit.Context(t), fn))
}

func news(source, external, title, body string) rows.Item {
	hash, _ := items.ContentHash(record.Record{"title": title, "text": body})
	return rows.Item{
		ItemID: items.ID(source, external), SourceID: source, ExternalID: items.ExternalID(external),
		Title: ptr(title), Body: ptr(body), ContentHash: ptr(hash), ObservedAt: now, Status: rows.ItemNew,
	}
}

func insert(t *testing.T, s *store.Store, list ...rows.Item) {
	t.Helper()
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		for _, item := range list {
			if ok, err := newsdb.Insert(ctx, tx, item); err != nil || !ok {
				return fmt.Errorf("insert %s: %v %w", item.ItemID, ok, err)
			}
		}
		return nil
	})
}

func find(t *testing.T, s *store.Store, q items.Query) string {
	t.Helper()
	found, err := items.Search(testkit.Context(t), s, q)
	must(t, err)
	names := make([]string, len(found))
	for i, item := range found {
		names[i] = item.ExternalID
	}
	return strings.Join(names, " ")
}

func TestSearchFindsWordsByTheirBeginning(t *testing.T) {
	s := testkit.Postgres(t)
	insert(t, s,
		news("S01", "px-1", "Bitget lists BTC/USDT perpetual", "see app.uniswap.org and uniswap.org/blog"),
		news("S01", "px-2", "Биржа ДОБАВИТ токен O'Neil", "fee-switch vote, BTC-USDT-SWAP, S-10, 1.5% & more"),
		news("S01", "px-3", "ΟΔΟΣ İSTANBUL", "raises $2.5B at v1.2.3 on 2026-12-24"),
	)
	for text, want := range map[string]string{
		"btc":                     "px-1 px-2",
		"BTC":                     "px-1 px-2",
		"usdt":                    "px-2",
		"BTC/USDT":                "px-1",
		"uniswap":                 "px-1",
		"uniswap.org":             "px-1",
		"perp":                    "px-1",
		"lists perpetual":         "px-1",
		"perpetual   lists":       "px-1",
		"list vote":               "",
		"etual":                   "",
		"добавит":                 "px-2",
		"O'Neil":                  "px-2",
		"fee-switch":              "px-2",
		"BTC-USDT":                "px-2",
		"S-1":                     "px-2",
		"& vote":                  "px-2",
		"vote | perpetual":        "",
		"!vote":                   "px-2",
		"vote:* <-> (more)":       "px-2",
		`back\slash`:              "",
		`'`:                       "",
		"%":                       "",
		"vote\x00":                "px-2",
		"ΟΔΟΣ":                    "px-3",
		"İSTANBUL":                "px-3",
		"$2.5B":                   "px-3",
		"v1.2":                    "px-3",
		"2026-12":                 "px-3",
		"":                        "px-1 px-2 px-3",
		" \n":                     "px-1 px-2 px-3",
		strings.Repeat("a", 5000): "",
	} {
		got := strings.Fields(find(t, s, items.Query{Text: text}))
		slices.Sort(got)
		if strings.Join(got, " ") != want {
			t.Errorf("%.40q finds %v, want %q", text, got, want)
		}
	}
}

func TestSearchFiltersOrdersAndLimits(t *testing.T) {
	s := testkit.Postgres(t)
	add := func(source, name string, age time.Duration, change func(*rows.Item)) {
		item := news(source, name, "Fed", name)
		item.ObservedAt = now.Add(-age)
		change(&item)
		insert(t, s, item)
	}
	keep := func(*rows.Item) {}
	status := func(to rows.ItemStatus) func(*rows.Item) { return func(i *rows.Item) { i.Status = to } }
	add("S01", "a", time.Hour, keep)
	add("S02", "b", 0, status(rows.ItemFilteredOut))
	add("WEB", "web-1", 2*time.Hour, status(rows.ItemEvidence))
	add("S01", "old", 72*time.Hour, status(rows.ItemExpired))
	add("S01", "base", 3*time.Hour, func(i *rows.Item) { i.Status, i.ContentHash = rows.ItemBaseline, nil })
	add("S01", "unread", 0, func(i *rows.Item) { i.ContentHash = nil })
	add("S01", "copy", 0, func(i *rows.Item) { i.Status, i.DuplicateOf = rows.ItemDuplicate, ptr(items.ID("S01", "a")) })
	since := now.Add(-2 * time.Hour)
	for _, c := range []struct {
		query items.Query
		want  string
	}{
		{items.Query{Text: "fed"}, "b a base old"},
		{items.Query{}, "b a base old"},
		{items.Query{Text: "fed", Limit: 2}, "b a"},
		{items.Query{Text: "fed", Since: &since}, "b a"},
		{items.Query{SourceIDs: []string{"S01", "S77"}}, "a base old"},
		{items.Query{SourceIDs: []string{"WEB"}}, ""},
		{items.Query{Text: "a", SourceIDs: []string{"S01"}, Since: &since, Limit: 5}, "a"},
	} {
		if got := find(t, s, c.query); got != c.want {
			t.Errorf("%+v finds %q, want %q", c.query, got, c.want)
		}
	}
	same := make([]rows.Item, 25)
	for i := range same {
		same[i] = news("S09", fmt.Sprintf("n%d", i), "Fed", fmt.Sprint(i))
	}
	insert(t, s, same...)
	found, err := items.Search(testkit.Context(t), s, items.Query{SourceIDs: []string{"S09"}})
	must(t, err)
	if len(found) != 20 || !slices.IsSortedFunc(found, func(a, b rows.Item) int { return strings.Compare(a.ItemID, b.ItemID) }) {
		t.Fatalf("%d hits in the wrong order", len(found))
	}
}

func TestSearchReadsLongTexts(t *testing.T) {
	s := testkit.Postgres(t)
	body := strings.Repeat("слово word ", 5000) + "needle " + strings.Repeat("x ", 30000) + "beyond"
	insert(t, s, news("S01", "long", "Long", body))
	if got := find(t, s, items.Query{Text: "needle"}); got != "long" {
		t.Fatalf("a word after 40,000 bytes is not found: %q", got)
	}
	if got := find(t, s, items.Query{Text: "beyond"}); got != "" {
		t.Fatalf("a word after 100,000 characters is found: %q", got)
	}
	found, err := items.Search(testkit.Context(t), s, items.Query{})
	must(t, err)
	if *found[0].Body != body {
		t.Fatal("the stored text was cut")
	}
}

func worstTexts() map[string]string {
	build := func(word func(i int) string) string {
		var text strings.Builder
		size := 0
		for i := 0; size < 100000; i++ {
			next := word(i) + " "
			text.WriteString(next)
			size += len([]rune(next))
		}
		return text.String()
	}
	digits := func(first rune, i, width int) string {
		out := make([]rune, width)
		for at := range out {
			out[at] = first + rune(i%40)
			i /= 40
		}
		return string(out)
	}
	pair := func(i int) string { return string([]rune{'𠀀' + rune(i%200), '𠀀' + rune(i/200)}) }
	return map[string]string{
		"short pairs":    build(func(i int) string { return pair(i) + "-" + pair(39999-i) }),
		"longer pairs":   build(func(i int) string { return pair(i) + "a-" + pair(39999-i) + "b" }),
		"three letters":  build(func(i int) string { return digits('一', i, 3) }),
		"two letters":    build(func(i int) string { return digits('一', i*7, 2) + digits('丨', i/40, 1) }),
		"four bytes":     build(func(i int) string { return digits('𠀀', i, 3) }),
		"hyphenated":     build(func(i int) string { return digits('𠀀', i, 3) + "-" + digits('𠀠', i, 3) }),
		"long compounds": build(func(i int) string { return strings.Repeat(digits('𠀀', i, 3)+"-", 20) + "a" }),
		"links":          build(func(i int) string { return fmt.Sprintf("a%d.com/%d", i, i) }),
		"numbers":        build(func(i int) string { return fmt.Sprint(i) }),
	}
}

func TestTheWorstTextsStillFitTheSearchColumn(t *testing.T) {
	s := testkit.Postgres(t)
	for name, body := range worstTexts() {
		item := news("S01", name, strings.Repeat("𠀀b ", 400), body)
		err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
			_, err := newsdb.Insert(ctx, tx, item)
			return err
		})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var size int
		must(t, s.Pool().QueryRow(testkit.Context(t), "SELECT octet_length(search::text) FROM tank.items WHERE item_id = $1", item.ItemID).Scan(&size))
		t.Logf("%s: %d bytes of search data", name, size)
	}
}

func TestTheLongestExternalIDsFitTheUniqueIndex(t *testing.T) {
	s := testkit.Postgres(t)
	noise := func(alphabet []rune, n int) string {
		out := make([]rune, 0, n)
		for i := 0; len(out) < n; i++ {
			for _, b := range sha256.Sum256([]byte(fmt.Sprint(i))) {
				out = append(out, alphabet[int(b)%len(alphabet)])
			}
		}
		return string(out[:n])
	}
	wide := make([]rune, 256)
	for i := range wide {
		wide[i] = '𠀀' + rune(i*61)
	}
	for _, raw := range []string{
		noise([]rune(hex.EncodeToString([]byte("abcdefghijklmnopqrstuvwxyz"))), 1000), noise(wide, 650), noise(wide, 651),
		noise(wide, 1000), noise(wide, 5000),
	} {
		insert(t, s, news("S01", raw, "t", "b"))
		known, err := newsdb.Known(testkit.Context(t), s, "S01", []string{items.ExternalID(raw)})
		must(t, err)
		if len(known) != 1 {
			t.Fatalf("an id of %d bytes is not found again", len(raw))
		}
	}
}

func publication(a, b rows.Item) bool {
	if a.URL != nil && b.URL != nil && strings.TrimSuffix(*a.URL, "/") == strings.TrimSuffix(*b.URL, "/") {
		return true
	}
	return a.PublishedAt == nil || b.PublishedAt == nil || a.PublishedAt.Sub(*b.PublishedAt).Abs() <= 24*time.Hour
}

func original(t *testing.T, s *store.Store, item rows.Item) string {
	t.Helper()
	var id string
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		if err := items.LockContents(ctx, tx, []string{*item.ContentHash}); err != nil {
			return err
		}
		found, ok, err := items.FindOriginal(ctx, tx, item, publication)
		if ok != (found != "") {
			t.Errorf("%q %v", found, ok)
		}
		id = found
		return err
	})
	return id
}

func release(external, link string, published time.Time) rows.Item {
	item := news("S10", external, "OKX to support migration", "")
	item.URL, item.PublishedAt = &link, &published
	return item
}

func TestPort_same_text_is_one_publication_by_url_or_publication_time(t *testing.T) {
	s := testkit.Postgres(t)
	july := time.Date(2026, 7, 14, 10, 0, 16, 123e6, time.UTC)
	september := time.Date(2026, 9, 21, 13, 33, 20, 0, time.UTC)
	first := release("first", "https://www.okx.com/help/okx-to-support-migration", july)
	insert(t, s, first)
	for _, c := range []struct {
		item rows.Item
		want string
	}{
		{release("regional", "https://www.okx.com/en-eu/help/okx-to-support-migration", july), first.ItemID},
		{release("redated", "https://www.okx.com/help/okx-to-support-migration/", september), first.ItemID},
		{release("later", "https://www.okx.com/help/okx-to-support-migration-2", september), ""},
	} {
		if got := original(t, s, c.item); got != c.want {
			t.Errorf("%s is a copy of %q, want %q", c.item.ExternalID, got, c.want)
		}
	}
}

func TestPort_templated_release_on_a_new_date_is_a_new_item_not_a_duplicate(t *testing.T) {
	s := testkit.Postgres(t)
	september := time.Date(2026, 9, 16, 18, 0, 0, 0, time.UTC)
	insert(t, s, release("september", "https://fed/september", september))
	october := release("october", "https://fed/october", september.AddDate(0, 0, 42))
	if got := original(t, s, october); got != "" {
		t.Fatalf("a copy of %s", got)
	}
	nearly := release("nearly", "https://fed/nearly", september.Add(25*time.Hour))
	if got := original(t, s, nearly); got != "" {
		t.Fatalf("a release 25 hours later is a copy of %s", got)
	}
}

func TestPort_recapture_releases_a_skipped_duplicate_for_the_next_poll(t *testing.T) {
	s := testkit.Postgres(t)
	first := release("first", "https://fed/x", now)
	copied := release("copy", "https://fed/x", now)
	copied.Status, copied.DuplicateOf = rows.ItemDuplicate, &first.ItemID
	insert(t, s, first, copied)
	if got := original(t, s, copied); got != first.ItemID {
		t.Fatalf("a copy of %q", got)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		_, err := newsdb.Recapture(ctx, tx, copied.ItemID, now)
		return err
	})
	released, err := newsdb.Get(testkit.Context(t), s, copied.ItemID)
	must(t, err)
	if got := original(t, s, *released); got != "" || released.Status != rows.ItemNew {
		t.Fatalf("the released item is a copy of %q again", got)
	}
}

func TestTheOriginalIsTheEarliestStoredPublication(t *testing.T) {
	s := testkit.Postgres(t)
	at := func(source, name string, status rows.ItemStatus, age time.Duration) rows.Item {
		item := news(source, name, "Same", "text")
		item.Status, item.ObservedAt = status, now.Add(-age)
		return item
	}
	item := at("S01", "new", rows.ItemNew, 0)
	insert(t, s, at("WEB", "web-page", rows.ItemEvidence, 9*time.Hour))
	if got := original(t, s, item); got != "" {
		t.Fatalf("evidence is the original: %s", got)
	}
	expired, baseline := at("S02", "expired", rows.ItemExpired, time.Hour), at("S03", "base", rows.ItemBaseline, 2*time.Hour)
	copied := at("S04", "copy", rows.ItemDuplicate, 5*time.Hour)
	copied.DuplicateOf = &expired.ItemID
	insert(t, s, expired, copied)
	if got := original(t, s, item); got != expired.ItemID {
		t.Fatalf("%s", got)
	}
	insert(t, s, baseline, item)
	if got := original(t, s, item); got != baseline.ItemID {
		t.Fatalf("%s", got)
	}
	if got := original(t, s, news("S05", "x", "Other", "text")); got != "" {
		t.Fatalf("%s", got)
	}
	unread := item
	unread.ContentHash = nil
	inTx(t, s, func(ctx context.Context, tx store.Tx) error {
		_, found, err := items.FindOriginal(ctx, tx, unread, publication)
		if found {
			t.Error("an item without text has an original")
		}
		return err
	})
}

func TestPollsWithTheSameTextsGiveOneOriginal(t *testing.T) {
	s := testkit.Postgres(t)
	var group sync.WaitGroup
	for poll := range 8 {
		group.Go(func() {
			batch := make([]rows.Item, 6)
			hashes := make([]string, 6)
			for i := range batch {
				text := i
				if poll%2 == 1 {
					text = 5 - i
				}
				batch[i] = news(fmt.Sprintf("S%02d", poll), fmt.Sprint(text), "Release", fmt.Sprint(text))
				hashes[i] = *batch[i].ContentHash
			}
			err := s.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
				if err := items.LockContents(ctx, tx, append(hashes, hashes[0])); err != nil {
					return err
				}
				for _, item := range batch {
					id, found, err := items.FindOriginal(ctx, tx, item, publication)
					if err != nil {
						return err
					}
					if found {
						item.Status, item.DuplicateOf = rows.ItemDuplicate, &id
					}
					if _, err := newsdb.Insert(ctx, tx, item); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	var originals, copies int
	must(t, s.Pool().QueryRow(testkit.Context(t), `SELECT count(*) FILTER (WHERE status = 'NEW'),
		count(*) FILTER (WHERE status = 'DUPLICATE') FROM tank.items`).Scan(&originals, &copies))
	if originals != 6 || copies != 42 {
		t.Fatalf("%d originals and %d copies", originals, copies)
	}
	inTx(t, s, func(ctx context.Context, tx store.Tx) error { return items.LockContents(ctx, tx, nil) })
}
