package store

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func get(ctx context.Context, db DB, c model.Collection, key string) (record.Record, error) {
	doc, found, err := find(ctx, db, c, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fault.Wrap(fault.KeyError, ErrNotFound, "Missing %s: %s", string(c), key)
	}
	return doc, nil
}

func find(ctx context.Context, db DB, c model.Collection, key string) (record.Record, bool, error) {
	t, err := open(c)
	if err != nil {
		return nil, false, err
	}
	items, err := t.fetch(ctx, db, "SELECT "+t.selection("")+" FROM "+t.sql+" WHERE storage_key=$1", []any{key}, false)
	if err != nil || len(items) == 0 {
		return nil, false, err
	}
	return items[0].doc, true, nil
}

func put(ctx context.Context, db DB, c model.Collection, key string, r record.Record, opts []PutOption) (record.Record, error) {
	t, err := open(c)
	if err != nil {
		return nil, err
	}
	if t.market {
		return t.putMarket(ctx, db, key, r)
	}
	var options putOptions
	for _, option := range opts {
		option(&options)
	}
	doc, text, err := normalize(r)
	if err != nil {
		return nil, err
	}
	stored := doc
	err = db.WithLock(ctx, "record:"+string(c)+":"+key, func(ctx context.Context, tx Tx) error {
		old, sealed, err := t.stored(ctx, tx, key, "")
		if err != nil {
			return err
		}
		if old != nil && (sealed || options.immutable || t.spec.AppendOnly) {
			if !record.Equal(old, doc) {
				return &ImmutableRecordError{Collection: c, Key: key}
			}
			stored = old
			if options.immutable && !sealed {
				_, err = tx.Exec(ctx, "UPDATE "+t.sql+" SET immutable=true WHERE storage_key=$1", key)
			}
			return err
		}
		sql, args, err := t.upsert(key, doc, text, options.immutable || t.spec.AppendOnly)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, sql, args...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return stored, nil
}

func (t *table) stored(ctx context.Context, tx Tx, key, suffix string) (record.Record, bool, error) {
	var document []byte
	var sealed bool
	row := tx.Pgx().QueryRow(ctx, "SELECT document, immutable FROM "+t.sql+" WHERE storage_key=$1"+suffix, key)
	if err := row.Scan(&document, &sealed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, translate(ctx, err)
	}
	doc, err := record.DecodeRecord(document)
	return doc, sealed, err
}

func (t *table) upsert(key string, doc record.Record, text string, immutable bool) (string, []any, error) {
	projected, err := t.project(doc)
	if err != nil {
		return "", nil, err
	}
	s := &statement{}
	names := []string{"storage_key", "document", "immutable"}
	values := []string{s.arg(key), s.arg(text), s.arg(immutable)}
	for _, column := range t.spec.Columns {
		value := projected[column.Name]
		if value == nil && t.spec.Serial && column.Name == "id" {
			continue
		}
		expression, err := t.columnValue(s, value, column.Type)
		if err != nil {
			return "", nil, err
		}
		names = append(names, quote(column.Name))
		values = append(values, expression)
	}
	assignments := make([]string, 0, len(names)-1)
	for _, name := range names[1:] {
		assignments = append(assignments, name+"=EXCLUDED."+name)
	}
	return "INSERT INTO " + t.sql + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(values, ",") +
		") ON CONFLICT(storage_key) DO UPDATE SET " + strings.Join(assignments, ","), s.args, nil
}

func (t *table) columnValue(s *statement, value any, kind model.ColumnType) (string, error) {
	switch {
	case value == nil:
		return s.arg(nil), nil
	case kind == model.JSONB:
		text, err := encode(value)
		return s.arg(text), err
	case kind == model.Timestamptz:
		at, err := parsedTime(value)
		return s.arg(at), err
	case kind == model.Text:
		if _, ok := value.(string); !ok {
			text, err := record.Dumps(value, record.SortedStyle)
			return s.arg(string(text)), err
		}
	}
	return s.bind(value, kind)
}

func remove(ctx context.Context, db DB, c model.Collection, key string) error {
	t, err := open(c)
	if err != nil {
		return err
	}
	drop := "DELETE FROM " + t.sql + " WHERE storage_key=$1"
	if t.market {
		_, err := db.Exec(ctx, drop, key)
		return err
	}
	return db.WithLock(ctx, "record:"+string(c)+":"+key, func(ctx context.Context, tx Tx) error {
		_, sealed, err := t.stored(ctx, tx, key, " FOR UPDATE")
		if err != nil {
			return err
		}
		if t.spec.AppendOnly || sealed {
			return &ImmutableRecordError{Collection: c, Key: key}
		}
		_, err = tx.Exec(ctx, drop, key)
		return err
	})
}
