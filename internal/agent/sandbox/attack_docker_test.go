//go:build docker

package sandbox_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const deepTree = `import os, sys
name, last = "d" * int(sys.argv[1]), None
while True:
    try:
        os.mkdir(name)
        os.chdir(name)
        above, last = last, os.open(".", os.O_RDONLY)
    except OSError:
        break
print("deep")
if sys.argv[2:]:
    os.fchmod(above, 0)
`

func TestHostileFoldersAreRemoved(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	s, ctx := base.start(t), testkit.Context(t)
	for name, script := range map[string]string{
		"deep":          "python3 /tmp/deep.py 100",
		"deep closed":   "python3 /tmp/deep.py 100 closed",
		"deeper closed": "python3 /tmp/deep.py 1 closed",
		"names":         `python3 -c "import os; [open(os.fsencode('/workspace/') + n, 'w').close() for n in (b'\xff\xfe', b'a\nb', b'-rf', b' ', b'x' * 255, '\u202e\U0001f600'.encode())]"`,
		"many":          `python3 -c "[open(f'/workspace/{n}', 'w').close() for n in range(50000)]"`,
		"closed":        "mkdir -p outputs/a/b; mkdir /mnt/session/outputs/x; touch /mnt/session/outputs/x/y; chmod 000 outputs/a/b outputs/a outputs /mnt/session/outputs/x /mnt/session/outputs /workspace",
		"sockets":       `mkfifo pipe; python3 -c "import socket; socket.socket(socket.AF_UNIX).bind('/workspace/s')"; ln -s / root; ln -s loop loop; ln -s ../../.. up`,
	} {
		id := session(t)
		box := open(t, s, id, contracts.SessionFiles{})
		if err := box.WriteFile(ctx, "/tmp/deep.py", []byte(deepTree), false); err != nil {
			t.Fatal(err)
		}
		if got := run(t, box, script); got.ExitCode != 0 {
			t.Fatalf("%s: %+v", name, got)
		}
		if err := s.Remove(ctx, id); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Lstat(sandbox.Folder(base.data, id)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the folder is left: %v", name, err)
			_ = exec.Command("chmod", "-R", "u+rwx", sandbox.Folder(base.data, id)).Run()
			_ = exec.Command("rm", "-rf", sandbox.Folder(base.data, id)).Run()
		}
	}
}

func TestForkBombEndsWithItsCommand(t *testing.T) {
	t.Parallel()
	s := newSetup(t, variables{"TANK_SANDBOX_PIDS_LIMIT": "300"}).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	got, err := box.Exec(testkit.Context(t), "bomb() { bomb | bomb & }; bomb; while true; do sleep 1; done", 5*time.Second)
	if err != nil || !got.TimedOut || got.ExitCode != 124 {
		t.Errorf("got %.300q, exit %d, %v", got.Output, got.ExitCode, err)
	}
	testkit.Eventually(t, 40*time.Second, func() bool {
		got, err := box.Exec(testkit.Context(t), "echo alive", 5*time.Second)
		return err == nil && got.Output == "alive"
	})
}

func TestAgentEndsItsOwnContainer(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	for _, command := range []string{"pkill sleep", "kill -TERM 1", "kill -9 -1", "kill -TERM 1; sleep 0.05", "kill -KILL 1; pkill -9 sleep"} {
		_, _ = box.Exec(testkit.Context(t), command, 10*time.Second)
		for n := range 5 {
			got, err := box.Exec(testkit.Context(t), "echo back", 10*time.Second)
			if n == 0 && err != nil && err.Error() == "The exit code of the sandbox command is unknown" {
				continue
			}
			if err != nil || got.Output != "back" {
				t.Errorf("%s: call %d after it: %+v, %v", command, n, got, err)
			}
		}
	}
}

func TestOddArguments(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	for _, name := range []string{"a\nb", "-n", " lead", "\u202e\U0001f600", strings.Repeat("я", 127), "$(id)", "'q'", "a\\b", "*"} {
		says(t, s, box, "write", values{"file_path": name, "content": "x\r\ny\U0001f600"}, name)
		says(t, s, box, "read", values{"file_path": name}, "x\r\ny\U0001f600")
		says(t, s, box, "edit", values{"file_path": name, "old_string": "x\r\n", "new_string": ""}, name)
		says(t, s, box, "read", values{"file_path": name}, "y\U0001f600")
	}
	broken := "Error: The sandbox file operation failed with exit code 255"
	for _, call := range []struct {
		tool string
		args values
		want string
	}{
		{"read", values{"file_path": "a\x00b"}, broken},
		{"write", values{"file_path": "a\x00b", "content": ""}, broken},
		{"read", values{"file_path": strings.Repeat("x/", 100000)}, broken},
		{"write", values{"file_path": strings.Repeat("x", 300), "content": ""}, "Error: [Errno 36] File name too long: "},
		{"write", values{"file_path": "/etc/passwd", "content": ""}, "Error: [Errno 13] Permission denied: "},
		{"write", values{"file_path": "/proc/1/mem", "content": "x"}, "Error: [Errno 2] No such file or directory: "},
		{"write", values{"file_path": "/dev/null", "content": "x"}, "Error: [Errno 22] Not a regular file: '/dev/null'"},
		{"read", values{"file_path": "/dev/zero"}, "Error: [Errno 22] Not a regular file: '/dev/zero'"},
		{"read", values{"file_path": "/etc/shadow"}, "Error: [Errno 13] Permission denied: '/etc/shadow'"},
		{"read", values{"file_path": "/proc/self/mem"}, "Error: [Errno 5] Input/output error"},
		{"bash", values{"command": "echo a\x00b"}, "\nexec /bin/sh: invalid argument\n[exit 255]"},
		{"grep", values{"pattern": strings.Repeat("x", 200000)}, "Error: grep exited with code 255\n\nexec /bin/sh: argument list too long"},
		{"glob", values{"pattern": strings.Repeat("x", 200000)}, "Error: glob exited with code 255\n\nexec /bin/sh: argument list too long"},
	} {
		if text, _ := builtin(t, s, box, call.tool, call.args); !strings.HasPrefix(text, call.want) {
			t.Errorf("%s %.60q: got %.200q", call.tool, call.args, text)
		}
	}
	prints(t, box, "echo ok", "ok")
}

