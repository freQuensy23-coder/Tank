package pydec

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
)

var (
	_ sql.Scanner      = (*Dec)(nil)
	_ driver.Valuer    = Dec{}
	_ json.Marshaler   = Dec{}
	_ json.Unmarshaler = (*Dec)(nil)
)

func (d *Dec) Scan(src any) error {
	switch x := src.(type) {
	case string:
		return d.set(x)
	case []byte:
		return d.set(string(x))
	case int64:
		*d = FromInt(x)
		return nil
	}
	return fmt.Errorf("cannot read %T as a decimal", src)
}

func (d Dec) Value() (driver.Value, error) { return d.String(), nil }

func (d Dec) MarshalJSON() ([]byte, error) { return []byte(`"` + d.String() + `"`), nil }

func (d *Dec) UnmarshalJSON(data []byte) error {
	text := string(data)
	if text == "null" {
		return nil
	}
	if strings.HasPrefix(text, `"`) {
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
	}
	return d.set(text)
}

func (d *Dec) set(text string) error {
	parsed, err := Parse(text)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}
