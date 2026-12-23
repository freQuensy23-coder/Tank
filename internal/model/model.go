package model

type Collection string

type ColumnType int

const (
	Text ColumnType = iota
	TextArray
	Int
	BigInt
	SmallInt
	Numeric
	Real
	Bool
	Timestamptz
	JSONB
	Char
)

type Column struct {
	Name     string
	Type     ColumnType
	Nullable bool
}

type TableSpec struct {
	Name       Collection
	Columns    []Column
	AppendOnly bool
	Serial     bool
	LeanKey    string
	Precision  map[string]string
	ClickHouse bool
}