func TestRunawayOutputAndHugeFiles(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	text, _ := builtin(t, s, box, "bash", values{"command": "yes & yes >&2", "timeout": 3000})
	if len(text) > 51000 || !strings.HasPrefix(text, "y\ny\n") || !strings.HasSuffix(text, " chars)") {
		t.Errorf("%d characters, %.100q", len(text), text)
	}
	noChildren(t, box)
	run(t, box, `python3 -c "
with open('wide', 'w') as f:
    for _ in range(25):
        f.write('\U0001f600\u044fa\n' * (1 << 17))"; printf 'one\ntwo\n' > huge; truncate -s 2G huge`)
	wide := 25 * (1 << 17)
	says(t, s, box, "read", values{"file_path": "wide"},
		strings.Repeat("\U0001f600яa\n", 10000)+"\n...(truncated, total "+strconv.Itoa(5*wide)+" chars)")
	says(t, s, box, "read", values{"file_path": "wide", "offset": wide, "limit": 1},
		strconv.Itoa(wide)+"\t\U0001f600яa\n...(file has "+strconv.Itoa(wide+1)+" total lines)")
	says(t, s, box, "read", values{"file_path": "wide", "limit": 0}, "\n...(file has "+strconv.Itoa(wide+1)+" total lines)")
	says(t, s, box, "read", values{"file_path": "huge"},
		"one\ntwo\n"+strings.Repeat("\x00", 49992)+"\n...(truncated, total 2147483648 chars)")
	says(t, s, box, "read", values{"file_path": "huge", "limit": 2}, "1\tone\n2\ttwo\n...(file has 3 total lines)")
	says(t, s, box, "edit", values{"file_path": "huge", "old_string": "a", "new_string": "b"},
		"Error: The sandbox file operation failed with exit code 137")
	prints(t, box, "echo ok", "ok")
}

func TestBrowserAfterItsContainerIsLost(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	s := base.start(t)
	id := session(t)
	box := open(t, s, id, contracts.SessionFiles{})
	run(t, box, "echo '<title>x</title><p>page</p>' > p.html")
	page := values{"url": "file:///workspace/p.html"}
	for _, lose := range []string{"none", "kill", "rm -f"} {
		if lose != "none" {
			docker(t, append(strings.Fields(lose), containerOf(t, id))...)
		}
		says(t, s, box, "browser_navigate", page, "Loaded file:///workspace/p.html (HTTP 200)")
		says(t, s, box, "browser_get_text", values{}, "page")
		run(t, box, "ls -la .tank-browser/*/profile/Singleton* >&2")
	}
	docker(t, "rm", "-f", containerOf(t, id))
	next := open(t, s, id, contracts.SessionFiles{})
	says(t, s, next, "browser_navigate", page, "Loaded file:///workspace/p.html (HTTP 200)")
}

func TestSweepLeavesTheSandboxesOfARunningReplayOrDoctor(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	serve, ctx := base.start(t), testkit.Context(t)
	replay := base.with(variables{"TANK_REPLAY": "true", "TANK_REPLAY_AGENT_DB_PASSWORD": replaySecret}).start(t)
	id, own := session(t), session(t)
	box := open(t, replay, id, contracts.SessionFiles{})
	run(t, box, "echo kept > note")
	open(t, serve, own, contracts.SessionFiles{})
	nobody := func(context.Context, string) (bool, error) { return false, nil }
	if err := serve.Sweep(ctx, nobody); err != nil {
		t.Fatal(err)
	}
	prints(t, box, "cat note", "kept")
	if _, err := os.Stat(sandbox.Folder(base.data, own)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the service left its own folder: %v", err)
	}
	if err := replay.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := serve.Sweep(ctx, nobody); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sandbox.Folder(base.data, id)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder of an ended replay is left: %v", err)
	}
	if left := docker(t, "ps", "-aq", "--filter", "label=org.tank.sandbox.session="+id); left != "" {
		t.Error("the container of an ended replay is left")
	}
}
