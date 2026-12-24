package eventsdb

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type documents struct{ err error }

func (d *documents) add(v any) any {
	value := reflect.ValueOf(v)
	if !value.IsValid() || (value.Kind() == reflect.Pointer || value.Kind() == reflect.Map) && value.IsNil() {
		return nil
	}
	var out bytes.Buffer
	if err := encode(&out, value); err != nil {
		if d.err == nil {
			d.err = err
		}
		return nil
	}
	return string(store.CleanJSON(out.Bytes()))
}

func encode(out *bytes.Buffer, v reflect.Value) error {
	if !v.IsValid() || (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) && v.IsNil() {
		out.WriteString("null")
		return nil
	}
	switch x := v.Interface().(type) {
	case time.Time, pydec.Dec, json.Number, record.Object:
		return dump(out, x)
	case record.Record:
		if x == nil {
			x = record.Record{}
		}
		return dump(out, x)
	case json.RawMessage:
		if x == nil {
			x = json.RawMessage("null")
		}
		return json.Compact(out, x)
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		return encode(out, v.Elem())
	}
	if own, ok := v.Interface().(json.Marshaler); ok {
		raw, err := own.MarshalJSON()
		out.Write(raw)
		return err
	}
	switch v.Kind() {
	case reflect.Struct:
		return encodeStruct(out, v)
	case reflect.Slice:
		return encodeSlice(out, v)
	case reflect.Map:
		return encodeMap(out, v)
	}
	return dump(out, v.Interface())
}

func dump(out *bytes.Buffer, v any) error {
	raw, err := record.Dumps(v, record.FingerprintStyle)
	out.Write(raw)
	return err
}

func encodeStruct(out *bytes.Buffer, v reflect.Value) error {
	out.WriteByte('{')
	first := true
	for i := range v.NumField() {
		field := v.Type().Field(i)
		if !field.IsExported() {
			continue
		}
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" || strings.Contains(options, "omitempty") && empty(v.Field(i)) {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if err := encodeField(out, name, v.Field(i), &first); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}

func empty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Slice, reflect.Map, reflect.String:
		return v.Len() == 0
	case reflect.Struct:
		return false
	}
	return v.IsZero()
}

func encodeField(out *bytes.Buffer, name string, v reflect.Value, first *bool) error {
	if !*first {
		out.WriteByte(',')
	}
	*first = false
	if err := dump(out, name); err != nil {
		return err
	}
	out.WriteByte(':')
	return encode(out, v)
}

func encodeSlice(out *bytes.Buffer, v reflect.Value) error {
	out.WriteByte('[')
	for i := range v.Len() {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := encode(out, v.Index(i)); err != nil {
			return err
		}
	}
	out.WriteByte(']')
	return nil
}

func encodeMap(out *bytes.Buffer, v reflect.Value) error {
	if v.Type().Key().Kind() != reflect.String {
		return dump(out, v.Interface())
	}
	keys := v.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	out.WriteByte('{')
	first := true
	for _, key := range keys {
		if err := encodeField(out, key.String(), v.MapIndex(key), &first); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}
