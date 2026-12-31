package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestTheNoticeOfAReplacedSandboxIsUnchanged(t *testing.T) {
	sum := sha256.Sum256([]byte(ReplacedNotice))
	if got := hex.EncodeToString(sum[:]); got != "a3476558e3695441bd85a1d3636150eb9978ed9a8efdb30fed72a4c4da3636d8" {
		t.Fatal(len(ReplacedNotice), got)
	}
}

func TestTheClassOfAFailure(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&contracts.TurnFailure{Type: "overloaded", EventType: "error"}, "overloaded"},
		{&contracts.TurnFailure{EventType: "turn_timeout"}, "turn_timeout"},
		{&contracts.TurnFailure{Reason: "secret"}, "TurnFailure"},
		{fmt.Errorf("outer: %w", &contracts.TurnFailure{Type: "overloaded"}), "overloaded"},
		{fault.Value("x"), "ValueError"},
	} {
		if got := fault.KindOf(classified(c.err)); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
}

func TestOnlyInfrastructureIsAnOutage(t *testing.T) {
	for _, kind := range []string{"OperationalError", "AdminShutdown", "CrashShutdown", "CannotConnectNow", "TooManyConnections"} {
		if !outage(fault.Wrap(fault.Kind(kind), nil, "x")) {
			t.Error(kind)
		}
	}
	if !outage(&sandboxOutage{cause: errors.New("x")}) {
		t.Error("a missing sandbox is an outage")
	}
	for _, err := range []error{fault.Value("x"), errors.New("x"), fault.Wrap("UniqueViolation", nil, "x")} {
		if outage(err) {
			t.Error(err)
		}
	}
}

func TestAFullDiskOfDockerIsRecognised(t *testing.T) {
	daemon := errors.New("Error response from daemon: mkdir /var/lib/docker/overlay2/x: no space left on device")
	for _, c := range []struct {
		err  error
		want bool
	}{
		{fault.Wrap(fault.RuntimeError, daemon, "The sandbox container cannot be created"), true},
		{fault.Wrap(fault.RuntimeError, errors.New("no such image"), "The sandbox container cannot be created"), false},
		{fs.ErrPermission, false}, {nil, false},
	} {
		if got := exhausted(c.err); got != c.want {
			t.Errorf("%v gives %v", c.err, got)
		}
	}
}

func TestAnUnreadableInputHasNoKind(t *testing.T) {
	for _, content := range []string{`[]`, `{}`, `{"payload":[]}`, `{"payload":{"kind":5}}`, `{"payload":{"item_id":"A"}}`} {
		in := readInput(rows.Message{Content: []byte(content)})
		if _, err := known(in); fault.KindOf(err) != "ValueError" {
			t.Errorf("%s: %v", content, err)
		}
	}
}

func TestAContinuationKeepsTheNewsItIsAbout(t *testing.T) {
	first := received(t, "item:A:1", rows.ItemPayload{Kind: "NEW_ITEM", ItemID: "A"})
	if first.newsKind() != contracts.NewItem || first.newsKey() != "item:A:1" {
		t.Fatalf("%+v", first)
	}
	second := received(t, "continue:7", first.news())
	if second.Kind != contracts.Continue || second.newsKind() != contracts.NewItem || second.newsKey() != "item:A:1" || second.ItemID != "A" {
		t.Fatalf("%+v", second)
	}
	moved := -5.6
	date := received(t, "milestone:M", rows.MilestonePayload{Kind: "MILESTONE", EventID: "E", MilestoneID: "M", Moved: &moved})
	if next := received(t, "continue:8", date.news()); next.MilestoneID != "M" || next.Moved == nil || *next.Moved != moved || next.newsKind() != contracts.Milestone || next.newsKey() != "milestone:M" {
		t.Fatalf("%+v", next)
	}
}

func received(t *testing.T, key string, value any) input {
	t.Helper()
	content, err := inputContent(value, nil)
	if err != nil {
		t.Fatal(err)
	}
	return readInput(rows.Message{DedupKey: &key, Kind: rows.MessageInput, Content: content})
}
