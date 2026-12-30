package tgformat

import "testing"

func TestAnAlertIsItsEscapedTextAndTheLinkOfItsSource(t *testing.T) {
	const text = "Aave lost <b>$48</b> million & paused.\n\nWithdraw now."
	const head = "Aave lost &lt;b&gt;$48&lt;/b&gt; million &amp; paused.\n\nWithdraw now."
	for url, want := range map[string]string{
		"https://a.test/?a=1&b=\"2": head + "\n\n" + `<a href="https://a.test/?a=1&amp;b=&quot;2">Source</a>`,
		"":                          head,
	} {
		if got := AlertHTML(text, url); got != want {
			t.Errorf("%q: %s", url, got)
		}
	}
}
