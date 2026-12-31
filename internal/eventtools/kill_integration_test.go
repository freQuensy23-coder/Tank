//go:build integration

package eventtools_test

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	childVariable = "TANK_TEST_KILLED_TOOL_CALL"
	reached       = "the effect and the result are written"
)

func TestKillBetweenEffectAndCommitLeavesNeither(t *testing.T) {
	if url := os.Getenv(childVariable); url != "" {
		dieInTheTransaction(t, url)
		return
	}
	s := database(t)
	child := exec.CommandContext(testkit.Context(t), os.Args[0], "-test.run=^"+t.Name()+"$")
	child.Env = append(os.Environ(), childVariable+"="+s.Pool().Config().ConnString())
	out, err := child.StdoutPipe()
	must(t, err)
	must(t, child.Start())
	found := false
	for lines := bufio.NewScanner(out); !found && lines.Scan(); {
		found = lines.Text() == reached
	}
	must(t, child.Process.Kill())
	if err := child.Wait(); err == nil || !found {
		t.Fatalf("the child ended by itself: %v, reached %v", err, found)
	}
	if statement(t, s, created) != before || results(t, s) != 0 {
		t.Error("a killed call left something")
	}
	got := dispatch(t, with(t, s, rename(nil)), call("schedule_milestone", "c1", date))
	if got.Status != rows.ToolOK || statement(t, s, created) != after || results(t, s) != 1 {
		t.Errorf("the call after the restart: %+v", got)
	}
}

func dieInTheTransaction(t *testing.T, url string) {
	s, err := store.Open(testkit.Context(t), store.Config{
		URL: url, Clock: clock.System{}, Log: slog.New(slog.DiscardHandler),
	})
	must(t, err)
	defer s.Close()
	c := call("schedule_milestone", "c1", date)
	_, err = with(t, s, rename(nil)).Dispatch(testkit.Context(t), c,
		func(ctx context.Context, tx store.Tx, r contracts.ToolResult) error {
			if err := writer(c)(ctx, tx, r); err != nil {
				return err
			}
			fmt.Println(reached)
			<-ctx.Done()
			return ctx.Err()
		})
	t.Fatalf("not killed: %v", err)
}
