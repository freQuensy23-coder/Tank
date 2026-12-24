package richmsg

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func named(fn func(in record.Record) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Decode(c.Args)
		in, _ := args.(record.Record)
		if err != nil {
			return nil, err
		}
		return fn(in)
	}
}

func TestParity_telegram_rich(t *testing.T) {
	golden.Run(t, "testdata/golden/rich.jsonl.gz", map[string]func(golden.Case) (any, error){
		"card_rich_message": named(func(in record.Record) (any, error) {
			return Card(record.Str(in, "text"), record.Map(in, "assessment"))
		}),
		"rich_message_text": named(func(in record.Record) (any, error) { return Flatten(in["message"]), nil }),
		"message_text":      named(func(in record.Record) (any, error) { return MessageText(record.Map(in, "message")), nil }),
		"rich_text":         named(func(in record.Record) (any, error) { return Text(in["value"]), nil }),
	}, golden.CompareOptions{})
}
