package model

import (
	"iter"
	"reflect"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Entry[V any] struct {
	Key   string
	Value V
}

type Ordered[V any] []Entry[V]

func (o Ordered[V]) Get(key string) (value V, found bool) {
	for _, entry := range o {
		if entry.Key == key {
			return entry.Value, true
		}
	}
	return value, false
}

func (o Ordered[V]) Set(key string, value V) Ordered[V] {
	for i := range o {
		if o[i].Key == key {
			o[i].Value = value
			return o
		}
	}
	return append(o, Entry[V]{key, value})
}

func (o Ordered[V]) Items() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for _, entry := range o {
			if !yield(entry.Key, entry.Value) {
				return
			}
		}
	}
}

type items interface {
	Items() iter.Seq2[string, any]
}

func Document(v any) (any, error) {
	switch x := v.(type) {
	case nil, bool, string, int, int64, float64, record.Record:
		return v, nil
	case pydec.Dec:
		return x, nil
	case time.Time:
		return timeprec.ISO(x), nil
	case items:
		object := record.Object{}
		for key, item := range x.Items() {
			value, err := Document(item)
			if err != nil {
				return nil, err
			}
			object = append(object, record.Field{Key: key, Value: value})
		}
		return object, nil
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if value.IsNil() {
			return nil, nil
		}
		return Document(value.Elem().Interface())
	case reflect.Slice, reflect.Array:
		list := make([]any, value.Len())
		for i := range list {
			item, err := Document(value.Index(i).Interface())
			if err != nil {
				return nil, err
			}
			list[i] = item
		}
		return list, nil
	case reflect.Struct:
		return appendStruct(record.Object{}, value)
	}
	return nil, fault.Type("Object of type %s is not a part of a market document", value.Type())
}

func appendStruct(object record.Object, v reflect.Value) (record.Object, error) {
	for i := range v.NumField() {
		field, value := v.Type().Field(i), v.Field(i)
		name, option, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "-" || option == "omitempty" && isEmpty(value) {
			continue
		}
		if field.Anonymous && name == "" {
			if value.Kind() == reflect.Pointer {
				if value.IsNil() {
					continue
				}
				value = value.Elem()
			}
			var err error
			if object, err = appendStruct(object, value); err != nil {
				return nil, err
			}
			continue
		}
		if stamp, ok := value.Interface().(timeprec.Timestamp); ok {
			object = append(object, StampFields(name, stamp, field.Tag.Get("stamp") == "bare")...)
			continue
		}
		if field.Tag.Get("absent") == "null" && value.IsNil() {
			object = append(object, record.Field{Key: name})
			continue
		}
		item, err := Document(value.Interface())
		if err != nil {
			return nil, err
		}
		object = append(object, record.Field{Key: name, Value: item})
	}
	return object, nil
}

func isEmpty(v reflect.Value) bool {
	if v.Kind() == reflect.Slice || v.Kind() == reflect.Map {
		return v.IsNil()
	}
	return v.IsZero()
}

func StampFields(name string, stamp timeprec.Timestamp, bare bool) record.Object {
	if bare && stamp.Value == nil {
		return record.Object{{Key: name, Value: nil}}
	}
	fields := stamp.Fields(name)
	object := record.Object{}
	for _, suffix := range [...]string{"", "_prec", "_prec_reason", "_bucket_anchor"} {
		if value, present := fields[name+suffix]; present {
			object = append(object, record.Field{Key: name + suffix, Value: value})
		}
	}
	return object
}

func Fingerprint(v any) (string, error) {
	document, err := Document(v)
	if err != nil {
		return "", err
	}
	plain, err := record.Jsonable(document)
	if err != nil {
		return "", err
	}
	text, err := record.Dumps(plain, record.FingerprintStyle)
	if err != nil {
		return "", err
	}
	return record.SHA256Bytes(text), nil
}

func Missing(reason string) record.Object {
	if reason == "" {
		reason = Incomplete
	}
	object := record.Object{}
	for _, name := range [...]string{"value", "unit", "window", "observed_at", "precision", "coverage"} {
		object = append(object, record.Field{Key: name})
	}
	return append(object, record.Field{Key: "reason", Value: reason})
}
