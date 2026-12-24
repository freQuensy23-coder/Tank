package cutover

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/cutover/pg"
)

func TestParseChats(t *testing.T) {
	got, err := ParseChats([]string{"@alerts=-100123", "a=b=7"})
	if err != nil || !reflect.DeepEqual(got, map[string]int64{"@alerts": -100123, "a=b": 7}) {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"alerts", "=5", "alerts=", "alerts=x"} {
		if _, err := ParseChats([]string{bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestConnectionIsNamed(t *testing.T) {
	for raw, want := range map[string]string{
		"postgresql://u:p%40@h:5/d?sslmode=disable": "postgresql://u:p%40@h:5/d?application_name=tank%20cutover&sslmode=disable",
		"host=h dbname=d": "host=h dbname=d application_name='tank cutover'",
	} {
		if got := named(raw); got != want {
			t.Errorf("%s", got)
		}
	}
}

func TestNewNeedsItsSettings(t *testing.T) {
	good := Deps{DatabaseURL: "postgres://h/d", DataDir: "d", Clock: clock.System{}}
	if _, err := New(good); err != nil {
		t.Error(err)
	}
	for _, spoil := range []func(*Deps){
		func(d *Deps) { d.DatabaseURL = "" }, func(d *Deps) { d.DataDir = "" }, func(d *Deps) { d.Clock = nil },
	} {
		bad := good
		spoil(&bad)
		if _, err := New(bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestStateFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if state, err := ReadState(dir); err != nil || state != (State{}) {
		t.Fatalf("%+v %v", state, err)
	}
	first := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	mark := Mark{Now: first, Jobs: 3, JobsCreated: &first}
	if err := writeState(dir, State{Mark: &mark}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{first, first.Add(time.Hour)} {
		if err := Release(dir, at); err != nil {
			t.Fatal(err)
		}
	}
	state, err := ReadState(dir)
	if err != nil || !state.Mark.equal(mark) || !state.ReleasedAt.Equal(first) {
		t.Errorf("%+v %v", state, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 1 {
		t.Errorf("%v", left)
	}
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState(dir); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Error(err)
	}
	if err := Release(dir, first); err == nil {
		t.Error("a damaged file was overwritten")
	}
	if err := writeState(dir, State{Returned: &pg.Returned{JobsDone: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := Release(dir, first); err != nil {
		t.Fatal(err)
	}
	if state, err := ReadState(dir); err != nil || state.Returned != nil || state.ReleasedAt == nil {
		t.Errorf("a new release still counts as given back: %+v %v", state, err)
	}
}

func TestMarkNoticesEveryChange(t *testing.T) {
	at, later := time.Unix(100, 0), time.Unix(200, 0)
	mark := Mark{Jobs: 1, JobsCreated: &at, JobsFinished: &at, ItemsObserved: &at}
	for name, change := range map[string]func(*Mark){
		"jobs": func(m *Mark) { m.Jobs++ }, "created": func(m *Mark) { m.JobsCreated = &later },
		"finished": func(m *Mark) { m.JobsFinished = nil }, "items": func(m *Mark) { m.ItemsObserved = &later },
	} {
		other := mark
		change(&other)
		if mark.equal(other) || other.equal(mark) {
			t.Error(name)
		}
	}
	other := mark
	other.Now = later
	if !mark.equal(other) {
		t.Error("the time of the plan is not a change")
	}
}
