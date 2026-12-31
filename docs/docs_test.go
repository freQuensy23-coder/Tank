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
	toolRow   = regexp.MustCompile("(?m)^\\| `([a-z_]+)\\(")
	toolNamed = regexp.MustCompile("`([a-z]{3,}(?:_[a-z]+)+)\\(")
	sqlBlock  = regexp.MustCompile("(?s)```sql\n(.*?)```")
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
	names := append(skillFiles(t), "README.md", "AGENTS.md")
	for _, pattern := range []string{"0*_Tank_*.md", "docs/*.md"} {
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

func declaredTools(t *testing.T) []string {
	t.Helper()
	var declared []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(read(t, "config/skills/tank-event-analyst/tools.json")), &declared); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range declared {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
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

func TestEveryToolNamedInATextExists(t *testing.T) {
	declared := declaredTools(t)
	for _, name := range texts(t) {
		for number, line := range strings.Split(read(t, name), "\n") {
			for _, found := range toolNamed.FindAllStringSubmatch(line, -1) {
				if !slices.Contains(declared, found[1]) {
					t.Errorf("%s:%d names the tool %q, which tools.json does not declare", name, number+1, found[1])
				}
			}
		}
	}
}

func TestTheDesignListsTheToolsOfTheAgent(t *testing.T) {
	want := declaredTools(t)
	var documented []string
	_, table, _ := strings.Cut(read(t, "03_Tank_V0_Technical_Design.md"), "\nTools, all executed inside Tank;")
	table, _, _ = strings.Cut(table, "\nTool arguments and the agent's context.")
	for _, row := range toolRow.FindAllStringSubmatch(table, -1) {
		documented = append(documented, row[1])
	}
	slices.Sort(documented)
	if len(want) == 0 || !slices.Equal(documented, want) {
		t.Errorf("the design lists the tools %v, tools.json declares %v", documented, want)
	}
}

func TestTheSkillsAreThoseOfTheAgent(t *testing.T) {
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

func TestTheSkillAsksForOneDecision(t *testing.T) {
	skill := read(t, "config/skills/tank-event-analyst/SKILL.md")
	for _, wanted := range []string{
		"1. **Is it new?**", "2. **Is it true?**", "3. **Is it a reason to act?**", "End with one call of `decide`.",
		"DO_NOT_SEND", "except to send a correction or an alert", "**An alert you sent was wrong: send a correction at once.**",
		"`same_story_as`", "`schedule_milestone`", "Start the text with \"Correction\"",
	} {
		if !strings.Contains(skill, wanted) {
			t.Errorf("the skill does not say %q", wanted)
		}
	}
}

func TestTheAnalystReadsAboutAReaderAndNoUser(t *testing.T) {
	user := regexp.MustCompile(`(?i)\buser(s|'s|_requested\w*)?\b`)
	for _, name := range skillFiles(t) {
		if !strings.Contains(name, "tank-event-analyst") {
			continue
		}
		if found := user.FindString(read(t, name)); found != "" {
			t.Errorf("%s says %q", name, found)
		}
	}
}

func TestTheGuideKeepsTheHeadingsOfRefusals(t *testing.T) {
	guide := read(t, guideFile)
	for _, heading := range []string{
		"# Finding record IDs for tool arguments", "## Source document by URL", "## The event of an article",
		"## Events by statement, time or token", "## Registry keys", "# Executable sandbox access",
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
