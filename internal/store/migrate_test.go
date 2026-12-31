package store

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"
	"testing/fstest"
)

var released = map[string]string{
	"0001_baseline":      "66f180115f1c2ead021186681eaa617d431ece2d2e1b820d3d04754d71bfc906",
	"0002_deep_research": "eebfc645f873b1edba580f8e2396a27070de287951a0a84f006788b393869b92",
	"0003_one_decision":  "65e7f875f0a670b490961a3ab268afe4aca2ddc8772c67a5b78cc8266bdb5cab",
	"0004_wake_on_price": "e266e2d2ee455ba794428708394d5d13031d463d20d1010347ad420be5883b29",
}

func TestAnAppliedMigrationIsNeverEdited(t *testing.T) {
	for _, version := range Versions() {
		text, err := migrations.ReadFile("migrations/" + version + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(text)
		if got := hex.EncodeToString(sum[:]); got != released[version] {
			t.Errorf("%s has the hash %s, want %q", version, got, released[version])
		}
	}
	if len(released) != len(Versions()) {
		t.Errorf("%d migrations, %d hashes", len(Versions()), len(released))
	}
}

func TestPendingMigrationsComeInOrder(t *testing.T) {
	files := fstest.MapFS{
		"migrations/0010_c.sql": {Data: []byte("C;")},
		"migrations/0002_b.sql": {Data: []byte("B;")},
		"migrations/0001_a.sql": {Data: []byte("A;")},
		"migrations/notes.txt":  {Data: []byte("no")},
	}
	if got := versions(files); !slices.Equal(got, []string{"0001_a", "0002_b", "0010_c"}) {
		t.Fatalf("versions %v", got)
	}
	mark := func(version string) string {
		return "\nINSERT INTO tank.schema_migrations (version) VALUES ('" + version + "');\n"
	}
	for _, c := range []struct {
		applied []string
		want    string
	}{
		{nil, "A;" + mark("0001_a") + "B;" + mark("0002_b") + "C;" + mark("0010_c")},
		{[]string{"0001_a"}, "B;" + mark("0002_b") + "C;" + mark("0010_c")},
		{[]string{"0010_c", "0001_a", "0002_b"}, ""},
	} {
		if got, err := pending(files, c.applied); err != nil || got != c.want {
			t.Errorf("%v gives %q %v", c.applied, got, err)
		}
	}
	if _, err := pending(files, []string{"0001_a", "0003_x"}); err == nil ||
		err.Error() != "The database has the migration 0003_x, which this binary does not know" {
		t.Errorf("error %v", err)
	}
}
