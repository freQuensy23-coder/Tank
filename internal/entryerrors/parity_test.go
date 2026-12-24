package entryerrors

import (
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func recorded(v any) contracts.EntryError {
	fields := v.(record.Object).Record()
	e := FromReport(fields)
	if index, ok := record.Int(fields, "entry_index"); ok {
		position := int(index)
		e.EntryIndex = &position
	}
	e.EntrySHA256 = record.Str(fields, "entry_sha256")
	e.ProposalID = record.Str(fields, "proposal_id")
	e.Digest = record.Str(fields, "payload_sha256")
	if entry, ok := fields["entry"].(record.Object); ok {
		e.Entry = entry.Record()
	}
	return e
}

func arguments(c golden.Case) ([]any, error) {
	decoded, err := record.DecodeOrdered(c.Args)
	if err != nil {
		return nil, err
	}
	return decoded.([]any), nil
}

func recordedMessage(c golden.Case) (any, error) {
	args, err := arguments(c)
	if err != nil {
		return nil, err
	}
	seen, err := timeprec.ParseTime(args[3])
	if err != nil {
		return nil, err
	}
	notice := Notice{SourceID: args[0].(string), SourceName: shown(args[1]), FeedURL: args[2].(string), SeenAt: seen}
	for _, e := range args[4].([]any) {
		notice.Errors = append(notice.Errors, recorded(e))
	}
	message := notice.Message()
	result := record.Record{"text": message.Text, "document": nil}
	if message.Document != nil {
		result["document"] = message.Document.Text
		if !notice.carriesResponses() {
			result["text"] = nil
		}
	}
	return result, nil
}

func TestParity_render(t *testing.T) {
	golden.Run(t, filepath.Join("testdata", "golden", "entry_errors.jsonl.gz"),
		map[string]func(golden.Case) (any, error){
			"key": func(c golden.Case) (any, error) {
				args, err := arguments(c)
				if err != nil {
					return nil, err
				}
				return Key(args[0].(string), args[1].(string), recorded(args[2]))
			},
			"plain_text": func(c golden.Case) (any, error) {
				args, err := arguments(c)
				if err != nil {
					return nil, err
				}
				limit, _ := record.Int(record.Record{"limit": args[1]}, "limit")
				return plain(args[0].(string), int(limit)), nil
			},
			"message": recordedMessage,
		}, golden.CompareOptions{})
}
