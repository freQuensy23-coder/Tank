package store

import (
	"bytes"
	"encoding/json"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func registerTypes(m *pgtype.Map) {
	moment := &pgtype.Type{
		Name:  "timestamptz",
		OID:   pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	}
	m.RegisterType(moment)
	m.RegisterType(&pgtype.Type{
		Name:  "_timestamptz",
		OID:   pgtype.TimestamptzArrayOID,
		Codec: &pgtype.ArrayCodec{ElementType: moment},
	})
	m.RegisterType(&pgtype.Type{
		Name:  "json",
		OID:   pgtype.JSONOID,
		Codec: &pgtype.JSONCodec{Marshal: marshalJSON, Unmarshal: unmarshalJSON},
	})
	m.RegisterType(&pgtype.Type{
		Name:  "jsonb",
		OID:   pgtype.JSONBOID,
		Codec: &pgtype.JSONBCodec{Marshal: marshalJSON, Unmarshal: unmarshalJSON},
	})
}

func marshalJSON(v any) ([]byte, error) {
	switch x := v.(type) {
	case record.Record, []record.Record, record.Object, []any:
		return record.Dumps(x, record.CanonicalStyle)
	}
	return json.Marshal(v)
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
	return nil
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
