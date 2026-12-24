//go:build integration

package sessionimport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheExporterWritesWhatTheImporterReads(t *testing.T) {
	w := converted(t)
	w.convert()
	_, conversation := recorded(t)
	sessions := []json.RawMessage{
		json.RawMessage(`{"id":"` + good + `","status":"idle","archived_at":null,"metadata":{}}`),
		json.RawMessage(`{"id":"` + gone + `","status":"idle","archived_at":"2026-12-01T00:00:00Z","metadata":{}}`),
		json.RawMessage(`{"id":"` + bad + `","status":"idle","archived_at":null,"metadata":{}}`),
	}
	server := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, asked *http.Request) {
		rows := sessions
		switch asked.URL.Path {
		case "/v1/sessions":
		case "/v1/sessions/" + good + "/events":
			rows = conversation
		default:
			http.Error(answer, "broken", http.StatusInternalServerError)
			return
		}
		start, _ := strconv.Atoi(asked.URL.Query().Get("page"))
		end := min(start+2, len(rows))
		page := map[string]any{"data": rows[start:end], "next_page": nil}
		if end < len(rows) {
			page["next_page"] = strconv.Itoa(end)
		}
		_ = json.NewEncoder(answer).Encode(page)
	}))
	t.Cleanup(server.Close)
	command := exec.CommandContext(testkit.Context(t), "python3", "../../../tools/openma_export/export.py", "--out", w.dir)
	command.Env = append(os.Environ(), "TANK_OPENMA_URL="+server.URL, "TANK_OPENMA_API_KEY=test")
	printed, err := command.CombinedOutput()
	if command.ProcessState == nil || command.ProcessState.ExitCode() != 1 || !strings.Contains(string(printed), "OpenMA answered 500") {
		t.Fatalf("%v %s", err, printed)
	}
	report, err := w.run(true)
	must(t, err)
	same(t, "imported", report.Imported, []Imported{{SessionID: good, Messages: 9, Inputs: 2, Responses: 3, Results: 3}})
	reasons := map[string]string{}
	for _, found := range report.Empty {
		reasons[found.SessionID] = found.Reason
	}
	same(t, "failed", reasons[bad], "the conversation could not be exported: OpenMA answered 500")
	same(t, "archived", reasons[gone], "the conversation is over in OpenMA: archived")
}
