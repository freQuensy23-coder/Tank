package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/mount"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type variables map[string]string

func (v variables) Lookup(name string) (string, bool) {
	value, ok := v[name]
	return value, ok
}

func sandboxSettings(t *testing.T, changes variables) variables {
	t.Helper()
	data := t.TempDir()
	settings := variables{
		"TANK_DATA_DIR":                 data,
		"TANK_CONFIG_DIR":               filepath.Join(testkit.RepoRoot(t), "config"),
		"TANK_CODEX_AUTH_PATH":          filepath.Join(data, "codex", "auth.json"),
		"TANK_BUILD_SHA":                strings.Repeat("0", 40),
		"TANK_SANDBOX_IMAGE":            "tank-sandbox:test",
		"TANK_SANDBOX_NETWORK":          "sandbox-net",
		"TANK_AGENT_DB_PASSWORD":        "FAKE a/b",
		"TANK_REPLAY_AGENT_DB_PASSWORD": "FAKE replay",
	}
	maps.Copy(settings, changes)
	return settings
}

func build(t *testing.T, changes variables) (*Sandbox, error) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	settings, err := config.Load(sandboxSettings(t, changes), variables{}, log)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := config.Resolve(settings)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{Gen: gen, Clock: testkit.Clock(), Log: log})
}

