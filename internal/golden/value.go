package golden

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
)

type Decimal string

type ordered interface {
	Items() iter.Seq2[string, any]
}

type decimal interface {
	String() string
	FormatF() string
}

func Decode(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("data after the JSON value")
	}
	return revive(v)
}

func Args(c Case) ([]any, error) {
	v, err := Decode(c.Args)
	if err != nil {
		return nil, err
	}
	args, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("arguments of %s are not a list", c.Name)
	}
	return args, nil
}

func revive(v any) (any, error) {
	var err error
	switch x := v.(type) {
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return strconv.ParseFloat(string(x), 64)
		}
	case []any:
		for i := range x {
			if x[i], err = revive(x[i]); err != nil {
				return nil, err
			}
		}
	case map[string]any:
		if len(x) == 1 {
			for tag, payload := range x {
				if text, ok := payload.(string); ok && strings.HasPrefix(tag, "$") {
					return tagged(tag, text)
				}
			}
		}
		for key := range x {
			if x[key], err = revive(x[key]); err != nil {
				return nil, err
			}
		}
	}
	return v, nil
}

func tagged(tag, text string) (any, error) {
	switch tag {
	case "$bytes":
		return base64.StdEncoding.DecodeString(text)
	case "$text":
		data, err := base64.StdEncoding.DecodeString(text)
		return string(data), err
	case "$dec":
		return Decimal(text), nil
	case "$float":
		return strconv.ParseFloat(text, 64)
	case "$time":
		return time.Parse(time.RFC3339Nano, text)
	}
	return map[string]any{tag: text}, nil
}

func plain(v any) (any, error) {
	switch x := v.(type) {
	case nil, bool, string, float64, []byte, json.Number, time.Time, Decimal:
		return v, nil
	case json.RawMessage:
		return Decode(x)
	case ordered:
		out := map[string]any{}
		for key, value := range x.Items() {
			converted, err := plain(value)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return out, nil
	case decimal:
		return Decimal(x.String()), nil
	}
	return plainReflected(reflect.ValueOf(v))
}

func plainReflected(v reflect.Value) (any, error) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return nil, nil
		}
		return plain(v.Elem().Interface())
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return json.Number(strconv.FormatInt(v.Int(), 10)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return json.Number(strconv.FormatUint(v.Uint(), 10)), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.Slice, reflect.Array:
		out := make([]any, v.Len())
		for i := range out {
			var err error
			if out[i], err = plain(v.Index(i).Interface()); err != nil {
				return nil, err
			}
		}
		return out, nil
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			break
		}
		out := make(map[string]any, v.Len())
		for _, key := range v.MapKeys() {
			var err error
			if out[key.String()], err = plain(v.MapIndex(key).Interface()); err != nil {
				return nil, err
			}
		}
		return out, nil
	case reflect.Struct:
		return plainStruct(v)
	}
	return nil, fmt.Errorf("golden cannot compare a value of type %s", v.Type())
}

func plainStruct(v reflect.Value) (any, error) {
	out := map[string]any{}
	for i := range v.NumField() {
		field := v.Type().Field(i)
		if !field.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		value, err := plain(v.Field(i).Interface())
		if err != nil {
			return nil, err
		}
		out[name] = value
	}
	return out, nil
}

func show(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return strconv.Quote(x)
	case float64:
		text := strconv.FormatFloat(x, 'g', -1, 64)
		if x == math.Trunc(x) && !strings.ContainsAny(text, ".eIN") {
			text += ".0"
		}
		return text
	case json.Number:
		return string(x)
	case Decimal:
		return "Decimal(" + string(x) + ")"
	case time.Time:
		return x.Format(time.RFC3339Nano)
	}
	return fmt.Sprintf("%v", v)
}
