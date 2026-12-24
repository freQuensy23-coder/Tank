package docs_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const guideFile = "config/skills/tank-data/references/DATA_GUIDE.md"

var (
	sqlBlock     = regexp.MustCompile("(?s)```sql\n(.*?)```")
	tableHeading = regexp.MustCompile(`(?m)^## (tank|mkt)\.(\w+)$`)
	columnCell   = regexp.MustCompile("(?m)^\\| ((?:`\\w+`\\??(?:, )?)+) \\|")
	columnName   = regexp.MustCompile("`(\\w+)`")
	gone         = regexp.MustCompile(`\b(?:(?:ingest|evt|ana|ops|reg|scout|qa)\.[a-z_]+\b|` +
		`out\.(?:alerts|deliveries|ops_notices|ops_cards|evidence_bundles|reaction_checkpoints|user_questions)|` +
		`(?:source_items|event_observations|state_changes|ems_assessments|capture_chains_v|beneficiary_maps|beneficiary_edges|` +
		`watch_conditions|market_truth_assessments|reaction_checkpoints|evidence_bundles|ops_notices|ops_cards|user_questions|` +
		`expansion_proposals|tool_calls|session_reservations|hot_tokens|capture_gaps|backfill_runs|capture_requests|` +
		`oi_obs|funding_obs|tickers_24h|token_context_proposals|semantic_fingerprint|storage_key)\b|` +
		`mkt\.(?:supply_obs|unlocks)|tank-scout-reviewer|propose_pattern|record_review)`)
)

type example struct{ file, statement string }

func read(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(testkit.RepoRoot(t), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func skillFiles(t *testing.T) []string {
	t.Helper()
	root := testkit.RepoRoot(t)
	var names []string
	err := filepath.WalkDir(filepath.Join(root, "config", "skills"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, path)
		names = append(names, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func texts(t *testing.T) []string {
	t.Helper()
	names := append(skillFiles(t), "README.md", "AGENTS.md", "todo.md")
	for _, pattern := range []string{"0*_Tank_*.md", "Tank_V0_*.md", "docs/*.md", "diagrams/*.svg"} {
		found, err := filepath.Glob(filepath.Join(testkit.RepoRoot(t), pattern))
		if err != nil {
			t.Fatal(err)
		}
		if len(found) == 0 {
			t.Fatalf("no file matches %s", pattern)
		}
		for _, path := range found {
			name, err := filepath.Rel(testkit.RepoRoot(t), path)
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
	}
	return names
}

func examples(t *testing.T) []example {
	t.Helper()
	var found []example
	for _, name := range skillFiles(t) {
		for _, block := range sqlBlock.FindAllStringSubmatch(read(t, name), -1) {
			for statement := range strings.SplitSeq(block[1], ";\n") {
				if statement = strings.TrimSpace(statement); statement != "" {
					found = append(found, example{name, statement})
				}
			}
		}
	}
	return found
}

func documentedColumns(t *testing.T) map[string][]string {
	t.Helper()
	guide, found := read(t, guideFile), map[string][]string{}
	headings := tableHeading.FindAllStringSubmatchIndex(guide, -1)
	for i, at := range headings {
		end := len(guide)
		if i+1 < len(headings) {
			end = headings[i+1][0]
		}
		section := guide[at[1]:end]
		if stop := strings.Index(section, "\n# "); stop >= 0 {
			section = section[:stop]
		}
		table, _, _ := strings.Cut(section, "\n\n```")
		table, _, _ = strings.Cut(table, "\n| `kind` | `payload` |")
		schema, name := guide[at[2]:at[3]], guide[at[4]:at[5]]
		for _, row := range columnCell.FindAllStringSubmatch(table, -1) {
			for _, column := range columnName.FindAllStringSubmatch(row[1], -1) {
				found[schema] = append(found[schema], name+"."+column[1])
			}
		}
	}
	return found
}

func TestNoTextNamesATableThatIsGone(t *testing.T) {
	for _, name := range texts(t) {
		for number, line := range strings.Split(read(t, name), "\n") {
			if found := gone.FindString(line); found != "" {
				t.Errorf("%s:%d names %q", name, number+1, found)
			}
		}
	}
}

func TestTheSkillsAreThoseOfTheAnalyst(t *testing.T) {
	folders, err := os.ReadDir(filepath.Join(testkit.RepoRoot(t), "config", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, folder := range folders {
		names = append(names, folder.Name())
	}
	if want := []string{"tank-data", "tank-event-analyst"}; !slices.Equal(names, want) {
		t.Errorf("skills %v, want %v", names, want)
	}
}

func TestTheGuideKeepsTheHeadingsOfRefusals(t *testing.T) {
	guide := read(t, guideFile)
	for _, heading := range []string{
		"# Finding record IDs for tool arguments", "## Source document by URL", "## The current event", "## Claims of an event",
		"## Events by statement, time or token", "## Watch conditions of an event", "## Registry keys", "# Executable sandbox access",
	} {
		if !strings.Contains(guide, "\n"+heading+"\n") {
			t.Errorf("the guide has no heading %q", heading)
		}
	}
	if found := examples(t); len(found) < 25 {
		t.Errorf("only %d SQL examples found", len(found))
	}
}
