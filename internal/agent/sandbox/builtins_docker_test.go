//go:build docker

package sandbox_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/agent/sandbox"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type values = map[string]any

func TestFileTools(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	s := base.start(t)
	id := session(t)
	box := open(t, s, id, contracts.SessionFiles{})
	tool := func(name string, args values, want string) {
		t.Helper()
		says(t, s, box, name, args, want)
	}
	tool("write", values{"file_path": "/workspace/a/b.txt", "content": "one\ntwo\nthree"}, "/workspace/a/b.txt")
	tool("read", values{"file_path": "/workspace/a/b.txt"}, "one\ntwo\nthree")
	tool("read", values{"file_path": "a/b.txt", "offset": 2, "limit": 1}, "2\ttwo\n...(file has 3 total lines)")
	tool("read", values{"file_path": "a/b.txt", "offset": 2, "limit": nil}, "2\ttwo\n3\tthree")
	tool("read", values{"file_path": "a/b.txt", "limit": 9}, "1\tone\n2\ttwo\n3\tthree")
	tool("read", values{"file_path": "none"}, "Error: [Errno 2] No such file or directory: '/workspace/none'")
	tool("read", values{"file_path": "a"}, "Error: [Errno 21] Is a directory: '/workspace/a'")
	tool("read", values{}, "Error: Invalid arguments: file_path is required")
	tool("write", values{"file_path": "empty", "content": ""}, "empty")
	tool("read", values{"file_path": "empty"}, "(completed with no output)")

	tool("edit", values{"file_path": "a/b.txt", "old_string": "zero", "new_string": "x"}, "Error: old_string not found in file")
	tool("edit", values{"file_path": "a/b.txt", "old_string": "t", "new_string": "$&"},
		"Error: old_string appears 2 times in file. Provide more surrounding context to make it unique, or pass replace_all=true.")
	tool("edit", values{"file_path": "a/b.txt", "old_string": "one", "new_string": "$&"}, "a/b.txt")
	tool("edit", values{"file_path": "a/b.txt", "old_string": "t", "new_string": "T", "replace_all": true}, "a/b.txt")
	tool("read", values{"file_path": "a/b.txt"}, "$&\nTwo\nThree")
	run(t, box, `printf '#!/bin/sh\necho old\xff' > run.sh; chmod 755 run.sh`)
	tool("edit", values{"file_path": "run.sh", "old_string": "old", "new_string": "новый"}, "run.sh")
	prints(t, box, `stat -c %a run.sh; tail -c 1 run.sh | od -An -tx1`, "755\n ff")

	run(t, box, "head -c 20000000 /dev/zero | tr '\\0' z > big; seq 1 300000 > lines")
	tool("read", values{"file_path": "big"}, strings.Repeat("z", 50000)+"\n...(truncated, total 20000000 chars)")
	tool("read", values{"file_path": "lines", "offset": 299999}, "299999\t299999\n300000\t300000\n300001\t")

	for _, file := range []string{"logo.png", "paper.PDF"} {
		content := []byte("\x89PNG " + file)
		if err := box.WriteFile(testkit.Context(t), file, content, false); err != nil {
			t.Fatal(err)
		}
		text, images := builtin(t, s, box, "read", values{"file_path": file})
		if text != "" || len(images) != 1 || filepath.Dir(images[0].Path) != sandbox.ImagesDir {
			t.Fatalf("got %q, %v", text, images)
		}
		run(t, box, "rm "+file)
		if got, err := box.ReadFile(testkit.Context(t), images[0].Path, 1000); err != nil || !bytes.Equal(got, content) {
			t.Errorf("the picture came back as %q, %v", got, err)
		}
		prints(t, box, "test -r "+images[0].Path+" && echo readable", "readable")
	}
	tool("read", values{"file_path": "none.png"}, "Error reading file (exit=1): [Errno 2] No such file or directory: '/workspace/none.png'")
	run(t, box, "touch empty.jpg")
	tool("read", values{"file_path": "empty.jpg"}, "Error: file is empty or unreadable")
}

