//go:build integration && python

package pg

import (
	"cmp"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	goCard   = "sendRichMessage"
	goAnswer = "Bold answer"
	goSheet  = "Fresh proposal."
)

type resent struct {
	Sent, Failures, Questions, Received []string
}

func runPython(t *testing.T, s *store.Store) resent {
	t.Helper()
	command := exec.CommandContext(testkit.Context(t), cmp.Or(os.Getenv("TANK_PYTHON"), "python3"), "testdata/resend_old.py")
	command.Env = append(os.Environ(), "OLD_DATABASE_URL="+testkit.AdminURL(t, s), "PYTHONPATH="+testkit.RepoRoot(t)+"/src")
	var problem strings.Builder
	command.Stderr = &problem
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%v: %.2000s", err, problem.String())
	}
	var result resent
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Failures) > 0 {
		t.Fatalf("%+v", result)
	}
	return result
}

func TestPythonSendsWaitingMessagesWithoutTheWayBack(t *testing.T) {
	_, s, _ := converted(t)
	got := runPython(t, s)
	for _, text := range []string{goCard, goAnswer, goSheet} {
		if !contains(got.Sent, text) {
			t.Errorf("%q is not among %q, so the next test would prove nothing", text, got.Sent)
		}
	}
	if len(got.Questions) != 3 || !slices.Equal(got.Received, []string{"Not handled yet", "Notice was sent, the row was not settled"}) {
		t.Errorf("%+v", got)
	}
}

func contains(all []string, text string) bool {
	return slices.ContainsFunc(all, func(one string) bool { return strings.Contains(one, text) })
}

func TestPythonDoesNotRepeatWhatGoHasSent(t *testing.T) {
	c, s, _ := converted(t)
	work(t, s)
	if _, err := c.Back(testkit.Context(t), c.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got := runPython(t, s)
	for _, text := range []string{goCard, goAnswer, goSheet} {
		if contains(got.Sent, text) {
			t.Errorf("sent again: %q", got.Sent)
		}
	}
	if len(got.Questions) != 2 || len(got.Received) != 0 {
		t.Errorf("%+v", got)
	}
	if !contains(got.Sent, "a &lt; b") {
		t.Errorf("a notice that Go did not send is lost: %q", got.Sent)
	}
}
