package compare

import "testing"

func TestScratchRefusesOtherDatabases(t *testing.T) {
	for given, want := range map[string]string{
		"":                                   "The administrator URL is not a PostgreSQL URL",
		"http://127.0.0.1/tank_test":         "The administrator URL is not a PostgreSQL URL",
		"postgresql://127.0.0.1:1/tank":      "The administrator URL must name a dedicated tank_test* database",
		"postgresql://127.0.0.1:1/tank_test": "The scratch PostgreSQL server cannot be reached",
	} {
		if _, _, err := Scratch(t.Context(), given); err == nil || err.Error() != want {
			t.Errorf("%q: %v", given, err)
		}
	}
}
