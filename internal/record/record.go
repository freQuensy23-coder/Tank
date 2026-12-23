package record

import "iter"

type Record = map[string]any

type Field struct {
	Key   string
	Value any
}

type Object []Field

func (o Object) Get(key string) (value any, ok bool)
func (o Object) Set(key string, value any) Object
func (o Object) Record() Record
func (o Object) Items() iter.Seq2[string, any]

func Decode(data []byte) (any, error)
func DecodeRecord(data []byte) (Record, error)
func DecodeOrdered(data []byte) (any, error)
func Jsonable(v any) (any, error)
func Equal(a, b any) bool
func Clone(v any) any
func CloneRecord(r Record) Record

type Style struct {
	SortKeys   bool
	ASCII      bool
	Compact    bool
	Indent     int
	AllowNaN   bool
	DecimalStr bool
}

var (
	CanonicalStyle   = Style{SortKeys: true, Compact: true, DecimalStr: true}
	FingerprintStyle = Style{SortKeys: true, Compact: true, ASCII: true, DecimalStr: true}
	SortedStyle      = Style{SortKeys: true, ASCII: true}
	FileStyle        = Style{Indent: 2}
)

func Dumps(v any, s Style) ([]byte, error)
func Canonical(v any) (string, error)
func SHA256(v any) (string, error)
func SHA256Bytes(b []byte) string
func FloatRepr(f float64) string

func Str(r Record, key string) string
func StrPtr(r Record, key string) *string
func Int(r Record, key string) (value int64, ok bool)
func Float(r Record, key string) (value float64, ok bool)
func Bool(r Record, key string) (value, ok bool)
func Map(r Record, key string) Record
func List(r Record, key string) []any
func Strings(r Record, key string) []string
func Path(r Record, path ...string) any
func Truthy(v any) bool
func PyStr(v any) string
