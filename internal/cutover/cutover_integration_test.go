//go:build integration

package cutover

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type fixture struct {
	*Cutover
	admin *pgx.Conn
	url   string
}

func prepared(t *testing.T) fixture {
	t.Helper()
	s, admin := olddb.Open(t)
	url := s.Pool().Config().ConnConfig.ConnString()
	s.Close()
	return fixture{Cutover: commands(t, url, olddb.Now()), admin: admin, url: url}
}

func commands(t *testing.T, url string, now time.Time) *Cutover {
	t.Helper()
	c, err := New(Deps{
		DatabaseURL: url, DataDir: t.TempDir(), Sources: olddb.Sources(t), Build: "test", Clock: clock.NewFake(now),
		Chats: pg.Chats{Alerts: olddb.Alerts, Ops: olddb.Ops, Names: olddb.Names()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func refused(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("got %v, want %q", err, part)
	}
}

func TestCheckConvertVerifyAndBack(t *testing.T) {
	f := prepared(t)
	ctx := testkit.Context(t)
	if _, err := f.Verify(ctx); err == nil {
		t.Error("verify without a conversion")
	}
	_, err := f.Back(ctx)
	refused(t, err, "no mark of a conversion")
	if _, err := f.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if state, err := ReadState(f.DataDir); err != nil || state.Mark != nil {
		t.Errorf("the check wrote %+v %v", state, err)
	}

	olddb.Exec(t, f.admin, `CREATE FUNCTION public.broken() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'broken'; END $$`)
	olddb.Exec(t, f.admin, `CREATE TRIGGER broken BEFORE INSERT ON tank.cards EXECUTE FUNCTION public.broken()`)
	_, err = f.PG(ctx)
	refused(t, err, "broken")
	olddb.Exec(t, f.admin, `DROP TRIGGER broken ON tank.cards`)
	f.Clock = clock.NewFake(olddb.Now().Add(time.Hour))
	if _, err := f.PG(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := ReadState(f.DataDir)
	if err != nil || !state.Mark.Now.Equal(olddb.Now()) {
		t.Errorf("the second attempt used another time: %+v %v", state, err)
	}
	if result, err := f.Verify(ctx); err != nil {
		t.Errorf("%v %+v", err, result.Faults)
	}
	olddb.Exec(t, f.admin, `DELETE FROM tank.watches WHERE watch_id = 'CND-SEED-armed'`)
	result, err := f.Verify(ctx)
	refused(t, err, "differs from the old one")
	if len(result.Faults) == 0 {
		t.Error("no faults are listed")
	}

	if err := Release(f.DataDir, f.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() error{
		"check":  func() error { _, err := f.Check(ctx); return err },
		"pg":     func() error { _, err := f.PG(ctx); return err },
		"verify": func() error { _, err := f.Verify(ctx); return err },
	} {
		t.Run(name, func(t *testing.T) { refused(t, run(), "only a finished tank cutover back lifts this") })
	}
	olddb.Exec(t, f.admin, `CREATE TRIGGER broken BEFORE UPDATE ON ops.jobs FOR EACH ROW EXECUTE FUNCTION public.broken()`)
	_, err = f.Back(ctx)
	refused(t, err, "broken")
	_, err = f.PG(ctx)
	refused(t, err, "The way back has begun")
	olddb.Exec(t, f.admin, `DROP TRIGGER broken ON ops.jobs`)
	done, err := f.Back(ctx)
	if err != nil || done.JobsDone == 0 {
		t.Errorf("%+v %v", done, err)
	}
	if state, err := ReadState(f.DataDir); err != nil || state.Mark != nil || state.ReleasedAt != nil || state.BackAt != nil {
		t.Errorf("%+v %v", state, err)
	}
	if again, err := f.Back(ctx); err != nil || !reflect.DeepEqual(again, done) {
		t.Errorf("a finished way back is not finished when it is run again: %+v %v", again, err)
	}
	if _, err := f.Check(ctx); err != nil {
		t.Errorf("the next attempt is refused: %v", err)
	}
	_, err = f.PG(ctx)
	refused(t, err, "Empty the schema tank")
}

func TestAChangedOldDatabaseIsRefused(t *testing.T) {
	f := prepared(t)
	ctx := testkit.Context(t)
	if _, err := f.PG(ctx); err != nil {
		t.Fatal(err)
	}
	if again, err := f.PG(ctx); err != nil {
		t.Error(err)
	} else {
		for table, n := range again.Inserted {
			if n != 0 {
				t.Errorf("%s: %d", table, n)
			}
		}
	}
	olddb.Exec(t, f.admin, `UPDATE ops.jobs SET created_at = created_at + interval '1 day' WHERE job_id = (SELECT max(job_id) FROM ops.jobs)`)
	_, err := f.PG(ctx)
	refused(t, err, "the old database has changed since")
	_, err = f.Verify(ctx)
	refused(t, err, "The old database has changed since the conversion")
	_, err = f.Back(ctx)
	refused(t, err, "The old database has changed since the conversion")
}

func TestARunningServiceIsRefused(t *testing.T) {
	f := prepared(t)
	ctx := testkit.Context(t)
	other, err := pgx.Connect(ctx, f.url)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.PG(ctx)
	refused(t, err, "1 other connections")
	service, err := store.Open(ctx, store.Config{URL: f.url, MinConn: 1, MaxConn: 2, Clock: f.Clock, Log: f.Log})
	if err != nil {
		t.Fatal(err)
	}
	lock, held, err := service.AcquireSessionLock(ctx, serveLock)
	if err != nil || !held {
		t.Fatalf("%v %v", held, err)
	}
	_, err = f.Check(ctx)
	refused(t, err, "Another tank process holds the lock")
	if err := lock.Release(ctx); err != nil {
		t.Fatal(err)
	}
	service.Close()
	if err := other.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if !eventuallyChecks(t, f) {
		t.Error("the check is still refused after the service has stopped")
	}
	olddb.Exec(t, f.admin, `UPDATE ops.jobs SET status = 'RUNNING' WHERE job_id = (SELECT max(job_id) FROM ops.jobs WHERE status = 'QUEUED')`)
	_, err = f.PG(ctx)
	refused(t, err, "1 old jobs are RUNNING")
	olddb.Exec(t, f.admin, `UPDATE ops.jobs SET expires_at = '2026-12-24T00:00:00Z' WHERE status = 'RUNNING'`)
	if _, err := f.Check(ctx); err != nil {
		t.Errorf("an expired job holds the cutover: %v", err)
	}
}

func eventuallyChecks(t *testing.T, f fixture) bool {
	t.Helper()
	ok := false
	testkit.Eventually(t, time.Minute, func() bool {
		_, err := f.Check(testkit.Context(t))
		ok = err == nil
		return ok
	})
	return ok
}

func TestARefusalWritesNothing(t *testing.T) {
	f := prepared(t)
	f.Chats.Names = nil
	for _, run := range []func() error{
		func() error { _, err := f.Check(testkit.Context(t)); return err },
		func() error { _, err := f.PG(testkit.Context(t)); return err },
	} {
		err := run()
		var refusal *pg.Refusal
		if !errors.As(err, &refusal) || len(refusal.Findings) == 0 {
			t.Errorf("%v", err)
		}
	}
	var stored int
	if err := f.admin.QueryRow(testkit.Context(t), `SELECT (SELECT count(*) FROM tank.items) + (SELECT count(*) FROM tank.events)`).Scan(&stored); err != nil || stored != 0 {
		t.Errorf("%d rows, %v", stored, err)
	}
	if state, err := ReadState(f.DataDir); err != nil || state != (State{}) {
		t.Errorf("%+v %v", state, err)
	}
}

func TestAnItemWhoseTimeIsNoTimeIsNamed(t *testing.T) {
	f := prepared(t)
	olddb.Exec(t, f.admin, `SET session_replication_role = replica`)
	olddb.Exec(t, f.admin, `UPDATE ingest.source_items SET document = document || '{"observed_at": "abc"}' WHERE item_id = 'ITM-SEED-skipped'`)
	_, err := f.Check(testkit.Context(t))
	refused(t, err, "ITM-SEED-skipped")
	var refusal *pg.Refusal
	if !errors.As(err, &refusal) || len(refusal.Findings) != 1 {
		t.Errorf("%v", err)
	}
}
