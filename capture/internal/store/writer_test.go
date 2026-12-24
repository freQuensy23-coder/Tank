package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type answer struct {
	status int
	body   string
}

type server struct {
	mu      sync.Mutex
	inserts []string
	lines   []string
	onRead  func() *answer
	onWrite func(table, body string) *answer
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	query, data, _ := strings.Cut(string(body), "\n")
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *answer
	if strings.HasPrefix(query, "INSERT INTO ") {
		table := strings.Fields(query)[2]
		_, table, _ = strings.Cut(table, ".")
		rows := strings.Split(data, "\n")
		s.inserts = append(s.inserts, fmt.Sprintf("%s %d", table, len(rows)))
		if s.onWrite != nil {
			found = s.onWrite(table, data)
		}
		if found == nil {
			s.lines = append(s.lines, rows...)
		}
	} else if s.onRead != nil {
		found = s.onRead()
	}
	if found != nil {
		w.WriteHeader(found.status)
		_, _ = io.WriteString(w, found.body)
	}
}

func fakeWriter(t *testing.T, s *server) (*Writer, *bytes.Buffer) {
	t.Helper()
	web := httptest.NewServer(s)
	t.Cleanup(web.Close)
	ch, err := clickhouse.New(web.URL, nil, nil, "mkt")
	if err != nil {
		t.Fatal(err)
	}
	log := &bytes.Buffer{}
	return NewWriter(ch, testkit.Clock(), slog.New(slog.NewTextHandler(log, nil))), log
}

var instrument = marketdata.Instrument{InstrumentID: "binance:spot:ABC", TokenID: "test:ABC", Venue: "binance"}

func dec(text string) pydec.Dec { return pydec.MustParse(text) }

func ptr[T any](v T) *T { return &v }

func minuteAt(i int) time.Time { return testkit.Now().Add(time.Duration(i) * time.Minute) }

func kline(i int, closing string) marketdata.Kline {
	return marketdata.Kline{
		Instrument: instrument, OpenTime: minuteAt(i), O: dec("1"), H: dec("3"), L: dec("1"), C: dec(closing), VolumeNative: dec("3"), Complete: true,
	}
}

func flowBar(i int, complete bool) marketdata.FlowBar {
	return marketdata.FlowBar{Instrument: instrument, MinuteStart: minuteAt(i), BuyQty: dec("1"), SellQty: dec("0"), SumSqQty: dec("1"), NBuy: 1, Complete: complete}
}

func mark(price string) marketdata.Reading {
	return marketdata.Reading{Instrument: instrument, Metric: marketdata.Mark, TS: minuteAt(0), Source: marketdata.RestSource("binance.usdm.premiumIndex", true), Value: dec(price)}
}

var overflow = &answer{http.StatusBadRequest, "Code: 407. DB::Exception: Decimal overflow. (DECIMAL_OVERFLOW)"}

