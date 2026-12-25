package tgformat

import "testing"

func TestTheShortCardLinksOnlyTheSourceOfItsLastLine(t *testing.T) {
	const text = "MAJOR · World (WLD) · media\na.test said <b>so</b>\nWhy it matters: supply & demand\n" +
		"Not confirmed: the amount\na.test · 14:30 UTC · deep report in about 30 minutes"
	head := "<b>MAJOR · World (WLD) · media</b>\na.test said &lt;b&gt;so&lt;/b&gt;\n" +
		"<b>Why it matters:</b> supply &amp; demand\n<b>Not confirmed:</b> the amount\n"
	for name, want := range map[string]string{
		"https://a.test/?a=1&b=\"2": head + `<a href="https://a.test/?a=1&amp;b=&quot;2">a.test</a>` +
			" · 14:30 UTC · deep report in about 30 minutes",
		"": head + "a.test · 14:30 UTC · deep report in about 30 minutes",
	} {
		if got := ShortCardHTML(text, "a.test", name); got != want {
			t.Fatalf("%q: %s", name, got)
		}
	}
}
