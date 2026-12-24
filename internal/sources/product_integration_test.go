//go:build integration

package sources

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func productTable(t *testing.T, from, to string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(testkit.RepoRoot(t), "01_Tank_V0_PRD.md"))
	must(t, err)
	_, rest, found := strings.Cut(string(text), "\n"+from)
	part, _, ended := strings.Cut(rest, "\n"+to)
	if !found || !ended {
		t.Fatal("the PRD has no section", from)
	}
	return part
}

func TestEverySourceOfThePRDIsReadWithinItsDelay(t *testing.T) {
	w := newWorld(t)
	rows := regexp.MustCompile(`(?m)^\| (S\d\d) \|.*\| ([^|]+) \|$`).FindAllStringSubmatch(productTable(t, "### 4.2", "### 4.3"), -1)
	limits := map[string]time.Duration{}
	for _, row := range rows {
		for _, delay := range regexp.MustCompile(`(\d+) (s|min)`).FindAllStringSubmatch(row[2], -1) {
			amount, err := strconv.Atoi(delay[1])
			must(t, err)
			unit := map[string]time.Duration{"s": time.Second, "min": time.Minute}[delay[2]]
			limits[row[1]] = max(limits[row[1]], time.Duration(amount)*unit)
		}
	}
	if len(limits) != 34 || len(w.s.sources) != 34 {
		t.Fatal(len(limits), len(w.s.sources))
	}
	for _, f := range w.s.feeds() {
		limit := limits[f.source.id]
		if f.source.id == instrumentSource && !strings.Contains(f.url, "kraken") {
			limit = time.Minute
		}
		if f.interval <= 0 || f.interval > limit {
			t.Errorf("%s is read every %s, the PRD allows %s", f.label(), f.interval, limit)
		}
	}
}

func TestTheXAccountsAreThoseOfThePRD(t *testing.T) {
	w := newWorld(t)
	var want []string
	for _, line := range strings.Split(productTable(t, "### 4.3", "### 4.4"), "\n") {
		if strings.HasPrefix(line, "|") {
			for _, name := range regexp.MustCompile(`@(\w+)`).FindAllStringSubmatch(line, -1) {
				want = append(want, strings.ToLower(name[1]))
			}
		}
	}
	var got []string
	for _, name := range w.s.handles {
		got = append(got, strings.ToLower(name))
	}
	slices.Sort(want)
	slices.Sort(got)
	if len(want) != 86 || !slices.Equal(got, want) {
		t.Fatalf("%d accounts in the PRD, %d configured\n%v\n%v", len(want), len(got), want, got)
	}
}
