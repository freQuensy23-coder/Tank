package record_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type goldenFns = map[string]func(golden.Case) (any, error)

func withArgs(fn func(args []any) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		for i := range args {
			args[i] = withDecimals(args[i])
		}
		return fn(args)
	}
}

func withDecimals(v any) any {
	switch x := v.(type) {
	case golden.Decimal:
		return pydec.MustParse(string(x))
	case []any:
		for i := range x {
			x[i] = withDecimals(x[i])
		}
	case map[string]any:
		for key := range x {
			x[key] = withDecimals(x[key])
		}
	}
	return v
}

func text(out []byte, err error) (any, error) {
	return string(out), err
}

func dumpsOf(style record.Style) func(golden.Case) (any, error) {
	return withArgs(func(args []any) (any, error) {
		v, err := record.DecodeOrdered([]byte(args[0].(string)))
		if err != nil {
			return nil, err
		}
		return text(record.Dumps(v, style))
	})
}

func lenient(style record.Style) record.Style {
	style.AllowNaN = true
	return style
}

func TestParity_json_loads(t *testing.T) {
	golden.Run(t, "testdata/golden/decode.jsonl.gz", goldenFns{
		"loads": withArgs(func(args []any) (any, error) {
			v, err := record.Decode(args[0].([]byte))
			if err != nil {
				return nil, err
			}
			return text(record.Dumps(v, lenient(record.SortedStyle)))
		}),
		"ordered_loads": withArgs(func(args []any) (any, error) {
			v, err := record.DecodeOrdered(args[0].([]byte))
			if err != nil {
				return nil, err
			}
			return text(record.Dumps(v, record.Style{ASCII: true, AllowNaN: true}))
		}),
	}, golden.CompareOptions{})
}

func TestParity_canonical_json(t *testing.T) {
	golden.Run(t, "testdata/golden/encode.jsonl.gz", goldenFns{
		"canonical_text": withArgs(func(args []any) (any, error) {
			v, err := record.Decode([]byte(args[0].(string)))
			if err != nil {
				return nil, err
			}
			return record.Canonical(v)
		}),
		"digest_text": withArgs(func(args []any) (any, error) {
			v, err := record.Decode([]byte(args[0].(string)))
			if err != nil {
				return nil, err
			}
			return record.SHA256(v)
		}),
		"sorted_text": dumpsOf(lenient(record.SortedStyle)),
		"file_text": withArgs(func(args []any) (any, error) {
			v, err := record.DecodeOrdered([]byte(args[0].(string)))
			if err != nil {
				return nil, err
			}
			return text(record.Dumps(v, lenient(record.FileStyle)))
		}),
		"lenient_text": withArgs(func(args []any) (any, error) {
			v, err := record.DecodeOrdered([]byte(args[0].(string)))
			if err != nil {
				return nil, err
			}
			indent, err := args[1].(json.Number).Int64()
			if err != nil {
				return nil, err
			}
			return text(record.Dumps(v, record.Style{
				Indent: int(indent), ASCII: args[2].(bool), Compact: args[3].(bool), AllowNaN: true,
			}))
		}),
		"canonical_value": withArgs(func(args []any) (any, error) { return record.Canonical(args[0]) }),
		"digest_value":    withArgs(func(args []any) (any, error) { return record.SHA256(args[0]) }),
		"fingerprint_text": withArgs(func(args []any) (any, error) {
			return text(record.Dumps(args[0], lenient(record.FingerprintStyle)))
		}),
		"fingerprint_value": withArgs(func(args []any) (any, error) {
			out, err := record.Dumps(args[0], lenient(record.FingerprintStyle))
			return record.SHA256Bytes(out), err
		}),
		"unsupported": withArgs(func(args []any) (any, error) {
			return text(record.Dumps(args[0], record.SortedStyle))
		}),
	}, golden.CompareOptions{})
}

func TestParity_values(t *testing.T) {
	golden.Run(t, "testdata/golden/values.jsonl.gz", goldenFns{
		"python_str":   withArgs(func(args []any) (any, error) { return record.PyStr(args[0]), nil }),
		"python_truth": withArgs(func(args []any) (any, error) { return record.Truthy(args[0]), nil }),
		"python_equal": withArgs(func(args []any) (any, error) { return record.Equal(args[0], args[1]), nil }),
	}, golden.CompareOptions{})
}

