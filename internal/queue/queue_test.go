package queue_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/queue"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type functions = map[string]func(golden.Case) (any, error)

func arguments(c golden.Case) (record.Record, error) { return record.DecodeRecord(c.Args) }

func anchor(args record.Record, field string) (*timeprec.Timestamp, error) {
	if args[field] == nil {
		return nil, nil
	}
	stamp, err := timeprec.Propagate(record.Record{field: args[field]}, field, timeprec.PropagateOptions{})
	return &stamp, err
}

func number(args record.Record, key string) int {
	value, _ := record.Int(args, key)
	return int(value)
}

func TestParity__job(t *testing.T) {
	golden.Run(t, "testdata/golden/jobs.jsonl.gz", functions{
		"job": func(c golden.Case) (any, error) {
			args, err := arguments(c)
			if err != nil {
				return nil, err
			}
			runAfter, err := anchor(args, "run_after")
			if err != nil {
				return nil, err
			}
			expiresAt, err := anchor(args, "expires_at")
			if err != nil {
				return nil, err
			}
			doc, err := queue.New(nil, testkit.Clock(), clock.NewSeqIDs(), nil).Document(queue.Request{
				Kind: queue.Kind(record.Str(args, "kind")), Payload: record.Map(args, "payload"), IdemKey: "idem",
				Priority: number(args, "priority"), MaxAttempts: number(args, "max_attempts"), RunAfter: runAfter, ExpiresAt: expiresAt,
			})
			if err != nil {
				return nil, err
			}
			if !strings.HasPrefix(record.Str(doc, "job_id"), "JOB-") {
				t.Errorf("job id %v", doc["job_id"])
			}
			delete(doc, "job_id")
			return record.Jsonable(doc)
		},
	}, golden.CompareOptions{})
}

func TestParity_retry_delay_and_timeouts(t *testing.T) {
	golden.Run(t, "testdata/golden/rules.jsonl.gz", functions{
		"retry_delay": func(c golden.Case) (any, error) {
			args, err := arguments(c)
			delay := queue.RetryDelay(queue.Kind(record.Str(args, "kind")), number(args, "attempts"))
			return int64(delay / time.Second), err
		},
		"handler_timeout": func(c golden.Case) (any, error) {
			args, err := arguments(c)
			return int64(queue.HandlerTimeout(queue.Kind(record.Str(args, "kind"))) / time.Second), err
		},
	}, golden.CompareOptions{})
}

func TestParity_claim_and_recovery_sql(t *testing.T) {
	squeezed := func(sql string) (any, error) { return strings.Join(strings.Fields(sql), " "), nil }
	golden.Run(t, "testdata/golden/sql.jsonl.gz", functions{
		"claim_sql":   func(golden.Case) (any, error) { return squeezed(queue.ClaimSQL) },
		"recover_sql": func(golden.Case) (any, error) { return squeezed(queue.RecoverSQL) },
		"claim_params": func(c golden.Case) (any, error) {
			args, err := arguments(c)
			if err != nil {
				return nil, err
			}
			return map[string]any(queue.ClaimArguments(record.Strings(args, "held"))), nil
		},
	}, golden.CompareOptions{IntEqFloat: true})
}

func TestPort_decision_backoff_spans_the_job_window(t *testing.T) {
	var window time.Duration
	for attempt := 1; attempt < 30; attempt++ {
		window += queue.RetryDelay(queue.FilterItem, attempt)
	}
	if expiry, ok := queue.DefaultExpiry(queue.FilterItem); !ok || window < expiry {
		t.Fatalf("retries span %v of %v", window, expiry)
	}
}

func TestJobReadsItsDocument(t *testing.T) {
	doc, err := record.DecodeRecord([]byte(`{"job_id":"J","type":"DELIVER","idem_key":"k","status":"RUNNING","attempts":2,
		"max_attempts":3,"priority":1,"last_error":null,"run_after":"2026-12-24T01:02:03Z","expires_at":null,
		"payload":{"_depends_on":["A","B"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	job := queue.Job{Doc: doc}
	if job.ID() != "J" || job.Kind() != queue.Deliver || job.IdemKey() != "k" || job.Status() != queue.Running ||
		job.Attempts() != 2 || job.MaxAttempts() != 3 || job.Priority() != 1 || job.LastError() != "" {
		t.Fatalf("job %+v", job)
	}
	if after, ok := job.RunAfter(); !ok || !after.Equal(time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC)) {
		t.Fatalf("run_after %v %v", after, ok)
	}
	if _, ok := job.ExpiresAt(); ok {
		t.Fatal("a null expiry is present")
	}
	if needs := job.DependsOn(); len(needs) != 2 || needs[1] != "B" {
		t.Fatalf("dependencies %v", needs)
	}
	if _, present := job.Result(); present {
		t.Fatal("a missing result is present")
	}
	doc["result"] = nil
	if value, present := job.Result(); !present || value != nil {
		t.Fatalf("result %v %v", value, present)
	}
}

func TestDeferredIsAnError(t *testing.T) {
	var deferred *queue.Deferred
	if err := error(&queue.Deferred{Text: "later"}); !errors.As(err, &deferred) || err.Error() != "later" {
		t.Fatal(err)
	}
}

func TestOnlySessionJobsNeedAdmission(t *testing.T) {
	for _, kind := range []queue.Kind{
		queue.FilterItem, queue.RouteItem, queue.EscalateTokens, queue.RunMarketTruth, queue.Deliver, queue.EvalConditions,
		queue.MilestoneCheck, queue.ReactionCapture, queue.TelegramAnswer,
	} {
		if queue.Admitted(kind) {
			t.Errorf("%s needs admission", kind)
		}
	}
	if !queue.Admitted(queue.AgentMessage) || !queue.Admitted(queue.ScoutReview) {
		t.Fatal("an agent session job needs no admission")
	}
}
