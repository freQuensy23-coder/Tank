package docs_test

import (
	"encoding/json"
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
	goneTool = regexp.MustCompile(`\b(?:record_event|add_observation|set_assessment|set_beneficiaries|get_decision|publish_card)\b`)
	toolRow  = regexp.MustCompile("(?m)^\\| `([a-z_]+)\\(")
	sqlBlock = regexp.MustCompile("(?s)```sql\n(.*?)```")
	gone     = regexp.MustCompile(`\b(?:(?:ingest|evt|ana|ops|reg|scout|qa)\.[a-z_]+\b|` +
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

func TestNoTextNamesATableThatIsGone(t *testing.T) {
	for _, name := range texts(t) {
		for number, line := range strings.Split(read(t, name), "\n") {
			if found := gone.FindString(line); found != "" {
				t.Errorf("%s:%d names %q", name, number+1, found)
			}
		}
	}
}

func TestNoTextNamesAToolThatIsGone(t *testing.T) {
	names := append(texts(t), "diagrams/tank_v0_product_view.json", "config/thresholds.yaml", "config/openma.yaml")
	for _, name := range names {
		for number, line := range strings.Split(read(t, name), "\n") {
			if found := goneTool.FindString(line); found != "" {
				t.Errorf("%s:%d names the tool %q", name, number+1, found)
			}
		}
	}
}

func TestTheDesignListsTheToolsOfTheAnalyst(t *testing.T) {
	var declared []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(read(t, "config/skills/tank-event-analyst/tools.json")), &declared); err != nil {
		t.Fatal(err)
	}
	var want, documented []string
	for _, tool := range declared {
		want = append(want, tool.Name)
	}
	_, table, _ := strings.Cut(read(t, "03_Tank_V0_Technical_Design.md"), "\nTools, all executed inside Tank;")
	table, _, _ = strings.Cut(table, "\nTool arguments and the agent's context.")
	for _, row := range toolRow.FindAllStringSubmatch(table, -1) {
		documented = append(documented, row[1])
	}
	slices.Sort(want)
	slices.Sort(documented)
	if len(want) == 0 || !slices.Equal(documented, want) {
		t.Errorf("the design lists the tools %v, tools.json declares %v", documented, want)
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

func TestTheSkillAllowsWhatTheToolsAllow(t *testing.T) {
	skill := read(t, "config/skills/tank-event-analyst/SKILL.md")
	for start, wanted := range map[string]string{
		"- `schedule_milestone`: ":        "It works at any time",
		"- Collect no market data, ":      "see `schedule_milestone` below",
		"`propose_token_context_edit` ":   "record it first with `report_event`",
		"- `not_confirmed` ":              "whenever no source is `verified`",
		"- Look beyond the token ":        "`who_else`",
		"When the answer is POSSIBLY_THE": "`same_as`",
	} {
		_, rest, _ := strings.Cut(skill, "\n"+start)
		line, _, _ := strings.Cut(rest, "\n")
		if !strings.Contains(line, wanted) {
			t.Errorf("the line %q of the skill does not say %q: %q", start, wanted, line)
		}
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

func TestNoExampleNamesAnAggregateLikeItsColumn(t *testing.T) {
	aggregate := regexp.MustCompile(`\((\w+)\) AS (\w+)`)
	for _, one := range examples(t) {
		for _, found := range aggregate.FindAllStringSubmatch(one.statement, -1) {
			if found[1] == found[2] {
				t.Errorf("%s: %s", one.file, found[0])
			}
		}
	}
}