func TestSearchTools(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	run(t, box, `mkdir -p src/deep "with space"; echo 'alpha beta' > src/one.py; printf 'Alpha\nx\nalpha alpha\ny\n' > src/deep/two.py; echo gamma > "with space/three.md"
touch -d '2020-01-01' src/one.py; touch -d '2021-01-01' src/deep/two.py`)
	tool := func(name string, args values, want string) {
		t.Helper()
		says(t, s, box, name, args, want)
	}
	tool("glob", values{"pattern": "src/**/*.py"}, "Found 2 files\nsrc/deep/two.py\nsrc/one.py")
	tool("glob", values{"pattern": "*.md", "path": "/workspace/with space"}, "Found 1 file\nthree.md")
	tool("glob", values{"pattern": "*.rs"}, "No files matched the pattern")
	tool("glob", values{"pattern": "*", "path": "/none"}, "Error: glob exited with code 1\n")
	tool("grep", values{"pattern": "gam+a"}, "Found 1 file\n/workspace/with space/three.md")
	tool("grep", values{"pattern": "alpha", "path": "src/deep", "output_mode": "content"}, "src/deep/two.py:3:alpha alpha")
	tool("grep", values{"pattern": "alpha", "path": "src/deep/two.py", "output_mode": "content", "-i": true, "-n": false}, "Alpha\nalpha alpha")
	tool("grep", values{"pattern": "alpha", "path": "src/deep/two.py", "output_mode": "content", "-C": 1}, "2-x\n3:alpha alpha\n4-y")
	tool("grep", values{"pattern": "x.alpha", "path": "src/deep/two.py", "output_mode": "content", "multiline": true, "-n": false}, "x\nalpha alpha")
	tool("grep", values{"pattern": "alpha", "path": "src/deep/two.py", "output_mode": "count", "-i": true}, "src/deep/two.py:2\n\nFound 2 total occurrences across 1 file.")
	tool("grep", values{"pattern": "alpha", "glob": "*.md"}, "No matches found")
	tool("grep", values{"pattern": "beta", "type": "py"}, "Found 1 file\n/workspace/src/one.py")
	tool("grep", values{"pattern": "-n"}, "No matches found")
	run(t, box, "seq 1 1000 > numbers")
	if text, _ := builtin(t, s, box, "grep", values{"pattern": "[0-9]", "path": "numbers", "output_mode": "content"}); strings.Count(text, "\n") != 249 {
		t.Errorf("got %d lines", strings.Count(text, "\n")+1)
	}
	if text, _ := builtin(t, s, box, "grep", values{"pattern": "[0-9]", "path": "numbers", "output_mode": "content", "head_limit": 0}); strings.Count(text, "\n") != 999 {
		t.Errorf("got %d lines", strings.Count(text, "\n")+1)
	}
	if text, _ := builtin(t, s, box, "grep", values{"pattern": "("}); !strings.HasPrefix(text, "Error: grep exited with code 2\n") || !strings.Contains(text, "unclosed group") {
		t.Errorf("got %q", text)
	}
}

const siteScript = `
import http.server, time
PAGE = b"""<html><head><title>Local page</title><script>var x = 'hidden'</script></head><body><nav>menu</nav>
<h1>Local page</h1><p>Hello <a href="/other">other</a></p><input id="field"><p id="out"></p>
<button onclick="document.querySelector('#out').textContent=document.querySelector('#field').value">Apply</button>
<form action="/sent"><input id="query" name="q"></form></body></html>"""
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        path = self.path.split("?")[0]
        if path == "/slow":
            time.sleep(60)
        moves = {"/moved": "/page", "/loop": "/loop", "/file": "file:///etc/passwd"}
        if path in moves:
            self.send_response(302)
            self.send_header("Location", moves[path])
            self.end_headers()
            return
        kinds = {"/json": ("application/json", b'{"a": 1}'), "/plain": ("text/plain; charset=windows-1251", "\u0442\u0435\u043a\u0441\u0442".encode("cp1251")),
                 "/agent": ("text/plain", (self.headers["User-Agent"] + "|" + self.headers["Accept"]).encode())}
        kind, body = kinds.get(path, ("text/html; charset=utf-8", PAGE))
        self.send_response(404 if path == "/missing" else 200)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *args):
        pass
print("ready", flush=True)
http.server.ThreadingHTTPServer(("0.0.0.0", 8000), Handler).serve_forever()
`

func site(t testing.TB, network string) string {
	t.Helper()
	name := uniqueName("site")
	dockerLater(t, "rm", "-f", name)
	docker(t, "run", "-d", "--init", "--name", name, "--network", network, "--network-alias", "site", testImage(), "python3", "-c", siteScript)
	return "http://site:8000"
}

