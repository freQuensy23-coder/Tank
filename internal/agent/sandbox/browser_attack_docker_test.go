//go:build docker

package sandbox_test

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
)

func TestBrowserRecovers(t *testing.T) {
	t.Parallel()
	s := newSetup(t, nil).start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	run(t, box, "echo '<title>x</title><p>page</p>' > p.html")
	const address = "file:///workspace/p.html"
	works := func(after string) {
		t.Helper()
		if text, _ := builtin(t, s, box, "browser_navigate", values{"url": address}); text != "Loaded "+address+" (HTTP 200)" {
			t.Errorf("after %s: %q", after, text)
		}
		says(t, s, box, "browser_get_text", values{}, "page")
	}
	works("the start")
	for _, expression := range []string{"NaN", "[Infinity]", "new Date(0)", "(() => { const a = {}; a.a = a; return a })()"} {
		text, _ := builtin(t, s, box, "browser_eval", values{"expression": expression})
		if !strings.HasPrefix(text, "Eval error: The result is not JSON: ") {
			t.Errorf("%s: %q", expression, text)
		}
	}
	says(t, s, box, "browser_eval", values{"expression": "document.title"}, `"x"`)
	if text, _ := builtin(t, s, box, "browser_navigate", values{"url": "chrome://crash"}); !strings.HasPrefix(text, "Navigate error: ") {
		t.Errorf("a crash gave %q", text)
	}
	works("a crashed page")
	run(t, box, "pkill -STOP -f '[t]ype=renderer'; (sleep 6; pkill -CONT -f '[t]ype=renderer') > /dev/null 2>&1 &")
	if text, _ := builtin(t, s, box, "browser_navigate", values{"url": "chrome://crash"}); !strings.HasPrefix(text, "Navigate error: ") {
		t.Errorf("a crash gave %q", text)
	}
	works("a crash that is announced late")
	run(t, box, "pkill -9 -f headless_shell")
	works("a killed browser")
	run(t, box, "pkill -9 -f '[b]rowser-worker'")
	works("a killed worker")
	says(t, s, box, "browser_eval", values{"expression": "window.close()"}, "null")
	works("a closed page")
	says(t, s, box, "browser_close", values{}, "Browser session closed.")
	works("the end of the browser")
}
