package store

import (
	"bytes"
	"encoding"
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func marshalJSON(v any) ([]byte, error) {
	var out bytes.Buffer
	err := encodeValue(&out, reflect.ValueOf(v))
	return out.Bytes(), err
}

func marshalJSONB(v any) ([]byte, error) {
	raw, err := marshalJSON(v)
	return CleanJSON(raw), err
}

func encodeValue(out *bytes.Buffer, v reflect.Value) error {
	if absent(v) {
		out.WriteString("null")
		return nil
	}
	switch x := v.Interface().(type) {
	case record.Record, record.Object, time.Time, pydec.Dec, json.Number:
		return dump(out, x)
	case json.RawMessage:
		if !json.Valid(x) {
			return fault.Value("A stored document holds invalid JSON")
		}
		out.Write(x)
		return nil
	}
	if v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		return encodeValue(out, v.Elem())
	}
	switch v.Interface().(type) {
	case json.Marshaler, encoding.TextMarshaler:
		return standard(out, v)
	}
	switch v.Kind() {
	case reflect.Struct:
		out.WriteByte('{')
		err := encodeFields(out, v, new(bool))
		out.WriteByte('}')
		return err
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return standard(out, v)
		}
		return encodeList(out, v)
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return standard(out, v)
		}
		return encodeMap(out, v)
	case reflect.String, reflect.Float64:
		return dump(out, v.Interface())
	}
	return standard(out, v)
}

func absent(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice:
		return v.IsNil()
	}
	return false
}

func dump(out *bytes.Buffer, v any) error {
	raw, err := record.Dumps(v, record.FingerprintStyle)
	out.Write(raw)
	return err
}

func standard(out *bytes.Buffer, v reflect.Value) error {
	raw, err := json.Marshal(v.Interface())
	out.Write(raw)
	return err
}

func encodeFields(out *bytes.Buffer, v reflect.Value, begun *bool) error {
	for i := range v.NumField() {
		field, value := v.Type().Field(i), v.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if field.Anonymous && name == "" && field.Type.Kind() == reflect.Struct {
			if err := encodeFields(out, value, begun); err != nil {
				return err
			}
			continue
		}
		if !field.IsExported() || name == "-" || strings.Contains(options, "omitempty") && empty(value) {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if err := encodeField(out, name, value, begun); err != nil {
			return err
		}
	}
	return nil
}

func empty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array, reflect.String:
		return v.Len() == 0
	case reflect.Struct:
		return false
	}
	return v.IsZero()
}

func encodeField(out *bytes.Buffer, name string, v reflect.Value, begun *bool) error {
	if *begun {
		out.WriteByte(',')
	}
	*begun = true
	if err := dump(out, name); err != nil {
		return err
	}
	out.WriteByte(':')
	return encodeValue(out, v)
}

func encodeList(out *bytes.Buffer, v reflect.Value) error {
	out.WriteByte('[')
	for i := range v.Len() {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := encodeValue(out, v.Index(i)); err != nil {
			return err
		}
	}
	out.WriteByte(']')
	return nil
}

func encodeMap(out *bytes.Buffer, v reflect.Value) error {
	keys := v.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
	out.WriteByte('{')
	begun := false
	for _, key := range keys {
		if err := encodeField(out, key.String(), v.MapIndex(key), &begun); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}

func unmarshalJSON(data []byte, v any) error {
	switch target := v.(type) {
	case *record.Record:
		return decodeInto(data, target)
	case *any:
		value, err := record.Decode(data)
		*target = value
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(v); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fault.Value("Stored JSON has data after its value")
	}
	return settle(reflect.ValueOf(v).Elem())
}

func decodeInto(data []byte, target *record.Record) error {
	if string(bytes.TrimSpace(data)) == "null" {
		*target = nil
		return nil
	}
	value, err := record.DecodeRecord(data)
	*target = value
	return err
}

func settle(v reflect.Value) error {
	switch v.Kind() {
	case reflect.Interface, reflect.Map:
		if v.IsNil() || v.Kind() == reflect.Map && v.Type().Elem().Kind() != reflect.Interface {
			return settleMap(v)
		}
		plain, err := record.Jsonable(v.Interface())
		if err != nil {
			return err
		}
		v.Set(reflect.ValueOf(plain).Convert(v.Type()))
	case reflect.Pointer:
		if !v.IsNil() {
			return settle(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				if err := settle(v.Field(i)); err != nil {
					return err
				}
			}
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		for i := range v.Len() {
			if err := settle(v.Index(i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func settleMap(v reflect.Value) error {
	if v.Kind() != reflect.Map {
		return nil
	}
	for _, key := range v.MapKeys() {
		item := reflect.New(v.Type().Elem()).Elem()
		item.Set(v.MapIndex(key))
		if err := settle(item); err != nil {
			return err
		}
		v.SetMapIndex(key, item)
	}
	return nil
}
