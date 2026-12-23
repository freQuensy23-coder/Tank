package store

import (
	"maps"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (t *table) exact(s *statement, f Filter) error {
	if len(f) == 0 {
		return nil
	}
	if t.market {
		return t.marketFilter(s, f)
	}
	plain, text, err := normalize(record.Record(f))
	if err != nil {
		return err
	}
	document := t.filterColumn(f)
	s.where(document + " @> " + s.arg(text) + "::jsonb")
	return t.eachFilter(s, document, plain, func(key string, value any) error {
		if wanted, ok := value.(string); ok && t.isText(key) {
			s.where(quote(key) + " = " + s.arg(wanted))
		}
		return nil
	})
}

func (t *table) listed(s *statement, f Filter) error {
	plain, _, err := normalize(record.Record(f))
	if err != nil {
		return err
	}
	return t.eachFilter(s, t.filterColumn(f), plain, func(key string, value any) error {
		kind, projected := t.types[key]
		if !projected || value == nil || kind == model.JSONB || kind == model.TextArray {
			return nil
		}
		switch value.(type) {
		case record.Record, []any:
			return nil
		}
		if kind == model.Timestamptz {
			at, err := parsedTime(value)
			if err != nil {
				return nil
			}
			value = at
		}
		expression, err := s.bind(value, kind)
		if err != nil {
			return err
		}
		s.where(quote(key) + " = " + expression)
		return nil
	})
}

func (t *table) filterColumn(f Filter) string {
	return t.documentColumn(func(name string) bool {
		_, named := f[name]
		return named
	})
}

func (t *table) isText(key string) bool {
	kind, projected := t.types[key]
	return projected && kind == model.Text
}

func (t *table) eachFilter(s *statement, document string, plain record.Record, typed func(key string, value any) error) error {
	for _, key := range slices.Sorted(maps.Keys(plain)) {
		text, err := encode(plain[key])
		if err != nil {
			return err
		}
		s.where(document + " -> " + s.arg(key) + "::text = " + s.arg(text) + "::jsonb")
		if err := typed(key, plain[key]); err != nil {
			return err
		}
	}
	return nil
}
