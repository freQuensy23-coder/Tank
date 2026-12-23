package store

import (
	"os"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pyjson"
)

const vectorsFile = "testdata/prepare_vectors.json"

var prepareNames = []string{
	"funding rest then ws", "funding ws then rest", "funding settled prefers rest", "funding unknown preferred source",
	"tickers a then b", "tickers b then a", "flow duplicates later key wins", "flow default keys", "gap identity",
}

func TestPrepareRecordsMatchesPython(t *testing.T) {
	data, err := os.ReadFile(vectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := loadJSON(string(data))
	if err != nil {
		t.Fatal(err)
	}
	cases, _ := decoded.([]any)
	if len(cases) != len(prepareNames) {
		t.Fatalf("%d vectors, want %d", len(cases), len(prepareNames))
	}
	for i, item := range cases {
		c := item.(map[string]any)
		if c["name"] != prepareNames[i] {
			t.Fatalf("vector %d is %v, want %s", i, c["name"], prepareNames[i])
		}
		var records []map[string]any
		for _, r := range c["records"].([]any) {
			records = append(records, r.(map[string]any))
		}
		var keys []string
		if list, ok := c["keys"].([]any); ok {
			for _, k := range list {
				keys = append(keys, k.(string))
			}
		}
		order, unique, err := prepareRecords(c["collection"].(string), records, keys)
		if err != nil {
			t.Fatalf("%s: %v", c["name"], err)
		}
		var got []any
		for _, key := range order {
			got = append(got, []any{key, unique[key]})
		}
		if g, w := pyjson.Canonical(got), pyjson.Canonical(c["expected"]); g != w {
			t.Errorf("%s:\n got  %s\n want %s", c["name"], g, w)
		}
	}
}

func TestPrepareRecordsErrors(t *testing.T) {
	row := map[string]any{"instrument_id": "", "minute_start": "2026-10-18T00:00:00Z", "buy_qty": "1", "sell_qty": "0", "n_buy": 1, "n_sell": 0, "sum_sq_qty": "1", "complete": true}
	if _, _, err := prepareRecords("mkt.flow_bars_1m", []map[string]any{row}, []string{"k"}); err == nil {
		t.Fatal("an empty identity must fail")
	}
	row["instrument_id"] = "x"
	row["unregistered"] = "lost"
	if _, _, err := prepareRecords("mkt.flow_bars_1m", []map[string]any{row}, []string{"k"}); err == nil {
		t.Fatal("an unknown field must fail")
	}
	delete(row, "unregistered")
	if _, _, err := prepareRecords("mkt.flow_bars_1m", []map[string]any{row}, []string{"a", "b"}); err == nil {
		t.Fatal("keys and records must have equal lengths")
	}
}

func TestDecodeLikePsycopg(t *testing.T) {
	for in, want := range map[string]string{
		"0.00000001": "1E-8", "1.50": "1.50", "100": "100", "-0.0001": "-0.0001", "NaN": "NaN",
		"1234567890.123456789": "1234567890.123456789", "0.000001": "0.000001", "0.0000001": "1E-7",
	} {
		if got := decodeNumeric(in); got != want {
			t.Errorf("str(Decimal(%q)) = %q, want %q", in, got, want)
		}
	}
	v, err := loadJSON(`{"a":1,"b":1.5,"c":[1e2,"x",null,true],"d":123456789012345678901234567890}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := pyjson.Canonical(v); got != `{"a":1,"b":1.5,"c":[100.0,"x",null,true],"d":123456789012345678901234567890}` {
		t.Errorf("json.loads semantics: %s", got)
	}
	at := time.Date(2026, 10, 18, 0, 0, 0, 0, time.UTC)
	if pyStr(at) != "2026-10-18 00:00:00+00:00" || pyStr(at.Add(1500*time.Microsecond)) != "2026-10-18 00:00:00.001500+00:00" {
		t.Error("str(datetime)")
	}

	if LockID("tank:migrations") != 2453682814151299647 || LockID("tank:capture:writer") != -6613590839062989762 {
		t.Errorf("lock ids %d %d", LockID("tank:migrations"), LockID("tank:capture:writer"))
	}
}
