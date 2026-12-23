package golden

import (
	"encoding/json"
	"testing"
)

type Case struct {
	Name  string          `json:"name"`
	Fn    string          `json:"fn"`
	Args  json.RawMessage `json:"args"`
	Out   json.RawMessage `json:"out"`
	Error *Failure        `json:"error"`
}

type Failure struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type CompareOptions struct {
	Ignore     []string
	FloatULP   int
	IntEqFloat bool
}

func Load(t testing.TB, path string) []Case
func Run(t *testing.T, path string, fns map[string]func(c Case) (any, error), o CompareOptions)
func Diff(want json.RawMessage, got any, o CompareOptions) string