func TestObjectKeepsOrder(t *testing.T) {
	var o record.Object
	o = o.Set("b", 1).Set("a", 2).Set("b", 3)
	if out, err := record.Dumps(o, record.FileStyle); err != nil || string(out) != "{\n  \"b\": 3,\n  \"a\": 2\n}" {
		t.Fatal(string(out), err)
	}
	if out, err := record.Canonical(o); err != nil || out != `{"a":2,"b":3}` {
		t.Fatal(out, err)
	}
	if o[0].Key != "b" {
		t.Fatal("sorting for output reordered the object")
	}
	if v, ok := o.Get("a"); !ok || v != 2 {
		t.Fatal(v, ok)
	}
	if _, ok := o.Get("c"); ok {
		t.Fatal("absent key found")
	}
	if len(o.Record()) != 2 || o.Record()["b"] != 3 {
		t.Fatal(o.Record())
	}
	for key := range o.Items() {
		if key != "b" {
			t.Fatal(key)
		}
		break
	}
}

func TestPlainMapWithoutSortingIsRefused(t *testing.T) {
	for _, v := range []any{record.Record{}, []any{record.Record{"a": 1, "b": 2}}} {
		if _, err := record.Dumps(v, record.FileStyle); fault.KindOf(err) != "TypeError" {
			t.Fatal(err)
		}
	}
}

func TestDecodeRecordNeedsAnObject(t *testing.T) {
	r, err := record.DecodeRecord([]byte(`{"n":1,"f":1.0}`))
	if err != nil || r["n"] != json.Number("1") || r["f"] != 1.0 {
		t.Fatal(r, err)
	}
	for _, data := range []string{"[]", "null", "{"} {
		if _, err := record.DecodeRecord([]byte(data)); !fault.IsRefusal(err) {
			t.Fatal(data, err)
		}
	}
}

func TestInvalidTextIsNeverReplaced(t *testing.T) {
	for _, style := range []record.Style{record.CanonicalStyle, record.FingerprintStyle, record.SortedStyle} {
		_, err := record.Dumps([]any{"a\xffb"}, style)
		if fault.KindOf(err) != "UnicodeEncodeError" || !strings.Contains(err.Error(), `'\udcff' in position 3`) {
			t.Fatal(err)
		}
	}
}

func TestGoTypesBecomeDocumentValues(t *testing.T) {
	type label string
	name := "x"
	var none *string
	got, err := record.Canonical(record.Record{
		"a": []string{"p"}, "b": label("q"), "c": &name, "d": none, "e": uint16(3), "f": float32(0.5),
		"g": map[string]int{"z": 1}, "h": []record.Record{{"k": nil}}, "i": []any(nil), "j": record.Record(nil),
		"k": []label{"r"}, "l": json.Number("1e2"), "m": json.Number("007"), "n": int8(-1), "o": label("") == "",
	})
	want := `{"a":["p"],"b":"q","c":"x","d":null,"e":3,"f":0.5,"g":{"z":1},"h":[{"k":null}],"i":[],"j":{},` +
		`"k":["r"],"l":100.0,"m":7,"n":-1,"o":true}`
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	for _, v := range []any{struct{ A int }{}, func() {}, map[int]int{}, json.Number("x"), json.Number(""), json.Number("0x1p3")} {
		if _, err := record.Jsonable([]any{v}); err == nil {
			t.Errorf("%T accepted", v)
		}
	}
}