func TestLiveRowsGoFirstAndOnlyTheFailedChunkIsSentAgain(t *testing.T) {
	s := &server{}
	w, _ := fakeWriter(t, s)
	broken := true
	s.onWrite = func(table, body string) *answer {
		if table == marketdata.KlinesTable && strings.Contains(body, `"c":"7"`) && broken {
			return &answer{http.StatusInternalServerError, "rejected tail"}
		}
		if len(s.inserts) == 2 {
			go w.Sink(flowBar(5, true))
			testkit.Eventually(t, 10*time.Second, func() bool { return w.Pending() > 0 })
		}
		return nil
	}
	for i := range 2*FlushRows + 1 {
		closing := "2"
		if i == 2*FlushRows {
			closing = "7"
		}
		w.Sink(kline(i, closing))
	}
	w.Sink(mark("2"))
	if err := w.Flush(testkit.Context(t)); err == nil || !strings.Contains(err.Error(), "rejected tail") {
		t.Fatal(err)
	}
	want := []string{"readings 1", "klines_1m 500", "flow_bars_1m 1", "klines_1m 500", "klines_1m 1"}
	if !slices.Equal(s.inserts, want) {
		t.Fatalf("got %v, want %v", s.inserts, want)
	}
	if w.Pending() != 1 || !w.LastFlush().IsZero() {
		t.Fatalf("%d rows wait, last flush %s", w.Pending(), w.LastFlush())
	}
	broken = false
	if err := w.Flush(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	if want = append(want, "klines_1m 1"); !slices.Equal(s.inserts, want) || w.Pending() != 0 || !w.LastFlush().Equal(testkit.Now()) {
		t.Fatalf("got %v, want %v", s.inserts, want)
	}
}

func TestOnlyTheRefusedRowIsLostAndLogged(t *testing.T) {
	s := &server{onWrite: func(_, body string) *answer {
		if strings.Contains(body, `"c":"7"`) {
			return overflow
		}
		return nil
	}}
	w, log := fakeWriter(t, s)
	for i := range 9 {
		w.Sink(kline(i, map[bool]string{true: "7", false: "2"}[i == 4]))
	}
	if err := w.Flush(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	if len(s.lines) != 8 || w.Pending() != 0 || w.LastFlush().IsZero() {
		t.Fatalf("%d rows stored, %d wait", len(s.lines), w.Pending())
	}
	if strings.Count(log.String(), "refused and dropped") != 1 || !strings.Contains(log.String(), kline(4, "7").Key()) || !strings.Contains(log.String(), "DECIMAL_OVERFLOW") {
		t.Fatalf("log %q", log)
	}
}

func TestARowThisProcessCannotWriteIsAlsoDroppedAlone(t *testing.T) {
	s := &server{}
	w, log := fakeWriter(t, s)
	ancient := kline(0, "2")
	ancient.OpenTime = time.Date(1800, 1, 1, 0, 0, 0, 0, time.UTC)
	w.Sink(ancient)
	w.Sink(kline(1, "2"))
	if err := w.Flush(testkit.Context(t)); err != nil || len(s.lines) != 1 || !strings.Contains(log.String(), "ValueError") {
		t.Fatalf("%d rows, %v, log %q", len(s.lines), err, log)
	}
}

func TestAnUnreachableServerLosesNothing(t *testing.T) {
	down := true
	s := &server{onRead: func() *answer {
		if down {
			return &answer{http.StatusServiceUnavailable, "Code: 202. DB::Exception: Too many simultaneous queries. (TOO_MANY_SIMULTANEOUS_QUERIES)"}
		}
		return nil
	}}
	w, log := fakeWriter(t, s)
	w.Sink(flowBar(0, true))
	w.Sink(mark("1"))
	if err := w.Flush(testkit.Context(t)); err == nil || w.Pending() != 2 || log.Len() != 0 {
		t.Fatalf("%v, %d rows wait, log %q", err, w.Pending(), log)
	}
	w.Sink(flowBar(0, false))
	w.Sink(mark("2"))
	down = false
	if err := w.Flush(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	if len(s.lines) != 2 || !strings.Contains(s.lines[0], `"complete":true`) || !strings.Contains(s.lines[1], `"value":"2"`) {
		t.Fatalf("%v", s.lines)
	}
}

func TestRowsSentWhileAFlushFailsWinOverTheOldOnes(t *testing.T) {
	s := &server{}
	w, _ := fakeWriter(t, s)
	s.onWrite = func(string, string) *answer {
		if len(s.inserts) > 1 {
			return nil
		}
		w.Sink(mark("5"))
		w.Sink(flowBar(0, false))
		return &answer{http.StatusInternalServerError, "down"}
	}
	w.Sink(mark("4"))
	if err := w.Flush(testkit.Context(t)); err == nil {
		t.Fatal("the failure is hidden")
	}
	if err := w.Flush(testkit.Context(t)); err != nil || w.Pending() != 0 {
		t.Fatal(err)
	}
	if last := s.lines[len(s.lines)-1]; !strings.Contains(last, `"value":"5"`) {
		t.Fatal(last)
	}
}

func TestAWaitingFlushEndsWithItsContext(t *testing.T) {
	w, _ := fakeWriter(t, &server{})
	w.flushing <- struct{}{}
	ctx, cancel := context.WithCancel(testkit.Context(t))
	cancel()
	if err := w.Flush(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestProducersAndFlushesRunTogether(t *testing.T) {
	s := &server{}
	w, _ := fakeWriter(t, s)
	ctx := testkit.Context(t)
	var work sync.WaitGroup
	for producer := range 4 {
		work.Go(func() {
			for i := range 200 {
				w.Sink(kline(producer*200+i, "2"))
			}
		})
		work.Go(func() {
			for range 10 {
				if err := w.Flush(ctx); err != nil {
					t.Error(err)
				}
			}
		})
	}
	work.Wait()
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if len(s.lines) != 800 || w.Pending() != 0 {
		t.Fatalf("%d rows stored, %d wait", len(s.lines), w.Pending())
	}
}

func TestRefusedMeansTheDataIsWrong(t *testing.T) {
	for _, c := range []struct {
		err   error
		class string
	}{
		{&clickhouse.StatusError{Status: 500, Body: "Code: 469. DB::Exception: Constraint known_metric"}, "VIOLATED_CONSTRAINT"},
		{fmt.Errorf("insert: %w", &clickhouse.StatusError{Status: 400, Body: "Code: 27. DB::Exception: x"}), "CANNOT_PARSE_INPUT_ASSERTION_FAILED"},
		{fault.Value("bad time"), "ValueError"},
		{&clickhouse.StatusError{Status: 500, Body: "Code: 241. DB::Exception: Memory limit"}, ""},
		{&clickhouse.StatusError{Status: 502, Body: "Bad Gateway"}, ""},
		{fault.Type("not a row"), ""},
		{io.ErrUnexpectedEOF, ""},
		{nil, ""},
	} {
		if class, refused := Refused(c.err); class != c.class || refused != (c.class != "") {
			t.Errorf("%v: %q %v", c.err, class, refused)
		}
	}
}
