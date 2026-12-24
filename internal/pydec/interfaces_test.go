package pydec

import (
	"encoding/json"
	"testing"
)

func TestDecimalsAreTextInJSON(t *testing.T) {
	type quote struct {
		Entry *Dec `json:"entry"`
		Stop  *Dec `json:"stop"`
	}
	entry := MustParse("1.50")
	text, err := json.Marshal(quote{Entry: &entry})
	if err != nil || string(text) != `{"entry":"1.50","stop":null}` {
		t.Fatalf("%s %v", text, err)
	}
	var back quote
	if err := json.Unmarshal([]byte(`{"entry":"1.50","stop":0.10}`), &back); err != nil {
		t.Fatal(err)
	}
	if back.Entry.String() != "1.50" || back.Stop.String() != "0.10" {
		t.Fatalf("%s %s", back.Entry, back.Stop)
	}
	if err := json.Unmarshal([]byte(`{"entry":"x"}`), &back); err == nil {
		t.Fatal("a text that is no number was read")
	}
}

func TestDecimalsAreReadFromTheDatabase(t *testing.T) {
	var d Dec
	for _, source := range []any{"0.350", []byte("0.350")} {
		if err := d.Scan(source); err != nil || d.String() != "0.350" {
			t.Fatalf("%s %v", d, err)
		}
	}
	if err := d.Scan(int64(7)); err != nil || d.String() != "7" {
		t.Fatalf("%s %v", d, err)
	}
	if err := d.Scan(1.5); err == nil {
		t.Fatal("a float became a decimal")
	}
	if value, err := d.Value(); err != nil || value != "7" {
		t.Fatalf("%v %v", value, err)
	}
}
