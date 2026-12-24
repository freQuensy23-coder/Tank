package marketdb

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

func TestScriptsSplitIntoStatements(t *testing.T) {
	for script, want := range map[string]int{baseline: 7, retention: 6} {
		found := statements(script)
		if len(found) != want {
			t.Errorf("%d statements, want %d: %q", len(found), want, found)
		}
		for _, statement := range found {
			if first := strings.Fields(statement)[0]; first != "CREATE" && first != "ALTER" {
				t.Errorf("a statement starts with %q", first)
			}
		}
	}
	got := statements("-- a; b\nSELECT ';--' AS `x;y`; \n;SELECT 2 -- end;")
	if len(got) != 2 || got[0] != "SELECT ';--' AS `x;y`" || got[1] != "SELECT 2" {
		t.Fatalf("%q", got)
	}
}

func TestSchemaUsesTheGivenName(t *testing.T) {
	same, err := Schema("mkt")
	if err != nil || same != baseline {
		t.Fatal("the production schema was changed")
	}
	other, err := Schema("mkt_replay_x")
	if err != nil || databaseWord.MatchString(other) || strings.Count(other, "mkt_replay_x.") < 6 {
		t.Fatalf("%v %s", err, other)
	}
	if _, err := Schema("mkt; DROP"); fault.KindOf(err) != "ValueError" {
		t.Fatal(err)
	}
}
