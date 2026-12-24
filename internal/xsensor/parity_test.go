package xsensor

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var problemPlaces = regexp.MustCompile(`(?m)^(\S+)$`)

func texts(values []any) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i], _ = value.(string)
	}
	return out
}

func scanned(c golden.Case) (any, error) {
	decoded, err := record.Decode(c.Args)
	if err != nil {
		return nil, err
	}
	args := decoded.([]any)
	raw, isText := args[0].(string)
	if !isText {
		dumped, err := record.Dumps(args[0], record.SortedStyle)
		if err != nil {
			return nil, err
		}
		raw = string(dumped)
	}
	cursors := map[string]string{}
	for handle, cursor := range args[2].(record.Record) {
		cursors[handle], _ = cursor.(string)
	}
	before := maps.Clone(cursors)
	run, err := readRun([]byte(raw))
	if fault.KindOf(err) == "ValidationError" {
		places := slices.Compact(slices.Sorted(slices.Values(problemPlaces.FindAllString(err.Error(), -1))))
		if len(places) == 0 {
			places = []string{""}
		}
		return record.Record{"invalid": places}, nil
	}
	if err != nil {
		return nil, err
	}
	found, err := scan(run, texts(args[1].([]any)), cursors, []byte(raw))
	if err != nil {
		return nil, err
	}
	if !maps.Equal(before, cursors) {
		return nil, fault.Runtime("the cursors of the caller changed")
	}
	for _, row := range found.Rows {
		if payload, _ := row[PayloadKey].([]byte); string(payload) != raw {
			return nil, fault.Runtime("the raw payload is not the answer")
		}
		delete(row, PayloadKey)
	}
	return record.Record{
		"rows": found.Rows, "cursors": found.Cursors, "failures": found.Failures,
		"gaps": found.Gaps, "reports": found.Reports, "failed": found.Failed,
	}, nil
}

func TestParity_scan(t *testing.T) {
	golden.Run(t, filepath.Join("testdata", "golden", "scan.jsonl.gz"),
		map[string]func(golden.Case) (any, error){"scanned": scanned}, golden.CompareOptions{})
}