func mustBuild(t *testing.T, changes variables) *Sandbox {
	t.Helper()
	s, err := build(t, changes)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConfigurationIsChecked(t *testing.T) {
	for want, changes := range map[string]variables{
		"TANK_SANDBOX_IMAGE is not set":                          {"TANK_SANDBOX_IMAGE": ""},
		"TANK_SANDBOX_NETWORK is not set":                        {"TANK_SANDBOX_NETWORK": ""},
		"TANK_SANDBOX_MEMORY_MIB must be positive":               {"TANK_SANDBOX_MEMORY_MIB": "0"},
		"TANK_SANDBOX_PIDS_LIMIT must not be negative":           {"TANK_SANDBOX_PIDS_LIMIT": "-1"},
		"TANK_SANDBOX_SHM_SIZE_MIB must not be negative":         {"TANK_SANDBOX_SHM_SIZE_MIB": "-1"},
		"TANK_SANDBOX_DOCKER_HOST is not a valid Docker address": {"TANK_SANDBOX_DOCKER_HOST": "nowhere"},
		"Tank sandbox read-only database URL is not configured":  {"TANK_AGENT_DB_PASSWORD": ""},
	} {
		if _, err := build(t, changes); err == nil || err.Error() != want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
}

func TestScriptsGetOnlyTheReadingRole(t *testing.T) {
	s := mustBuild(t, variables{"TANK_ETHERSCAN_API_KEY": "FAKE e", "OPENROUTER_API_KEY": "FAKE o", "TANK_DB_PASSWORD": "FAKE owner"})
	raw, found := strings.CutPrefix(s.env[0], "TANK_DB_URL=")
	parsed, err := url.Parse(raw)
	if err != nil || !found {
		t.Fatalf("got %v, %v", found, err)
	}
	password, _ := parsed.User.Password()
	if parsed.User.Username() != "tank_agent" || password != "FAKE a/b" || parsed.Host != "postgres:5432" || parsed.Path != "/tank" {
		t.Error("the address of production is wrong")
	}
	if parsed.RawQuery != "options=-c%20search_path%3Dtank%2Cpublic" {
		t.Errorf("got query %q", parsed.RawQuery)
	}
	if want := []string{"OPENROUTER_API_KEY=FAKE o", "TANK_JEV_PROVIDER=openrouter", "ETHERSCAN_API_KEY=FAKE e"}; !slices.Equal(s.env[1:], want) {
		t.Error("the service keys are wrong")
	}

	replay := mustBuild(t, variables{"TANK_ETHERSCAN_API_KEY": "FAKE e", "OPENROUTER_API_KEY": "FAKE o", "TANK_REPLAY": "true"})
	if len(replay.env) != 1 || !strings.HasPrefix(replay.env[0], "TANK_DB_URL=postgresql://tank_replay_agent:") || !strings.Contains(replay.env[0], "/tank_replay?") {
		t.Error("a replay gets more than its own database")
	}
}

func TestBuiltinTools(t *testing.T) {
	names := func(s *Sandbox) (names []string) {
		for _, tool := range s.Builtins() {
			names = append(names, tool.Schema.Name)
			if !json.Valid(tool.Schema.Parameters) || tool.Schema.Description == "" || tool.Run == nil {
				t.Errorf("%s is not complete", tool.Schema.Name)
			}
		}
		return names
	}
	want := strings.Fields("browser_navigate browser_screenshot browser_click browser_type browser_get_text browser_eval browser_close bash read write edit glob grep web_fetch")
	if got := names(mustBuild(t, nil)); !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if got := names(mustBuild(t, variables{"TANK_REPLAY": "true"})); !slices.Equal(got, want[:len(want)-1]) {
		t.Errorf("replay: got %v", got)
	}
}

func TestSpecFollowsTheSettings(t *testing.T) {
	data := t.TempDir()
	spec := func(changes variables, image string) string {
		t.Helper()
		merged := variables{"TANK_DATA_DIR": data}
		maps.Copy(merged, changes)
		_, spec, err := mustBuild(t, merged).shape("SES-1", image)
		if err != nil {
			t.Fatal(err)
		}
		return spec
	}
	base := spec(nil, "sha256:a")
	if base != spec(variables{"TANK_ETHERSCAN_API_KEY": "FAKE new", "TANK_AGENT_DB_PASSWORD": "FAKE rotated"}, "sha256:a") {
		t.Error("a new secret replaces the container")
	}
	for name, changed := range map[string]string{
		"image":   spec(nil, "sha256:b"),
		"network": spec(variables{"TANK_SANDBOX_NETWORK": "other"}, "sha256:a"),
		"memory":  spec(variables{"TANK_SANDBOX_MEMORY_MIB": "512"}, "sha256:a"),
		"cpus":    spec(variables{"TANK_SANDBOX_CPUS": "1"}, "sha256:a"),
		"pids":    spec(variables{"TANK_SANDBOX_PIDS_LIMIT": "10"}, "sha256:a"),
		"shm":     spec(variables{"TANK_SANDBOX_SHM_SIZE_MIB": "10"}, "sha256:a"),
		"volume":  spec(variables{"TANK_SANDBOX_VOLUME": "tank-data"}, "sha256:a"),
	} {
		if changed == base {
			t.Errorf("a changed %s keeps the spec", name)
		}
	}
}

func TestVolumeMountsAreSubfoldersOfTheSession(t *testing.T) {
	s := mustBuild(t, variables{"TANK_SANDBOX_VOLUME": "tank-data"})
	for _, m := range s.mounts("SES-1") {
		if m.Type != mount.TypeVolume || m.Source != "tank-data" || !strings.HasPrefix(m.VolumeOptions.Subpath, "agent-sessions/SES-1/") {
			t.Errorf("got %+v", m)
		}
		if writable := m.Target == WorkDir || m.Target == OutputsDir; writable == m.ReadOnly {
			t.Errorf("%s: read-only %v", m.Target, m.ReadOnly)
		}
	}
}

func TestSessionNames(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "../a", ".hidden", "a b", strings.Repeat("a", 129)} {
		if checkSession(name) == nil {
			t.Errorf("%q names a session", name)
		}
	}
	if err := checkSession("SES-01KBZ"); err != nil {
		t.Error(err)
	}
}

func TestSessionFolder(t *testing.T) {
	s := mustBuild(t, nil)
	f := s.folder("SES-1")
	for range 2 {
		if err := f.prepare(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.writeSheets(map[string]string{"../x": "y"}); err == nil {
		t.Error("a sheet left its folder")
	}
	stale := f.path(skillsPart, "tank-data", "old.md")
	if err := replaceFile(stale, []byte("old"), fileMode); err != nil {
		t.Fatal(err)
	}
	if err := f.writeSkills(s.gen); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an old skill file is left: %v", err)
	}
	shipped := filepath.Join("..", "..", "..", "config", "skills")
	if err := filepath.WalkDir(shipped, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(shipped, name)
		if err != nil {
			return err
		}
		if _, err := os.Stat(f.path(skillsPart, relative)); err != nil {
			t.Errorf("the session does not get %s: %v", relative, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.path(skillsPart, "tank-data", "references", "DATA_GUIDE.md")); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"registry.yaml", "sources.yaml", "exchange_addresses.yaml"} {
		want, err := s.gen.Bytes(name)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(f.path(skillsPart, "tank-data", "registry", name)); err != nil || string(got) != string(want) {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
	}
	if _, err := f.copyUploads([]contracts.Attachment{{Path: "/etc/passwd"}}); err == nil || err.Error() != "The attached file is unavailable" {
		t.Errorf("got %v", err)
	}
	if missing, err := f.copyUploads([]contracts.Attachment{{Path: "/workspace/uploads/1/a"}, {Path: "/other/uploads/1/a"}}); err != nil || missing != 1 {
		t.Errorf("got %d, %v", missing, err)
	}
	if err := f.remove(); err != nil {
		t.Fatal(err)
	}
	if err := f.remove(); err != nil {
		t.Errorf("a second removal: %v", err)
	}
}

func TestLinkInTheWorkspaceStopsNoFolder(t *testing.T) {
	s := mustBuild(t, nil)
	f := s.folder("SES-1")
	outside := t.TempDir()
	if err := os.MkdirAll(f.path(), folderMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, f.path(workspacePart)); err != nil {
		t.Fatal(err)
	}
	if err := f.prepare(); err == nil {
		t.Error("a folder behind a link was accepted")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("the link was followed: %v, %v", entries, err)
	}
}

func TestLockWaitsForItsOwnSessionOnly(t *testing.T) {
	s := mustBuild(t, nil)
	unlock, err := s.lock(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.lock(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	other()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 50 {
		if again, err := s.lock(ctx, "a"); err == nil {
			again()
			t.Fatal("the lock was given twice")
		}
	}
	unlock()
	if len(s.locks) != 0 {
		t.Errorf("%d locks are left", len(s.locks))
	}
}

func TestSinkCountsWhatItDrops(t *testing.T) {
	text := "aя€😀b"
	for limit := range len(text) + 1 {
		s := &sink{limit: limit}
		if _, err := io.WriteString(s, text); err != nil {
			t.Fatal(err)
		}
		if len(s.data) != limit || s.extra != countUnits([]byte(text)[limit:]) {
			t.Errorf("limit %d: kept %d, extra %d", limit, len(s.data), s.extra)
		}
	}
	if got := countUnits([]byte(text)); got != 6 {
		t.Errorf("got %d units", got)
	}
}

func TestFirstLineIsTheProcessGroup(t *testing.T) {
	for _, c := range []struct {
		parts     []string
		pid, rest string
	}{
		{[]string{"4", "2\nou", "t\n"}, "42", "out\n"},
		{[]string{"42\n"}, "42", ""},
		{[]string{"exec failed: too long"}, "", "exec failed: too long"},
		{[]string{"exec ", "failed\nmore"}, "", "exec failed\nmore"},
	} {
		var pid string
		rest := &sink{limit: 100}
		w := &firstLine{found: func(line string) { pid = line }, next: rest}
		for _, part := range c.parts {
			if n, err := io.WriteString(w, part); err != nil || n != len(part) {
				t.Fatal(n, err)
			}
		}
		if err := w.flush(); err != nil {
			t.Fatal(err)
		}
		if pid != c.pid || rest.text() != c.rest {
			t.Errorf("%q: got %q and %q", c.parts, pid, rest.text())
		}
	}
}

func TestErrorsAreShortened(t *testing.T) {
	long := strings.Repeat("a", 5000) + strings.Repeat("b", 2000) + strings.Repeat("c", 5000)
	if got, want := shorten(long), strings.Repeat("a", 5000)+"\n[2000 characters truncated]\n"+strings.Repeat("c", 5000); got != want {
		t.Errorf("got %d characters", len(got))
	}
	if got := shorten("short"); got != "short" {
		t.Error(got)
	}
}

func TestStartedCommandIsNeverRepeated(t *testing.T) {
	started, opened := 0, 0
	docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/c1/exec"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"e1"}`)
		case strings.HasSuffix(r.URL.Path, "/exec/e1/start"):
			started++
			_, _ = io.Copy(io.Discard, r.Body)
			connection, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.WriteString(connection, "HTTP/1.1 101 UPGRADED\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			_ = connection.Close()
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Api-Version", "1.47")
		default:
			if strings.Contains(r.URL.Path, "/images/") {
				opened++
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"No such exec instance"}`)
		}
	}))
	defer docker.Close()
	s := mustBuild(t, variables{"TANK_SANDBOX_DOCKER_HOST": "tcp://" + docker.Listener.Addr().String()})
	f := s.folder("SES-1")
	if err := f.prepare(); err != nil {
		t.Fatal(err)
	}
	box := &Box{sandbox: s, folder: f, session: "SES-1", id: "c1"}
	_, err := box.Exec(t.Context(), "echo once", 0)
	if err == nil || err.Error() != "The exit code of the sandbox command is unknown" || started != 1 || opened != 0 {
		t.Errorf("got %v after %d starts and %d new containers", err, started, opened)
	}
}

func TestBuiltinsRefuseAForeignBox(t *testing.T) {
	for _, tool := range mustBuild(t, nil).Builtins() {
		if _, _, err := tool.Run(t.Context(), nil, json.RawMessage("{}")); err == nil {
			t.Errorf("%s ran without a sandbox", tool.Schema.Name)
		}
	}
}
