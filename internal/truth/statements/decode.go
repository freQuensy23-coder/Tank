package statements

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type decoder[T any] struct {
	statement string
	fields    map[string]int
}

func newDecoder[T any](statement string) decoder[T] {
	d := decoder[T]{statement, map[string]int{}}
	kind := reflect.TypeFor[T]()
	for i := range kind.NumField() {
		name, _, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
		d.fields[name] = i
	}
	return d
}

func (d decoder[T]) row(line []byte) (row T, err error) {
	var columns map[string]json.RawMessage
	if err := json.Unmarshal(line, &columns); err != nil {
		return row, err
	}
	given, wanted := slices.Sorted(maps.Keys(columns)), slices.Sorted(maps.Keys(d.fields))
	if !slices.Equal(given, wanted) {
		return row, fault.Value("%s: columns %s are not the fields %s", d.statement, names(given), names(wanted))
	}
	target := reflect.ValueOf(&row).Elem()
	for _, name := range wanted {
		if err := d.set(target.Field(d.fields[name]), name, columns[name]); err != nil {
			return row, err
		}
	}
	return row, nil
}

func (d decoder[T]) set(field reflect.Value, name string, raw json.RawMessage) error {
	if bytes.Equal(raw, []byte("null")) {
		if field.Kind() == reflect.Pointer {
			return nil
		}
		return fault.Value("%s.%s is NULL", d.statement, name)
	}
	switch _, isTime := field.Interface().(time.Time); {
	case field.Kind() == reflect.Pointer:
		value := reflect.New(field.Type().Elem())
		field.Set(value)
		return d.set(value.Elem(), name, raw)
	case field.Kind() == reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return d.invalid(name, raw)
		}
		list := reflect.MakeSlice(field.Type(), len(items), len(items))
		for i, item := range items {
			if err := d.set(list.Index(i), name, item); err != nil {
				return err
			}
		}
		field.Set(list)
		return nil
	case isTime:
		at, err := timeprec.ParseTime(plain(raw))
		if err != nil {
			return d.invalid(name, raw)
		}
		field.Set(reflect.ValueOf(at))
		return nil
	}
	if !assign(field, plain(raw)) {
		return d.invalid(name, raw)
	}
	return nil
}

func (d decoder[T]) invalid(name string, raw json.RawMessage) error {
	return fault.Value("%s.%s cannot be %s", d.statement, name, raw)
}

func plain(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

func assign(field reflect.Value, text string) bool {
	if _, decimal := field.Interface().(pydec.Dec); decimal {
		value, err := pydec.Parse(text)
		if err == nil {
			field.Set(reflect.ValueOf(value))
		}
		return err == nil
	}
	switch field.Kind() {
	case reflect.String:
		field.SetString(text)
		return true
	case reflect.Bool:
		value, err := strconv.ParseBool(text)
		field.SetBool(value)
		return err == nil
	case reflect.Int64:
		value, err := strconv.ParseInt(text, 10, 64)
		field.SetInt(value)
		return err == nil
	case reflect.Float64:
		value, err := strconv.ParseFloat(text, 64)
		field.SetFloat(value)
		return err == nil
	}
	return false
}