func TestJsonableConvertsDeeply(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
	got, err := record.Jsonable(record.Record{
		"d": pydec.MustParse("1.10"),
		"o": record.Object{{Key: "z", Value: at}, {Key: "a", Value: []any{pydec.MustParse("2")}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	o := got.(record.Record)["o"].(record.Object)
	if o[0].Value != "2026-01-02T03:04:05.000006Z" || o[1].Value.([]any)[0] != "2" || got.(record.Record)["d"] != "1.10" {
		t.Fatal(got)
	}
}

func TestCloneSharesNothing(t *testing.T) {
	source := record.Record{
		"m": record.Record{"x": []any{record.Record{"y": 1}}}, "o": record.Object{{Key: "k", Value: []any{1}}},
		"s": []string{"a"}, "r": []record.Record{{"q": 1}},
	}
	copied := record.CloneRecord(source)
	if !record.Equal(source, copied) {
		t.Fatal(copied)
	}
	copied["m"].(record.Record)["x"].([]any)[0].(record.Record)["y"] = 2
	copied["o"].(record.Object)[0].Value.([]any)[0] = 2
	copied["s"].([]string)[0] = "b"
	copied["r"].([]record.Record)[0]["q"] = 2
	if source["m"].(record.Record)["x"].([]any)[0].(record.Record)["y"] != 1 ||
		source["o"].(record.Object)[0].Value.([]any)[0] != 1 || source["s"].([]string)[0] != "a" ||
		source["r"].([]record.Record)[0]["q"] != 1 {
		t.Fatal(source)
	}
	if record.CloneRecord(nil) != nil || record.Clone(nil) != nil {
		t.Fatal("nil must stay nil")
	}
}

func TestAccessorsReadOnlyMatchingTypes(t *testing.T) {
	r, err := record.DecodeRecord([]byte(`{"s":"x","i":5,"f":5.0,"h":5.5,"b":false,"n":null,
		"big":123456789012345678901,"m":{"k":{"z":1}},"l":["a",1,"b"],"e":""}`))
	if err != nil {
		t.Fatal(err)
	}
	if record.Str(r, "s") != "x" || record.Str(r, "i") != "" || record.Str(r, "absent") != "" {
		t.Error("Str")
	}
	if p := record.StrPtr(r, "e"); p == nil || *p != "" || record.StrPtr(r, "n") != nil || record.StrPtr(r, "absent") != nil {
		t.Error("StrPtr")
	}
	for key, want := range map[string]bool{"i": true, "f": true, "h": false, "b": false, "n": false, "big": false, "s": false} {
		if v, ok := record.Int(r, key); ok != want || ok && v != 5 {
			t.Error("Int", key, v, ok)
		}
	}
	for key, want := range map[string]bool{"i": true, "h": true, "big": true, "b": false, "s": false, "absent": false} {
		if _, ok := record.Float(r, key); ok != want {
			t.Error("Float", key)
		}
	}
	if v, ok := record.Float(record.Record{"d": pydec.MustParse("0.1")}, "d"); !ok || v != 0.1 {
		t.Error("Float of a decimal", v, ok)
	}
	if v, ok := record.Bool(r, "b"); v || !ok {
		t.Error("Bool")
	}
	if _, ok := record.Bool(r, "n"); ok {
		t.Error("Bool of null")
	}
	if record.Map(r, "m") == nil || record.Map(r, "l") != nil || record.Map(record.Record{"o": record.Object{}}, "o") == nil {
		t.Error("Map")
	}
	if len(record.List(r, "l")) != 3 || record.List(r, "s") != nil || record.List(r, "m") != nil || record.List(r, "i") != nil {
		t.Error("List")
	}
	if !slices.Equal(record.Strings(r, "l"), []string{"a", "b"}) || len(record.Strings(record.Record{"l": []string{"q"}}, "l")) != 1 {
		t.Error("Strings")
	}
	if record.Path(r, "m", "k", "z") != json.Number("1") || record.Path(r, "m", "x", "z") != nil || record.Path(r, "s", "z") != nil {
		t.Error("Path")
	}
	if record.Path(record.Record{"o": record.Object{{Key: "a", Value: 1}}}, "o", "a") != 1 {
		t.Error("Path through an object")
	}
	if record.Str(nil, "x") != "" || record.Path(nil, "a", "b") != nil {
		t.Error("nil record")
	}
}

func TestEqualNeverPanics(t *testing.T) {
	values := []any{
		nil, record.Record{"a": []any{1}}, record.Object{{Key: "a", Value: []string{"1"}}}, []any{record.Record{}},
		func() {}, struct{ M map[string]any }{}, []byte("x"), pydec.MustParse("1"),
	}
	for _, a := range values {
		for _, b := range values {
			record.Equal(a, b)
		}
	}
	if !record.Equal(record.Record{"a": 1}, record.Object{{Key: "a", Value: 1.0}}) {
		t.Error("an object equals the map with the same fields")
	}
	if !record.Equal([]string{"a"}, []any{"a"}) || record.Equal([]any{}, nil) {
		t.Error("lists")
	}
}

func TestDecodeErrorsKeepTheirPosition(t *testing.T) {
	_, err := record.Decode([]byte("{\n \"é\": x}"))
	var located *fault.Error
	if !errors.As(err, &located) || located.Text != "Expecting value: line 2 column 7 (char 8)" {
		t.Fatal(err)
	}
}
