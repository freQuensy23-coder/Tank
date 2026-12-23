package pyrepr

import (
	"iter"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

type Items interface {
	Items() iter.Seq2[string, any]
}

type Dec = pydec.Dec

func String(s string) string
func Float(f float64) string
func Value(v any) string
