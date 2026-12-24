//go:build integration

package ch_test

import (
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/cutover/ch"
)

func (s *service) revert() ch.Reverted {
	s.t.Helper()
	result, err := s.cutover().Revert(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	return result
}

func (s *service) oldRows(database string) string {
	s.t.Helper()
	return s.all(database, oldTables)
}

func TestTheWayBackRestoresTheOldTables(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	s.fillOneDay()
	s.exec("INSERT INTO mkt.trades (instrument_id, trade_id, ts, price, qty_native, _version) VALUES ('okx:spot:A', '1', '2026-12-20 00:00:00', 1.5, 2, 1)")
	tables, rows, trades := s.tables(s.client.Database()), s.oldRows("mkt"), s.fingerprint("mkt.trades")
	keptDay := "mkt.preserved_days WHERE day = '2026-12-20'"
	preserved := s.fingerprint(keptDay)
	view := func() string {
		return s.value("SELECT any(as_select) FROM system.tables WHERE database = '" + s.client.Database() + "' AND name = 'preserved_days_refresh'")
	}
	python := view()
	s.convert()
	if got := s.tables(s.archive); got != "book_summaries flow_bars_1m funding_obs klines_1m liq_obs oi_obs tickers_24h" {
		t.Fatal(got)
	}
	if got := s.value("SELECT arraySort(groupArray(name)) FROM system.tables WHERE database = '" + s.archive + "' AND engine_full LIKE '% TTL %'"); got != "['book_summaries']" {
		t.Fatal(got)
	}
	if got := s.oldRows(s.archive); got != rows {
		t.Fatal(got)
	}
	if view() == python {
		t.Fatal("the old refresh view is still there")
	}
	s.exec("INSERT INTO mkt.klines_1m SELECT * REPLACE ('okx:spot:NEW' AS instrument_id) FROM mkt.klines_1m FINAL WHERE instrument_id = 'okx:spot:B'")
	converted := s.all("mkt", newTables)

	first := s.revert()
	if strings.Join(first.Restored, " ") != strings.Join(oldTables, " ") || strings.Join(first.Moved, " ") != strings.Join(newTables, " ") ||
		first.SetAside != s.client.Database()+"_new_1" {
		t.Fatalf("%+v", first)
	}
	if got := s.all(first.SetAside, newTables); got != converted {
		t.Fatal(got)
	}
	if got := s.oldRows("mkt"); got != rows || s.tables(s.archive) != "" {
		t.Fatal(got)
	}
	if got := s.tables(s.client.Database()); got != strings.Replace(tables, "preserved_days_refresh ", "", 1) {
		t.Fatal(got)
	}
	s.python()
	if got := s.tables(s.client.Database()); got != tables || view() != python || s.oldRows("mkt") != rows {
		t.Fatal(got)
	}
	if again := s.revert(); len(again.Restored) != 0 || again.SetAside != "" || s.tables(s.client.Database()) != tables {
		t.Fatalf("%+v", again)
	}

	s.insert("klines_1m", kline("okx:spot:A", noon.Add(time.Minute), 1, nil))
	report := s.convert()
	if len(report.Renamed) != len(oldTables) || report.Months[0].New != 3 {
		t.Fatalf("%+v", report)
	}
	s.verify()
	if second := s.revert(); second.SetAside != s.client.Database()+"_new_2" {
		t.Fatalf("%+v", second)
	}
	if s.fingerprint("mkt.trades") != trades || s.fingerprint(keptDay) != preserved || !strings.HasPrefix(preserved, "1:") {
		t.Fatal("trades or preserved days changed")
	}
}

func TestTheWayBackWorksFromEveryUnfinishedStep(t *testing.T) {
	t.Parallel()
	for name, broken := range map[string]struct {
		marker   string
		executed bool
	}{
		"before the rename":      {"RENAME TABLE", false},
		"after the rename":       {"RENAME TABLE", true},
		"between two new tables": {".readings\n", false},
		"before an insert":       {".liq_obs (instrument_id", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := oldService(t)
			s.fillOneDay()
			rows := s.oldRows("mkt")
			client := s.breaking(broken.marker, broken.executed)
			if _, err := s.cutover(func(d *ch.Deps) { d.ClickHouse = client }).Convert(s.ctx); err == nil {
				t.Fatal("the broken statement was not noticed")
			}
			s.revert()
			s.python()
			if got := s.oldRows("mkt"); got != rows {
				t.Fatal(got)
			}
			s.convert()
			s.verify()
		})
	}
}

func TestTheWayBackContinuesAfterAFailure(t *testing.T) {
	t.Parallel()
	for _, marker := range []string{"CREATE DATABASE", "DROP VIEW", "RENAME TABLE"} {
		t.Run(marker, func(t *testing.T) {
			t.Parallel()
			s := oldService(t)
			s.fillOneDay()
			rows := s.oldRows("mkt")
			s.convert()
			client := s.breaking(marker, marker != "DROP VIEW")
			if _, err := s.cutover(func(d *ch.Deps) { d.ClickHouse = client }).Revert(s.ctx); err == nil {
				t.Fatal("the broken statement was not noticed")
			}
			s.revert()
			if got := s.oldRows("mkt"); got != rows {
				t.Fatal(got)
			}
			if strings.Contains(s.tables(s.client.Database()), "preserved_days_refresh") {
				t.Fatal("the new view is still there")
			}
		})
	}
}
