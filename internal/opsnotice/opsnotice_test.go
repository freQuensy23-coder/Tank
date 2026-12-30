package opsnotice

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	opsChat  = -100123
	diskText = "data disk free 20.0 of 93.9 GiB"
)

func generation(t *testing.T, change func(*config.Settings), thresholds string) *config.Generation {
	t.Helper()
	gen := testkit.Generation(t)
	settings := gen.Settings()
	settings.OpsProgressEnabled = true
	if change != nil {
		change(&settings)
	}
	files := map[string][]byte{}
	for _, name := range []string{"sources.yaml", "thresholds.yaml"} {
		content, err := gen.Bytes(name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = content
	}
	if thresholds != "" {
		files["thresholds.yaml"] = []byte(thresholds)
	}
	gen, err := config.NewTestGeneration(settings, files, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return gen
}

func newNotices(t *testing.T, d Deps) *Notices {
	t.Helper()
	if d.Gen == nil {
		d.Gen = generation(t, nil, "")
	}
	n, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	n.disk = func(string) (space, error) { return space{free: 20 * gib, total: 100844949504}, nil }
	return n
}

func moment(t *testing.T, v any) *time.Time {
	t.Helper()
	at, ok := v.(time.Time)
	if !ok {
		return nil
	}
	return &at
}

func integer(v any) int64 {
	n, _ := record.Int(record.Record{"n": v}, "n")
	return n
}

func decimal(v any) float64 {
	f, _ := record.Float(record.Record{"n": v}, "n")
	return f
}

func TestParity_agent_stall(t *testing.T) {
	golden.Run(t, filepath.Join("testdata", "golden", "notices.jsonl.gz"), map[string]func(golden.Case) (any, error){
		"agent_stall": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			facts := agentdb.StallFacts{
				Waiting: int(integer(args[1])), OldestWaiting: moment(t, args[2]), Running: int(integer(args[3])),
				RunningSince: moment(t, args[4]), ModelCallsWithin: int(integer(args[5])),
			}
			now := *moment(t, args[0])
			n := Notices{
				stall: limitOf("agent_stall_alarm_min", decimal(args[6])),
				queue: limitOf("agent_queue_alarm_min", decimal(args[7])),
			}
			reasons := n.stallReasons(facts, now)
			if len(reasons) == 0 {
				return nil, nil
			}
			return record.Record{"text": n.stallText(facts, reasons, now), "reasons": reasons}, nil
		},
		"heartbeat": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			n := Notices{readAlarm: 0.1, lowDisk: defaultLowDiskGiB, feeds: []feed{
				{"S16", "https://a.example", "S16:0"}, {"S16", "https://b.example", "S16:1"}, {"S29", "x", "S29:0"},
			}, disk: func(string) (space, error) {
				return space{free: uint64(integer(args[8])), total: 100844949504}, nil
			}}
			var stored []rows.Feed
			for _, f := range append([]feed{{"S99", "old", "S99:0"}}, n.feeds...) {
				counts := record.List(args[7].(record.Record), f.label)
				if counts == nil {
					continue
				}
				recent := make([]bool, integer(counts[1]))
				for i := range recent {
					recent[i] = int64(i) >= integer(counts[0])
				}
				stored = append(stored, rows.Feed{SourceID: f.source, Feed: f.key, RecentReads: recent})
			}
			text := numbers{
				Researched: integer(args[9]), Alerts: integer(args[1]), NotSent: integer(args[10]), LongestWait: decimal(args[11]),
				HotTokens: integer(args[2]), Lag: decimal(args[3]), Queued: integer(args[4]),
				Running: integer(args[5]), FailedCards: integer(args[6]), FilterCalls: 3, TokensIn: 40, TokensOut: 5,
			}.text(n.diskLabel(), nil, n.failing(stored))
			before, after, found := strings.Cut(text, "filter calls=3, tokens=40/5")
			if !found {
				return nil, errors.New("no filter calls in " + text)
			}
			return before + "LLM spending=$0" + after, nil
		},
	}, golden.CompareOptions{})
}