func TestWebFetch(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	address := site(t, base.network)
	s := base.start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	run(t, box, "curl -s --retry 30 --retry-connrefused --retry-delay 1 "+address+"/page")
	const note = "[NOTE: markdown extraction unavailable for this URL — returning raw response. Look for the actual content between HTML tags.]\n\n"
	for path, want := range map[string]string{
		"/moved":    "# Local page\n\nHello [other](/other)",
		"/json":     note + `{"a": 1}`,
		"/plain":    "текст",
		"/loop":     "Error: Too many redirects (max 10)",
		"/file":     `Error: URL protocol "file:" is not allowed (only http/https)`,
		"/agent":    "OMA-Agent/1.0 (+web_fetch)|text/html, application/xhtml+xml, application/xml;q=0.9, */*;q=0.8",
		"/slow":     "Error: Request timed out after 20000ms",
		"/a'b;$(x)": "# Local page\n\nHello [other](/other)",
	} {
		says(t, s, box, "web_fetch", values{"url": address + path}, want)
	}
	says(t, s, box, "web_fetch", values{"url": address + "/page", "max_length": 5}, "# Loc\n\n…[truncated to 5 chars]")
	says(t, s, box, "web_fetch", values{"url": address + "/missing", "max_length": 6}, "[NOTE:\n\n…[truncated to 6 chars]")
	says(t, s, box, "web_fetch", values{"url": " " + address + "/a b/100% "}, "# Local page\n\nHello [other](/other)")
	says(t, s, box, "web_fetch", values{"url": "ftp://site/x"}, `Error: URL protocol "ftp:" is not allowed (only http/https)`)
	says(t, s, box, "web_fetch", values{"url": "no address"}, "Error: Invalid URL")
	if text, _ := builtin(t, s, box, "web_fetch", values{"url": "http://absent.invalid/"}); !strings.HasPrefix(text, "Error: curl: (6) Could not resolve host") {
		t.Errorf("got %q", text)
	}
}

func TestBrowser(t *testing.T) {
	t.Parallel()
	base := newSetup(t, nil)
	address := site(t, base.network)
	s := base.start(t)
	id := session(t)
	box := open(t, s, id, contracts.SessionFiles{})
	run(t, box, "curl -s --retry 30 --retry-connrefused --retry-delay 1 "+address+"/page")
	tool := func(name string, args values, want string) {
		t.Helper()
		says(t, s, box, name, args, want)
	}
	tool("browser_close", values{}, "No browser session to close.")
	tool("browser_navigate", values{"url": address + "/moved"}, "Loaded "+address+"/page (HTTP 200)")
	tool("browser_type", values{"selector": "#field", "text": "привет 'x'"}, "Typed 10 chars into: #field")
	tool("browser_click", values{"selector": "button"}, "Clicked: button")
	tool("browser_get_text", values{"selector": "#out"}, "привет 'x'")
	tool("browser_get_text", values{"max_chars": 5}, "menu\n\n\n...[truncated; 42 more chars]")
	tool("browser_eval", values{"expression": "({n: 1, f: 1.5, list: [], t: 'я', none: null})"},
		"{\n  \"n\": 1,\n  \"f\": 1.5,\n  \"list\": [],\n  \"t\": \"я\",\n  \"none\": null\n}")
	tool("browser_eval", values{"expression": "undefined"}, "null")
	tool("browser_eval", values{"expression": "localStorage.setItem('kept', 'yes')"}, "null")
	if text, _ := builtin(t, s, box, "browser_eval", values{"expression": "nothing.here"}); !strings.HasPrefix(text, "Eval error: ") || !strings.Contains(text, "nothing is not defined") {
		t.Errorf("got %q", text)
	}
	if text, _ := builtin(t, s, box, "browser_navigate", values{"url": "http://absent.invalid/"}); !strings.HasPrefix(text, "Navigate error: ") {
		t.Errorf("got %q", text)
	}
	tool("browser_navigate", values{"url": address + "/page"}, "Loaded "+address+"/page (HTTP 200)")
	tool("browser_type", values{"selector": "#query", "text": "q", "submit": true}, "Typed 1 chars into: #query (submitted)")
	tool("browser_get_text", values{"selector": "h1"}, "Local page")

	text, images := builtin(t, s, box, "browser_screenshot", values{"full_page": true})
	if text != "" || len(images) != 1 {
		t.Fatalf("got %q, %v", text, images)
	}
	if picture, err := box.ReadFile(testkit.Context(t), images[0].Path, 0); err != nil || !bytes.HasPrefix(picture, []byte("\x89PNG\r\n\x1a\n")) {
		t.Errorf("the screenshot has %d bytes, %v", len(picture), err)
	}

	restarted := base.start(t)
	box = open(t, restarted, id, contracts.SessionFiles{})
	s = restarted
	tool("browser_eval", values{"expression": "location.pathname + location.search"}, `"/sent?q=q"`)
	if err := box.CloseBrowser(testkit.Context(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(sandbox.Folder(base.data, id), "workspace", ".tank-browser")); err != nil {
		t.Error(err)
	}
	box = open(t, s, id, contracts.SessionFiles{})
	tool("browser_navigate", values{"url": address + "/page"}, "Loaded "+address+"/page (HTTP 200)")
	tool("browser_eval", values{"expression": "localStorage.getItem('kept')"}, `"yes"`)
	prints(t, box, `for p in /proc/[0-9]*; do grep -qzx -e --serve $p/cmdline && grep -cz TANK_DB_URL $p/environ; done 2>/dev/null; echo end`, "0\nend")
	tool("browser_close", values{}, "Browser session closed.")
	tool("browser_close", values{}, "No browser session to close.")
}
