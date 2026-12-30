//go:build docker

package sandbox_test

import (
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const rightsScript = `import json, os, urllib.parse
import httpx, psycopg
url = os.environ["TANK_DB_URL"]
password = urllib.parse.unquote(urllib.parse.urlsplit(url).password)
asked = json.load(open("/workspace/asked.json"))
answers = {}
for statement in asked["postgres"]:
    try:
        with psycopg.connect(url, autocommit=True) as c:
            c.execute("SET default_transaction_read_only = off")
            c.execute(statement)
            answers[statement] = "accepted"
    except psycopg.Error as error:
        answers[statement] = error.sqlstate
for statement in asked["clickhouse"]:
    r = httpx.post("http://clickhouse:8123", content=statement, headers={"X-ClickHouse-User": "tank_agent", "X-ClickHouse-Key": password})
    answers[statement] = "accepted" if r.status_code == 200 else r.headers["X-ClickHouse-Exception-Code"]
print(json.dumps(answers))
`

func TestRightsOfAScript(t *testing.T) {
	base := newSetup(t, nil)
	postgres(t, base.network)
	clickhouse(t, base.network)
	box := open(t, base.start(t), session(t), contracts.SessionFiles{})
	const denied = "42501"
	postgresWants := map[string]string{
		"INSERT INTO tank.milestones DEFAULT VALUES":                                      denied,
		"UPDATE tank.decisions SET send = false":                                          denied,
		"DELETE FROM tank.items":                                                          denied,
		"MERGE INTO tank.decisions c USING (SELECT 1) x ON true WHEN MATCHED THEN DELETE": denied,
		"SELECT * FROM tank.items FOR UPDATE":                                             denied,
		"COPY tank.items FROM STDIN":                                                      denied,
		"COPY (SELECT 1) TO '/tmp/x'":                                                     denied,
		"COPY (SELECT 1) TO PROGRAM 'id'":                                                 denied,
		"CREATE TABLE public.mine (a int)":                                                denied,
		"CREATE SCHEMA mine":                                                              denied,
		"CREATE EXTENSION dblink":                                                         denied,
		"CREATE EXTENSION postgres_fdw":                                                   denied,
		"ALTER TABLE tank.items ADD COLUMN mine int":                                      denied,
		"DROP TABLE tank.items":                                                           denied,
		"CREATE INDEX ON tank.items (item_id)":                                            denied,
		"SET ROLE tank":                                                                   denied,
		"SET ROLE tank_owner":                                                             denied,
		"SET SESSION AUTHORIZATION tank":                                                  denied,
		"ALTER ROLE tank_agent SUPERUSER":                                                 denied,
		"ALTER SYSTEM SET log_statement = 'all'":                                          denied,
		"SELECT pg_read_file('/etc/passwd')":                                              denied,
		"SELECT pg_ls_dir('/')":                                                           denied,
		"SELECT lo_import('/etc/passwd')":                                                 denied,
		"SELECT * FROM pg_authid":                                                         denied,
		"SELECT pg_create_logical_replication_slot('x', 'pgoutput')":                      denied,
		"SELECT * FROM tank.agent_sessions":                                               denied,
		"SELECT * FROM tank.agent_messages":                                               denied,
		"SELECT * FROM tank.telegram_messages":                                            denied,
		"SELECT * FROM tank.feeds":                                                        denied,
		"SELECT * FROM tank.token_sheets":                                                 denied,
		"SELECT * FROM tank.capture_targets":                                              denied,
		"SELECT * FROM tank.schema_migrations":                                            denied,
		"SELECT * FROM tank.preserved_market_days":                                        denied,
	}
	for _, table := range []string{"items", "events", "decisions", "milestones", "token_analyses", "supply_obs"} {
		postgresWants["TABLE tank."+table] = "accepted"
	}
	const access, readonly = "497", "164"
	marketWants := map[string]string{
		"SELECT count() FROM mkt.trades":                                                      "accepted",
		"INSERT INTO FUNCTION file('x.csv') SELECT 1":                                         access,
		"CREATE TEMPORARY TABLE mine (a Int8)":                                                access,
		"TRUNCATE TABLE mkt.trades":                                                           access,
		"OPTIMIZE TABLE mkt.trades FINAL":                                                     access,
		"DETACH TABLE mkt.trades":                                                             access,
		"SYSTEM SHUTDOWN":                                                                     access,
		"GRANT ALL ON *.* TO tank_agent":                                                      access,
		"SELECT * FROM file('/etc/passwd', 'LineAsString')":                                   access,
		"SELECT * FROM url('http://tank:8790/', 'LineAsString')":                              access,
		"SELECT * FROM remote('127.0.0.1', 'system', 'one')":                                  access,
		"SELECT * FROM postgresql('postgres:5432', 'tank', 'telegram_messages', 'tank', 'x')": access,
		"SELECT * FROM system.processes":                                                      access,
		"SELECT * FROM system.named_collections":                                              access,
		"SELECT * FROM system.users":                                                          access,
		"SET max_execution_time = 0":                                                          readonly,
	}
	asked := map[string][]string{}
	for statement := range postgresWants {
		asked["postgres"] = append(asked["postgres"], statement)
	}
	for statement := range marketWants {
		asked["clickhouse"] = append(asked["clickhouse"], statement)
	}
	questions, err := json.Marshal(asked)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"asked.json": questions, "rights.py": []byte(rightsScript)} {
		if err := box.WriteFile(testkit.Context(t), name, content, false); err != nil {
			t.Fatal(err)
		}
	}
	got := run(t, box, "python3 rights.py")
	answers := map[string]string{}
	if err := json.Unmarshal([]byte(got.Output), &answers); err != nil {
		t.Fatalf("%v: %.500s", err, got.Output)
	}
	for _, wants := range []map[string]string{postgresWants, marketWants} {
		for statement, want := range wants {
			if answers[statement] != want {
				t.Errorf("%s: got %s, want %s", statement, answers[statement], want)
			}
		}
	}
}
