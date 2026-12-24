//go:build integration

package pg

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/cutover/pg/olddb"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func converter(t *testing.T, s *store.Store) *Converter {
	t.Helper()
	c, err := New(Deps{
		Store: s, Sources: olddb.Sources(t), Now: olddb.Now(), Build: "test",
		Chats: Chats{Alerts: olddb.Alerts, Ops: olddb.Ops, Names: olddb.Names()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func opened(t *testing.T) (*Converter, *store.Store, *pgx.Conn) {
	t.Helper()
	s, admin := olddb.Open(t)
	return converter(t, s), s, admin
}

func TestConvertEverything(t *testing.T) {
	c, _, _ := opened(t)
	ctx := testkit.Context(t)
	report, err := c.Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range report.Refused {
		t.Errorf("refused %+v", f)
	}
	for _, f := range report.LeftOut {
		t.Logf("left %+v", f)
	}
	t.Logf("%+v", report.Rows)
	if t.Failed() {
		return
	}
	if _, err := c.Convert(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := c.Verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Faults {
		t.Errorf("%+v", f)
	}
}
