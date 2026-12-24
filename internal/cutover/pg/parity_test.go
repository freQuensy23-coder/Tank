package pg

import (
	"strconv"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestParity_questions(t *testing.T) {
	arguments := func(c golden.Case, use func(args []any) (any, error)) (any, error) {
		decoded, err := record.Decode(c.Args)
		if err != nil {
			return nil, err
		}
		return use(decoded.([]any))
	}
	fields := func(value any) record.Record {
		found, _ := value.(record.Record)
		return found
	}
	golden.Run(t, "testdata/golden/questions.jsonl.gz", map[string]func(golden.Case) (any, error){
		"question_id_for": func(c golden.Case) (any, error) {
			return arguments(c, func(args []any) (any, error) {
				message, _ := record.Int(record.Record{"id": args[1]}, "id")
				return questionID(scalar(record.Record{"chat": args[0]}, "chat"), message)
			})
		},
		"media": func(c golden.Case) (any, error) {
			return arguments(c, func(args []any) (any, error) {
				file := mediaFile(fields(args[0]))
				if file == nil {
					return nil, nil
				}
				kind := ""
				for _, name := range mediaKinds {
					if kind == "" && record.Truthy(fields(args[0])[name]) {
						kind = name
					}
				}
				return record.Record{"kind": kind, "file_id": file.FileID, "file_unique_id": file.FileUniqueID,
					"filename": file.Filename, "mime": file.MIME, "size": file.Size}, nil
			})
		},
		"closed_reason": func(c golden.Case) (any, error) {
			return arguments(c, func(args []any) (any, error) {
				status, reason := closedReason(fields(args[0]))
				if status == "" {
					return nil, nil
				}
				return []any{status, reason}, nil
			})
		},
		"answer_parts": func(c golden.Case) (any, error) {
			return arguments(c, func(args []any) (any, error) {
				parts, err := answerParts(fields(args[0]), args[1].(bool))
				if err != nil {
					return nil, err
				}
				found := []any{}
				for _, part := range parts {
					entities, err := record.Decode(part.Entities)
					if err != nil {
						return nil, err
					}
					found = append(found, record.Record{"text": part.Text, "entities": entities})
				}
				return found, nil
			})
		},
		"sent_delivery": func(c golden.Case) (any, error) {
			return arguments(c, func(args []any) (any, error) {
				at := testkit.Now()
				message := rows.TelegramMessage{ChatID: -1001, MessageID: ptr(int64(701)), CreatedAt: at, SentAt: &at}
				if args[1].(bool) {
					message.ReplyTo = ptr(int64(44))
				}
				return sentDelivery(fields(args[0]), 2, message)
			})
		},
	}, golden.CompareOptions{})
}

func TestDerivedIDsAreStableAndDistinct(t *testing.T) {
	seen := map[string]bool{}
	for i := range 1000 {
		id := derivedID("CND-", "a", strconv.Itoa(i))
		if id != derivedID("CND-", "a", strconv.Itoa(i)) || len(id) != len("CND-")+26 || seen[id] {
			t.Fatal(id)
		}
		seen[id] = true
	}
	if derivedID("CND-", "a", "bc") == derivedID("CND-", "ab", "c") {
		t.Error("the parts run together")
	}
}
