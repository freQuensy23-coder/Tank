//go:build integration

package sources

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestARecordedFeedWithItsImportedStateBringsOnlyWhatIsNew(t *testing.T) {
	w := newWorld(t)
	admin := testkit.Admin(t, w.env.Store)
	read := 0
	for at, f := range w.s.feeds() {
		name := fmt.Sprintf("%s_%d.gz", f.source.id, f.index)
		if _, err := os.Stat(filepath.Join("..", "sourceparse", "testdata", "bodies", name)); err != nil {
			continue
		}
		read++
		t.Run(name, func(t *testing.T) {
			_, err := admin.Exec(w.ctx(), `TRUNCATE tank.items CASCADE`)
			must(t, err)
			address, err := url.Parse(f.url)
			must(t, err)
			path := address.Path
			if path == "" {
				path = "/"
			}
			w.site.on(path, answer(body(t, name)))
			w.s.poll(w.ctx(), f)
			if row := w.feed(at); row.LastOkAt == nil {
				t.Fatal(*row.LastError)
			}
			before := w.items()
			if strings.Contains(before, " NEW") || strings.Contains(before, " DUPLICATE") {
				t.Fatal("the first read brings news")
			}
			stored := compact(t, w.feed(at).Cursor)
			w.restart()
			again := w.s.feeds()[at]
			w.s.poll(w.ctx(), again)
			same(t, w.items(), before)
			same(t, compact(t, w.feed(at).Cursor), stored)
			if before == "" {
				return
			}
			_, err = admin.Exec(w.ctx(), `DELETE FROM tank.items WHERE item_id = (
				SELECT item_id FROM tank.items ORDER BY external_id = (SELECT cursor->>'boundary' FROM tank.feeds
					WHERE source_id = $1 AND feed = $2) DESC NULLS LAST, item_id LIMIT 1)`, f.source.id, f.key)
			must(t, err)
			w.s.poll(w.ctx(), again)
			if after := w.items(); strings.Count(after, " NEW")+strings.Count(after, " DUPLICATE") != 1 ||
				strings.Count(after, " BASELINE") != strings.Count(before, " BASELINE")-1 {
				t.Errorf("before %s\nafter %s", before, after)
			}
		})
	}
	if read < 50 {
		t.Error("recorded feeds", read)
	}
}
