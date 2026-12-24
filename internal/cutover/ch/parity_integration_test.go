//go:build integration

package ch_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/cutover/ch"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestNumbersAreRoundedLikePython(t *testing.T) {
	t.Parallel()
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	c := golden.Load(t, "testdata/golden/numbers.jsonl.gz")[0]
	var args [][]string
	var want [][]string
	if err := json.Unmarshal(c.Args, &args); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(c.Out, &want); err != nil {
		t.Fatal(err)
	}
	texts := args[0]
	if len(texts) < 300 || len(texts) != len(want) {
		t.Fatal(len(texts), len(want))
	}
	quoted := "'" + strings.Join(texts, "','") + "'"
	found, err := client.Rows(ctx, "SELECT toNullable(arrayJoin(["+quoted+"])) AS x, toString("+ch.Decimal("x", 18)+") AS price, toString("+
		ch.Decimal("x", 36)+") AS square", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range found {
		if row["x"] != texts[i] || row["price"] != want[i][0] || row["square"] != want[i][1] {
			t.Errorf("%s gives %v and %v, not %v", texts[i], row["price"], row["square"], want[i])
		}
	}
}

func TestTextsThatAreNoNumbersBecomeNull(t *testing.T) {
	t.Parallel()
	client, ctx := testkit.ClickHouse(t), testkit.Context(t)
	for _, text := range []string{
		"", "-", "+", ".", "NaN", "Infinity", "-inf", "1_000", " 1", "1 ", "1.2.3", "e5", "1e", "1e+", "0x10", "None", "1,5",
		strings.Repeat("9", 59), "1E+58", "1E+99999999999999999999", "1E+500",
	} {
		found, err := client.Rows(ctx, "SELECT "+ch.Decimal("toNullable('"+text+"')", 18)+" AS value", nil)
		if err != nil {
			t.Fatal(err)
		}
		if found[0]["value"] != nil {
			t.Errorf("%q gives %v", text, found[0]["value"])
		}
	}
}

func TestCapturedRowsConvertLikeTheReference(t *testing.T) {
	t.Parallel()
	s := oldService(t)
	want := map[string][]string{}
	for _, c := range golden.Load(t, "testdata/golden/rows.jsonl.gz") {
		var out struct {
			Old, New []map[string]any
		}
		if c.Error != nil {
			t.Fatal(c.Name, c.Error)
		}
		if err := json.Unmarshal(c.Out, &out); err != nil {
			t.Fatal(err)
		}
		table := strings.TrimPrefix(c.Name, "mkt.")
		var lines []string
		for _, row := range out.Old {
			lines = append(lines, line(row, nil))
		}
		s.insert(table, lines...)
		target := table
		if _, ok := map[string]bool{"oi_obs": true, "funding_obs": true, "tickers_24h": true}[table]; ok {
			target = "readings"
		}
		for _, row := range out.New {
			want[target] = append(want[target], shown(row))
		}
	}
	report := s.convert()
	for table, rows := range want {
		var columns []string
		for _, row := range s.rows("SELECT name, type FROM system.columns WHERE database = '" + s.client.Database() + "' AND table = '" + table + "' ORDER BY position") {
			name, kind := row["name"].(string), row["type"].(string)
			if strings.Contains(kind, "Decimal") || strings.Contains(kind, "DateTime64") {
				name = "toString(" + name + ") AS " + name
			}
			columns = append(columns, name)
		}
		var got []string
		for _, row := range s.rows("SELECT * FROM (SELECT " + strings.Join(columns, ", ") + " FROM mkt." + table + " FINAL)") {
			got = append(got, shown(row))
		}
		slices.Sort(rows)
		slices.Sort(got)
		if len(got) != len(rows) {
			t.Errorf("%s: %d rows and not %d", table, len(got), len(rows))
		}
		for i := range min(len(got), len(rows)) {
			if got[i] != rows[i] {
				t.Fatalf("%s\ngot  %s\nwant %s", table, got[i], rows[i])
			}
		}
	}
	for _, flaw := range report.NotConverted {
		if flaw.Table != "tickers_24h" || flaw.Column != "volume_usd" && flaw.Column != "ts" {
			t.Errorf("%+v", flaw)
		}
	}
	s.verify()
}

func shown(row map[string]any) string {
	var text strings.Builder
	for _, name := range slices.Sorted(maps.Keys(row)) {
		fmt.Fprintf(&text, "%s=%v ", name, row[name])
	}
	return text.String()
}
