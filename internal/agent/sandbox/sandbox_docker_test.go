//go:build docker

package sandbox_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestCommandOutput(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	if err := s.Ready(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	box := open(t, s, session(t), contracts.SessionFiles{})
	prints(t, box, "pwd; echo $HOME", "/workspace\n/home/user")
	prints(t, box, "echo out; echo err >&2", "out\n\nerr")
	prints(t, box, "echo err >&2", "\nerr")
	prints(t, box, "[[ a == a ]] && echo bash", "bash")
	prints(t, box, "printf 'a\\xffb'", "a\uFFFDb")
	if got := run(t, box, "echo partial; exit 7"); got.ExitCode != 7 || got.Output != "partial" || got.TimedOut {
		t.Errorf("got %+v", got)
	}
	says(t, s, box, "bash", map[string]any{"command": "echo partial; exit 7"}, "partial\n[exit 7]")
	says(t, s, box, "bash", map[string]any{"command": "true"}, "(completed with no output)")
	says(t, s, box, "bash", map[string]any{"command": "head -c 60000 /dev/zero | tr '\\0' x"},
		strings.Repeat("x", 50000)+"\n...(truncated, total 60000 chars)")
	says(t, s, box, "bash", map[string]any{"command": "head -c 40000000 /dev/zero | tr '\\0' x"},
		strings.Repeat("x", 50000)+"\n...(truncated, total 40000000 chars)")
	if got := run(t, box, ": "+strings.Repeat("x", 200000)); got.ExitCode == 0 {
		t.Errorf("a command over the kernel limit gave %+v", got)
	}
}

func TestTimeoutStopsTheWholeProcessGroup(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	const stubborn = `(trap '' TERM; while true; do sleep 0.2; done) & sleep 1000 & echo started; wait`
	got, err := box.Exec(testkit.Context(t), stubborn, 1500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if !got.TimedOut || got.ExitCode != 124 || got.Output != "started" {
		t.Errorf("got %+v", got)
	}
	noChildren(t, box)
	says(t, s, box, "bash", map[string]any{"command": "echo before; sleep 1000", "timeout": 1000}, "before\n[exit 124]")
	noChildren(t, box)
}

func noChildren(t testing.TB, box contracts.Box) {
	t.Helper()
	prints(t, box, `for p in /proc/[0-9]*; do read -r line < $p/comm && [ "$line" = sleep ] && tr '\0' ' ' < $p/cmdline; done 2>/dev/null; echo`, "sleep infinity")
}

func TestCancelledCallStopsTheCommand(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	ctx, cancel := context.WithCancel(testkit.Context(t))
	done := make(chan error, 1)
	go func() {
		_, err := box.Exec(ctx, "touch running; sleep 1000", 0)
		done <- err
	}()
	testkit.Eventually(t, time.Minute, func() bool {
		found, err := box.Exists(testkit.Context(t), "/workspace/running")
		return err == nil && found
	})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	noChildren(t, box)
}

func TestBackgroundWorkOutlivesItsCommand(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	start := clock.System{}.Mono()
	if got := run(t, box, "nohup sleep 1000 > /dev/null 2>&1 & echo $! > pid; echo ok"); got.Output != "ok" || got.TimedOut {
		t.Errorf("got %+v", got)
	}
	if got := run(t, box, "sleep 1001 & echo held"); got.Output != "held" || got.TimedOut {
		t.Errorf("got %+v", got)
	}
	if took := (clock.System{}).Mono() - start; took > 30*time.Second {
		t.Errorf("a background process held the call for %s", took)
	}
	prints(t, box, "kill -0 $(cat pid) && echo alive", "alive")
}

func TestReattachAfterARestart(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	first := base.start(t)
	id := session(t)
	box := open(t, first, id, contracts.SessionFiles{})
	if box.Replaced() || box.Spec() == "" {
		t.Fatalf("a new sandbox: replaced %v, spec %q", box.Replaced(), box.Spec())
	}
	run(t, box, "nohup sleep 1000 > /dev/null 2>&1 & echo $! > /tmp/pid; echo kept > note")
	before := containerOf(t, id)
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	second := base.start(t)
	again := open(t, second, id, contracts.SessionFiles{})
	if again.Replaced() || again.Spec() != box.Spec() || containerOf(t, id) != before {
		t.Errorf("the container was not reused")
	}
	prints(t, again, "kill -0 $(cat /tmp/pid) && cat note", "kept")

	if err := again.CloseBrowser(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	if state := docker(t, "inspect", "-f", "{{.State.Running}}", before); state != "false" {
		t.Errorf("the container runs after the turn: %s", state)
	}
	prints(t, again, "cat /tmp/pid > /dev/null && cat note", "kept")
	third := open(t, second, id, contracts.SessionFiles{})
	if third.Replaced() || containerOf(t, id) != before {
		t.Error("a stopped container was replaced")
	}
}

func TestChangedSettingsReplaceTheContainer(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	id := session(t)
	old := open(t, base.start(t), id, contracts.SessionFiles{})
	run(t, old, "echo kept > note; echo result > /mnt/session/outputs/r.txt; echo lost > /tmp/lost")
	before := containerOf(t, id)

	s := base.with(variables{"TANK_SANDBOX_MEMORY_MIB": "900"}).start(t)
	replaced := open(t, s, id, contracts.SessionFiles{})
	if !replaced.Replaced() || replaced.Spec() == old.Spec() || containerOf(t, id) == before {
		t.Fatal("the container was not replaced")
	}
	if crashed := open(t, s, id, contracts.SessionFiles{}); !crashed.Replaced() {
		t.Error("the notice was lost before the turn began")
	}
	prints(t, replaced, "cat note /mnt/session/outputs/r.txt; ls /tmp/lost 2>/dev/null || true", "kept\nresult")
	if next := open(t, s, id, contracts.SessionFiles{}); next.Replaced() {
		t.Error("the replacement is reported twice")
	}

	docker(t, "rm", "-f", containerOf(t, id))
	prints(t, replaced, "cat note", "kept")
	missing := open(t, s, id, contracts.SessionFiles{})
	if !missing.Replaced() {
		t.Error("a container lost during a turn is not reported to the next one")
	}
	if err := missing.CloseBrowser(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	if next := open(t, s, id, contracts.SessionFiles{}); next.Replaced() {
		t.Error("the end of a turn did not settle the notice")
	}
}

func TestCommandLostWithItsContainerIsNotRepeated(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	id := session(t)
	box := open(t, s, id, contracts.SessionFiles{})
	type outcome struct {
		result contracts.ExecResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := box.Exec(testkit.Context(t), "echo x >> count; sleep 20", time.Minute)
		done <- outcome{result, err}
	}()
	testkit.Eventually(t, time.Minute, func() bool {
		found, err := box.Exists(testkit.Context(t), "count")
		return err == nil && found
	})
	docker(t, "rm", "-f", containerOf(t, id))
	if got := <-done; got.err == nil && got.result.ExitCode == 0 {
		t.Errorf("a lost command succeeded: %+v", got.result)
	}
	prints(t, box, "cat count", "x")
}

func TestMemoryLimit(t *testing.T) {
	t.Parallel()
	s := newSetup(t, variables{"TANK_SANDBOX_MEMORY_MIB": "128"}).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	got := run(t, box, `python3 -c "x = bytearray(600 << 20); print(len(x))"`)
	if got.ExitCode != 137 || strings.Contains(got.Output, "629145600") {
		t.Errorf("got %+v", got)
	}
	prints(t, box, "echo still here", "still here")
}

func TestContainerIsConfined(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	id := session(t)
	box := open(t, s, id, contracts.SessionFiles{})
	prints(t, box, `grep -E 'CapEff|CapBnd|NoNewPrivs' /proc/self/status | tr -s '\t\n' ' '`, "CapEff: 0000000000000000 CapBnd: 0000000000000000 NoNewPrivs: 1")
	if got := run(t, box, "id -u"); got.Output == "0" {
		t.Error("the agent is root")
	}
	if got := run(t, box, "ls /var/run/docker.sock /run/docker.sock"); got.ExitCode == 0 {
		t.Error("the Docker socket is inside")
	}
	prints(t, box, "cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/memory.swap.max /sys/fs/cgroup/pids.max", "1073741824\n0\n4096")
	prints(t, box, "df -m /dev/shm | tail -1 | awk '{print $2}'", "512")

	prints(t, box, `echo "$ETHERSCAN_API_KEY"; case "$TANK_DB_URL" in *tank_agent:*) echo url;; esac`, etherscanFake+"\nurl")
	inspected := docker(t, "inspect", containerOf(t, id))
	for _, secret := range []string{agentSecret, etherscanFake, "TANK_DB_URL"} {
		if strings.Contains(inspected, secret) {
			t.Errorf("docker inspect shows %s", secret)
		}
	}
	prints(t, box, `tr '\0' '\n' < /proc/1/environ | grep -c -E 'TANK_DB_URL|ETHERSCAN' || true`, "0")
}

func TestFilesOfASession(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	s := base.start(t)
	id, ctx := session(t), testkit.Context(t)
	previous := filepath.Join(sandbox.Folder(base.data, "older"), "uploads", "17", "report.csv")
	if err := os.MkdirAll(filepath.Dir(previous), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(previous, []byte("a,b"), 0o600); err != nil {
		t.Fatal(err)
	}
	box := open(t, s, id, contracts.SessionFiles{
		Sheets: map[string]string{"uniswap:UNI": "# UNI\n", "ondo:ONDO": ""},
		Attachments: []contracts.Attachment{
			{Filename: "report.csv", Path: previous}, {Filename: "x", Path: "", Unavailable: true},
			{Filename: "gone", Path: filepath.Join(filepath.Dir(previous), "gone")},
		},
	})
	prints(t, box, "cat token-context/uniswap:UNI.md; stat -c %s token-context/ondo:ONDO.md; cat uploads/17/report.csv", "# UNI\n0\na,b")
	if got := sandbox.UploadPath("17", "report.csv"); got != "/workspace/uploads/17/report.csv" {
		t.Error(got)
	}
	prints(t, box, "head -2 /home/user/.skills/tank-data/SKILL.md | tail -1; ls /home/user/.skills/tank-data/references /home/user/.skills",
		"name: tank-data\n/home/user/.skills:\ntank-data\ntank-event-analyst\n\n/home/user/.skills/tank-data/references:\nDATA_GUIDE.md")
	prints(t, box, `python3 -c "
import yaml
registry = yaml.safe_load(open('`+sandbox.RegistryDir+`/registry.yaml'))
print(any(token['token_id'] == 'uniswap:UNI' for token in registry['tokens']))"`, "True")
	for _, target := range []string{"token-context/uniswap:UNI.md", "token-context/new.md", "uploads/x", "/home/user/.skills/x", "/mnt/session/images/x"} {
		if got := run(t, box, "echo changed > "+target); got.ExitCode == 0 {
			t.Errorf("the agent changed %s", target)
		}
	}
	if got := run(t, box, "rm -rf token-context uploads; mv token-context x"); got.ExitCode == 0 {
		t.Error("the agent moved a read-only folder")
	}

	content := []byte("\x00\xff binary\n")
	for _, name := range []string{"/workspace/market_truth/uniswap_UNI_1.json", "relative/deep/f", "/workspace/uploads/18/late.bin"} {
		if err := box.WriteFile(ctx, name, content, false); err != nil {
			t.Fatal(err)
		}
		if got, err := box.ReadFile(ctx, name, int64(len(content))); err != nil || string(got) != string(content) {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
		if found, err := box.Exists(ctx, name); err != nil || !found {
			t.Errorf("%s: %v, %v", name, found, err)
		}
		var large *sandbox.FileTooLarge
		if _, err := box.ReadFile(ctx, name, 3); !errors.As(err, &large) || fault.KindOf(err) != "FileTooLarge" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	prints(t, box, "stat -c %a relative/deep/f; ls -A relative/deep market_truth; wc -c < uploads/18/late.bin", "644\nmarket_truth:\nuniswap_UNI_1.json\n\nrelative/deep:\nf\n10")
	if err := box.WriteFile(ctx, "fixed", nil, true); err != nil {
		t.Fatal(err)
	}
	prints(t, box, "stat -c '%a %s' fixed", "444 0")
	big := []byte(strings.Repeat("0123456789abcdef", 1<<18))
	if err := box.WriteFile(ctx, "big", big, false); err != nil {
		t.Fatal(err)
	}
	if got, err := box.ReadFile(ctx, "big", 0); err != nil || string(got) != string(big) {
		t.Errorf("4 MiB came back as %d bytes, %v", len(got), err)
	}

	if found, err := box.Exists(ctx, "none"); err != nil || found {
		t.Errorf("got %v, %v", found, err)
	}
	for _, name := range []string{"none", "/workspace/uploads/none"} {
		if _, err := box.ReadFile(ctx, name, 10); !errors.Is(err, fs.ErrNotExist) || fault.KindOf(err) != "FileNotFoundError" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	run(t, box, "mkfifo pipe; mkdir folder")
	if _, err := box.ReadFile(ctx, "pipe", 10); fault.KindOf(err) != "OSError" {
		t.Errorf("got %v", err)
	}
	if _, err := box.ReadFile(ctx, "folder", 10); fault.KindOf(err) != "IsADirectoryError" {
		t.Errorf("got %v", err)
	}
	if err := box.WriteFile(ctx, "folder", content, false); fault.KindOf(err) != "IsADirectoryError" {
		t.Errorf("got %v", err)
	}
}

func TestLinksCannotReachTheHost(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	s := base.start(t)
	id, ctx := session(t), testkit.Context(t)
	secret := filepath.Join(base.data, "host-secret")
	if err := os.WriteFile(secret, []byte("host"), 0o644); err != nil {
		t.Fatal(err)
	}
	box := open(t, s, id, contracts.SessionFiles{})
	run(t, box, "ln -s "+secret+" out; ln -s "+base.data+" dir; ln -s /etc/hostname /mnt/session/outputs/name; ln -s ../../../../host-secret up")
	for _, name := range []string{"out", "dir/host-secret", "up", "/workspace/uploads/../../../../host-secret"} {
		if got, err := box.ReadFile(ctx, name, 100); err == nil {
			t.Errorf("%s: read %q from the host", name, got)
		}
	}
	_ = box.WriteFile(ctx, "out", []byte("changed"), false)
	_ = box.WriteFile(ctx, "dir/planted", []byte("changed"), false)
	if got, err := os.ReadFile(secret); err != nil || string(got) != "host" {
		t.Errorf("the host file became %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(base.data, "planted")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file was written on the host: %v", err)
	}
	if err := s.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(secret); err != nil || string(got) != "host" {
		t.Errorf("removing the session touched the host file: %q, %v", got, err)
	}
}

func TestSessionsAreSeparateAndRemoved(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	s, ctx := base.start(t), testkit.Context(t)
	kept, dropped, orphan := session(t), session(t), session(t)
	a, b := open(t, s, kept, contracts.SessionFiles{}), open(t, s, dropped, contracts.SessionFiles{})
	run(t, a, "echo a > mine")
	prints(t, b, "ls -A | grep -v -E 'token-context|uploads' || echo empty", "empty")
	run(t, b, "mkdir -p locked/in; touch locked/in/f; chmod 000 locked/in locked")
	if err := os.MkdirAll(filepath.Join(sandbox.Folder(base.data, orphan), "workspace"), 0o700); err != nil {
		t.Fatal(err)
	}
	other := newSetup(t, nil)
	foreign := session(t)
	open(t, other.start(t), foreign, contracts.SessionFiles{})

	var asked []string
	err := s.Sweep(ctx, func(_ context.Context, id string) (bool, error) {
		asked = append(asked, id)
		return id == kept, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 3 {
		t.Errorf("asked about %v", asked)
	}
	for _, id := range []string{dropped, orphan} {
		if _, err := os.Stat(sandbox.Folder(base.data, id)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: folder is left, %v", id, err)
		}
	}
	if left := docker(t, "ps", "-aq", "--filter", "label=org.tank.sandbox.session="+dropped); left != "" {
		t.Error("the container is left")
	}
	prints(t, a, "cat mine", "a")
	containerOf(t, foreign)

	broken := errors.New("no database")
	if err := s.Sweep(ctx, func(context.Context, string) (bool, error) { return false, broken }); !errors.Is(err, broken) {
		t.Errorf("got %v", err)
	}
	prints(t, a, "cat mine", "a")
	if err := s.Remove(ctx, dropped); err != nil {
		t.Errorf("a second removal: %v", err)
	}
	if _, err := s.Open(ctx, "../escape", contracts.SessionFiles{}); fault.KindOf(err) != "ValueError" {
		t.Errorf("got %v", err)
	}
}

func TestOpeningAtOnceGivesOneContainer(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	s := base.start(t)
	id := session(t)
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() {
			box, err := s.Open(testkit.Context(t), id, contracts.SessionFiles{})
			if err != nil {
				t.Error(err)
				return
			}
			if got, err := box.Exec(testkit.Context(t), "echo ok", 0); err != nil || got.Output != "ok" {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
	group.Wait()
	containerOf(t, id)
}

func TestSessionFoldersInAVolume(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	volume := uniqueName("vol")
	docker(t, "volume", "create", "-o", "type=none", "-o", "o=bind", "-o", "device="+base.data, volume)
	dockerLater(t, "volume", "rm", volume)
	s := base.with(variables{"TANK_SANDBOX_VOLUME": volume}).start(t)
	if err := s.Ready(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	id := session(t)
	box := open(t, s, id, contracts.SessionFiles{Sheets: map[string]string{"a:B": "sheet"}})
	run(t, box, "echo made > /mnt/session/outputs/r.txt; cp token-context/a:B.md copy")
	for name, want := range map[string]string{"outputs/r.txt": "made\n", "workspace/copy": "sheet"} {
		if got, err := os.ReadFile(filepath.Join(sandbox.Folder(base.data, id), name)); err != nil || string(got) != want {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	prints(t, box, "ls /workspace/.. | grep -c -E 'agent-sessions|codex' || true", "0")
}

func TestReadyNamesWhatIsMissing(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	for name, want := range map[string]string{
		"TANK_SANDBOX_IMAGE":       "The sandbox image is not available",
		"TANK_SANDBOX_NETWORK":     "The sandbox network is not available",
		"TANK_SANDBOX_VOLUME":      "The sandbox volume is not available",
		"TANK_SANDBOX_DOCKER_HOST": "Docker does not answer",
	} {
		value := testName + "-absent"
		if name == "TANK_SANDBOX_DOCKER_HOST" {
			value = "unix:///run/tankgo-agent-sandbox-absent.sock"
		}
		made, err := sandbox.New(sandbox.Deps{Gen: generation(t, base.with(variables{name: value}).settings()), Clock: clock.System{}})
		if err != nil {
			t.Fatal(err)
		}
		if err := made.Ready(testkit.Context(t)); err == nil || err.Error() != want {
			t.Errorf("%s: got %v", name, err)
		}
		_ = made.Close(t.Context())
	}
}
