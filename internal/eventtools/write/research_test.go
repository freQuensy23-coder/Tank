package write

import (
	"strings"
	"testing"
)

func TestOnlyTheUnfinishedSentenceIsLeftOut(t *testing.T) {
	whole := strings.Repeat("The report says a lot. ", 4)
	for _, c := range []struct{ text, want string }{
		{"Revenue in 2025 was $120. The unlock is on 5 May 2026. That makes the yearly cos", "Revenue in 2025 was $120. The unlock is on 5 May 2026."},
		{"The ratio rose to 3.0. The price is $4.2", "The ratio rose to 3.0."},
		{"The ratio rose to 3.0. The price is $4.", "The ratio rose to 3.0."},
		{"The first answer is long enough.\n2. The second", "The first answer is long enough."},
	} {
		if got := finished(whole + c.text); got != whole+c.want {
			t.Errorf("%q gives %q", c.text, got)
		}
	}
	if got := finished("no sentence ends in this tex"); got != "no sentence ends in this tex…" {
		t.Error(got)
	}
}