func TestPort_test_free_space_of_the_data_volume_is_always_shown_and_marked_when_low(t *testing.T) {
	n := newNotices(t, Deps{Gen: generation(t, func(s *config.Settings) { s.DataDir = "/data" }, "")})
	for free, label := range map[uint64]string{
		10 * gib:   "data disk free 10.0 of 93.9 GiB",
		10*gib - 1: "LOW DISK SPACE: data disk free 10.0 of 93.9 GiB",
	} {
		asked := ""
		n.disk = func(path string) (space, error) {
			asked = path
			return space{free: free, total: 100844949504}, nil
		}
		if got := n.diskLabel(); got != label || asked != "/data" {
			t.Errorf("got %q for %q, want %q", got, asked, label)
		}
	}
}

func TestPort_test_an_unreadable_data_volume_does_not_stop_the_heartbeat(t *testing.T) {
	n := newNotices(t, Deps{})
	n.disk, n.dataDir = diskSpace, filepath.Join(t.TempDir(), "missing")
	if got := n.diskLabel(); got != "data disk free space unknown" {
		t.Error(got)
	}
	n.dataDir = t.TempDir()
	usage, err := n.disk(n.dataDir)
	if err != nil || usage.total == 0 || usage.free > usage.total {
		t.Errorf("got %+v, %v", usage, err)
	}
}

func TestSettingsOfTheAlarms(t *testing.T) {
	n := newNotices(t, Deps{})
	if n.stall != limitOf("agent_stall_alarm_min", 15) || n.queue != limitOf("agent_queue_alarm_min", 30) || n.hour != 8 || n.minute != 0 ||
		n.readAlarm != 0.1 || n.lowDisk != 10 || n.checkDeletes {
		t.Errorf("got %+v", n)
	}
	n = newNotices(t, Deps{Gen: generation(t, nil, "agent_stall_alarm_min: 7.5\nagent_queue_alarm_min: 45\nheartbeat_utc: '06:45'\ndisk_free_low_gib: 3\n")})
	if n.stall.label != "7.5" || n.stall.window != 450*time.Second || n.queue.label != "45" || n.queue.window != 45*time.Minute ||
		n.hour != 6 || n.minute != 45 || n.lowDisk != 3 {
		t.Errorf("got %+v", n)
	}
	n = newNotices(t, Deps{Gen: generation(t, nil, "filter_cutoff: 0.5\n")})
	if n.stall.label != "15" || n.queue.label != "30" || n.hour != 8 {
		t.Errorf("got %+v", n)
	}
	_, err := New(Deps{Gen: generation(t, nil, "heartbeat_utc: morning\n")})
	if err == nil || err.Error() != "heartbeat_utc must look like 08:00, not morning" {
		t.Errorf("got %v", err)
	}
	if steps := n.Steps(); len(steps) != 2 || steps[0].Every != time.Minute || steps[1].Every != time.Minute {
		t.Errorf("got %+v", steps)
	}
}

type noOutbox struct{ contracts.Outbox }

func (noOutbox) Enqueue(context.Context, store.Tx, contracts.OutMessage) (int64, bool, error) {
	return 0, false, errors.New("nothing may be sent")
}

func TestNothingIsSentWithoutAChatOrWhenSwitchedOff(t *testing.T) {
	ctx, errs := context.Background(), []contracts.EntryError{{Reason: "NO_CURSOR"}}
	for name, d := range map[string]Deps{
		"no chat":      {Gen: generation(t, nil, "")},
		"switched off": {Gen: generation(t, func(s *config.Settings) { s.OpsProgressEnabled = false }, ""), OpsChat: opsChat},
		"replay":       {Gen: generation(t, func(s *config.Settings) { s.Replay = true }, ""), OpsChat: opsChat},
	} {
		d.Outbox = noOutbox{}
		n := newNotices(t, d)
		if err := n.EntryErrors(ctx, nil, "S16", "https://a", errs, testkit.Now()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if d.OpsChat != 0 {
			continue
		}
		if err := errors.Join(n.DeliveryFailed(ctx, nil, 1, "D"), n.DateDecided(ctx, nil, rows.Decision{}, "s", "m"), n.checkStall(ctx, testkit.Now()),
			n.heartbeat(ctx, testkit.Now().Add(9*time.Hour))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
