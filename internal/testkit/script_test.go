package testkit

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func scripted(answers map[string]table) (*script, *[]string) {
	var asked []string
	return &script{
		variables: map[string]string{},
		connect: func(role string) error {
			asked = append(asked, "connect "+role)
			return nil
		},
		query: func(sql string) (table, error) {
			sql = strings.Join(strings.Fields(sql), " ")
			asked = append(asked, sql)
			if sql == "fail" {
				return table{}, errors.New("refused")
			}
			return answers[sql], nil
		},
	}, &asked
}

func TestScriptSplitsStatementsLikePsql(t *testing.T) {
	run, asked := scripted(nil)
	err := run.execute(`-- a comment; with a semicolon
\set ON_ERROR_STOP 1
\pset format unaligned
SELECT 'a;b''c', "x;y", E'it\'s;' /* ; */ -- ;
;
CREATE RULE r AS (SELECT 1; SELECT 2);
DO $$ BEGIN PERFORM ':no'; END $$;
SELECT $tag$ $$ ; $tag$, a$1, b::text, c[1:2], '{"a":1}'::jsonb;
\c - tank
SELECT 1;`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`SELECT 'a;b''c', "x;y", E'it\'s;'`,
		`CREATE RULE r AS (SELECT 1; SELECT 2)`,
		`DO $$ BEGIN PERFORM ':no'; END $$`,
		`SELECT $tag$ $$ ; $tag$, a$1, b::text, c[1:2], '{"a":1}'::jsonb`,
		`connect tank`,
		`SELECT 1`,
	}
	if !slices.Equal(*asked, want) {
		t.Fatalf("got  %q\nwant %q", *asked, want)
	}
}

func TestScriptVariables(t *testing.T) {
	run, asked := scripted(map[string]table{
		"SELECT it": {columns: []string{"id", "gone"}, rows: [][][]byte{{[]byte("it's"), nil}}},
	})
	err := run.execute(`\set claim 'SELECT ''x'' WHERE a = %L'
\set gone_gone 1
\set claim_two :claim ' AND b\\c'
SELECT it \gset gone_
\echo 'now' :gone_id
SELECT f(:'claim'), :claim, :'gone_id', :"gone_id", ':claim', :gone_gone, :'claim_two';`)
	if err != nil {
		t.Fatal(err)
	}
	want := `SELECT f('SELECT ''x'' WHERE a = %L'), SELECT 'x' WHERE a = %L, 'it''s', "it's", ':claim', :gone_gone, ` +
		`E'SELECT ''x'' WHERE a = %L AND b\\c'`
	if got := (*asked)[1]; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if !slices.Equal(run.output, []string{"now it's"}) {
		t.Fatalf("output %q", run.output)
	}
}

func TestScriptPrintsRowsAndStopsAtTheFirstError(t *testing.T) {
	run, asked := scripted(map[string]table{"SELECT 1": {rows: [][][]byte{{[]byte("a"), nil}, {[]byte("b"), []byte("c")}}}})
	err := run.execute("SELECT 1;\n\nfail;\nSELECT 1;")
	if err == nil || err.Error() != "line 3: refused" || len(*asked) != 2 {
		t.Fatalf("%v after %q", err, *asked)
	}
	if !slices.Equal(run.output, []string{"a|", "b|c"}) {
		t.Fatalf("output %q", run.output)
	}
}

func TestScriptRefusesWhatItDoesNotKnow(t *testing.T) {
	for text, want := range map[string]string{
		`\copy x`:            `line 1: the command \copy x is not supported`,
		"SELECT 1":           "the script ends inside the statement SELECT 1",
		"\nSELECT 1 \\gset":  `line 2: \gset needs one row, the statement gave 0`,
		`\set a 'open`:       "line 1: a command has an unterminated quoted word",
		"SELECT ')' ( ; 1; ": "the script ends inside the statement SELECT ')' ( ; 1;",
	} {
		run, _ := scripted(nil)
		if err := run.execute(text); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", text, err, want)
		}
	}
}
