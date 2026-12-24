package compare

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const list6 = `[{"n":15,"path":"tool_results.*.result.**.*_prec","kind":"MISSING","reason":"r"},
{"n":18,"path":"ops_cards.html","kind":"CHANGED","old":"Filter 0\\.[0-9]+","new":"Filter 0\\.6","reason":"r"},
{"n":1,"unseen":"No case has it","reason":"r"}]`

func rulesOf(t *testing.T, text string) *AllowList {
	t.Helper()
	list, err := ParseAllowList([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func noFindings(t *testing.T) *AllowList {
	t.Helper()
	list, err := ParseFindings([]byte("[]"))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestAllowListCoversOnlyWhatItNames(t *testing.T) {
	list := rulesOf(t, list6)
	unexplained, accepted := list.Apply([]Difference{
		{Path: "tool_results.get_event.result.event.cutoff_prec", Kind: Missing},
		{Path: "tool_results.get_event.result.maps[].cutoff_prec", Kind: Missing},
		{Path: "ops_cards.html", Kind: Changed, Old: "Filter 0.5", New: "Filter 0.6"},
		{Path: "tool_results.get_event.result.event.cutoff_prec", Kind: Extra},
		{Path: "tool_results.get_event.result.event.cutoff", Kind: Missing},
		{Path: "truths.truth.cutoff_prec", Kind: Missing},
		{Path: "ops_cards.html", Kind: Changed, Old: "Filter 0.5", New: "Filter 0.7"},
	})
	if len(accepted) != 3 || len(unexplained) != 4 {
		t.Errorf("accepted %+v, unexplained %+v", accepted, unexplained)
	}
	if accepted[0].Entry != "15" || accepted[2].Entry != "18" {
		t.Errorf("wrong entries: %+v", accepted)
	}
	if hits := list.Hits(); hits[0].Count != 2 || hits[1].Count != 1 || hits[2].Count != 0 {
		t.Errorf("wrong counts: %+v", hits)
	}
}

func TestEntryWithoutAHitIsReported(t *testing.T) {
	list := rulesOf(t, list6)
	unused := list.Unused()
	if len(unused) != 2 || unused[0].Number != 15 || unused[1].Number != 18 {
		t.Errorf("unused %+v", unused)
	}
}

func TestListsAreChecked(t *testing.T) {
	for text, want := range map[string]string{
		`{}`:                                             "The list of differences cannot be read",
		`[{"n":1,"paths":"a","reason":"r"}]`:             "unknown field",
		`[{"n":0,"path":"a","reason":"r"}]`:              "The allow-list names the accepted difference 0, which does not exist",
		`[{"n":50,"path":"a","reason":"r"}]`:             "The allow-list names the accepted difference 50, which does not exist",
		`[{"n":1,"path":"a"}]`:                           "The difference 1 needs a reason",
		`[{"n":1,"reason":"r"}]`:                         "The accepted difference 1 needs either a path or unseen",
		`[{"n":1,"path":"a","unseen":"b","reason":"r"}]`: "The accepted difference 1 needs either a path or unseen",
		`[{"n":1,"id":"P1","path":"a","reason":"r"}]`:    "The accepted difference 1 has no id and no verdict of its own",
		`[{"n":1,"path":"a","old":"(","reason":"r"}]`:    "The difference 1 has a wrong pattern",
	} {
		if _, err := ParseAllowList([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	for text, want := range map[string]string{
		`[{"n":1,"path":"a","reason":"r"}]`:                      "A finding has an id and no number",
		`[{"id":"P1","verdict":"FINE","path":"a","reason":"r"}]`: "The finding P1 has the unknown verdict FINE",
		`[{"id":"P1","verdict":"PROPOSED","reason":"r"}]`:        "The finding P1 needs either a path or unseen",
		`[{"id":"P1","verdict":"PROPOSED","path":"a"}]`:          "The difference P1 needs a reason",
	} {
		if _, err := ParseFindings([]byte(text)); err == nil || err.Error() != want {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestEveryAcceptedDifferenceHasAnEntry(t *testing.T) {
	list, err := Accepted()
	if err != nil {
		t.Fatal(err)
	}
	named := map[int]bool{}
	for _, one := range list.rules {
		named[one.Number] = true
	}
	for number := 1; number <= acceptedDifferences; number++ {
		if !named[number] {
			t.Errorf("the accepted difference %d has no entry", number)
		}
	}
	findings, err := Findings()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, one := range findings.rules {
		if ids[one.ID] && one.Path == "" {
			t.Errorf("the finding %s is named twice", one.ID)
		}
		ids[one.ID] = true
	}
}

func TestReportSeparatesAcceptedWaitingAndUnexplained(t *testing.T) {
	old := parsed(t, `{"cards":[{"version":1,"a":1,"b":1,"c":1}]}`)
	fresh := parsed(t, `{"cards":[{"version":1,"a":2,"b":2,"c":2}]}`)
	allow := rulesOf(t, `[{"n":5,"path":"cards.a","reason":"known"},{"n":6,"path":"cards.z","reason":"never"}]`)
	findings, err := ParseFindings([]byte(`[{"id":"F1","verdict":"GO_DEFECT","path":"cards.b","reason":"wrong"}]`))
	if err != nil {
		t.Fatal(err)
	}
	report := Compare([]Pair{{Name: "one", Old: old, Fresh: fresh}}, allow, findings)
	if len(report.Accepted) != 1 || len(report.Waiting) != 1 || len(report.Unexplained) != 1 || len(report.Unused) != 1 {
		t.Fatalf("report %+v", report)
	}
	var out bytes.Buffer
	if err := report.Write(&out); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"level 5: 1 rows, 1 unexplained, 1 waiting for a decision, 1 accepted\n",
		"5 CHANGED cards.c x1 [one: 1]\n    old 1\n    new 2\n", "F1 GO_DEFECT x1 cards.b: wrong\n",
		"5 x1 cards.a: known\n", "6 cards.z: never\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("the report has no %q:\n%s", line, &out)
		}
	}
}

func TestDiffCommand(t *testing.T) {
	folder := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("python.json", `{"cards":[{"version":1,"text":"a"}]}`)
	write("go.json", `{"cards":[{"version":1,"text":"b"}]}`)
	var out, problems bytes.Buffer
	whole := filepath.Join(folder, "report.json")
	if code := Main(t.Context(), []string{"diff", "--json", whole, folder}, &out, &problems); code != exitDifferent {
		t.Errorf("code %d: %s", code, &problems)
	}
	if !strings.Contains(out.String(), "5 CHANGED cards.text x1") {
		t.Errorf("output %s", &out)
	}
	if raw, err := os.ReadFile(whole); err != nil || !bytes.Contains(raw, []byte(`"unexplained"`)) {
		t.Errorf("full report %s: %v", raw, err)
	}
	for _, args := range [][]string{nil, {"other"}, {"diff"}, {"diff", folder + "/absent"}, {"run", "one"}, {"diff", "--no"}} {
		if code := Main(t.Context(), args, &out, &problems); code != exitFailed {
			t.Errorf("%v: code %d", args, code)
		}
	}
}
