package xsensor

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const validationError = fault.Kind("ValidationError")

var wholeNumber = regexp.MustCompile(`^[+-]?\d+(?:_\d+)*(?:\.0+)?$`)

type referencedPost struct {
	relation, id, url              string
	author, published, text, cause *string
	diagnostics                    record.Record
}

type post struct {
	id, author, text, url, published string
	referenced                       []referencedPost
}

type accountRun struct {
	handle      string
	failed      bool
	posts       bool
	historyGap  bool
	cause       *string
	diagnostics record.Record
}

type actorRun struct {
	health      string
	posts       []post
	accounts    []accountRun
	nextCursors map[string]string
	cause       *string
}

type reader struct {
	problems []string
}

func (r *reader) wrong(place, message, kind string) {
	r.problems = append(r.problems, fmt.Sprintf("%s\n  %s [type=%s]", place, message, kind))
}

type fields struct {
	*reader
	place  string
	values record.Record
}

func (r *reader) object(place string, v any) fields {
	values, ok := v.(record.Record)
	if !ok {
		r.wrong(place, "Input should be an object", "model_type")
	}
	return fields{r, place, values}
}

func (f fields) at(name string) string {
	if f.place == "" {
		return name
	}
	return f.place + "." + name
}

func (f fields) present(name string) (any, bool) {
	value, ok := f.values[name]
	if !ok && f.values != nil {
		f.wrong(f.at(name), "Field required", "missing")
	}
	return value, ok
}

func (r *reader) string(place string, v any) string {
	text, ok := v.(string)
	if !ok {
		r.wrong(place, "Input should be a valid string", "string_type")
	}
	return text
}

func (f fields) text(name string) string {
	value, ok := f.present(name)
	if !ok {
		return ""
	}
	return f.string(f.at(name), value)
}

func (f fields) optional(name string) *string {
	value := f.values[name]
	if value == nil {
		return nil
	}
	text := f.string(f.at(name), value)
	return &text
}

func (f fields) choice(name string, choices ...string) string {
	value, ok := f.present(name)
	if !ok {
		return ""
	}
	if text, _ := value.(string); slices.Contains(choices, text) {
		return text
	}
	quoted := make([]string, len(choices))
	for i, choice := range choices {
		quoted[i] = "'" + choice + "'"
	}
	last := len(quoted) - 1
	expected := strings.Join(quoted[:last], ", ") + " or " + quoted[last]
	f.wrong(f.at(name), "Input should be "+expected, "literal_error")
	return ""
}

func (f fields) list(name string, required bool) []any {
	value, ok := f.values[name]
	if !ok {
		if required {
			f.present(name)
		}
		return nil
	}
	list, ok := value.([]any)
	if !ok {
		f.wrong(f.at(name), "Input should be a valid list", "list_type")
	}
	return list
}

func (f fields) dictionary(name string) record.Record {
	value := f.values[name]
	if value == nil {
		return nil
	}
	dictionary, ok := value.(record.Record)
	if !ok {
		f.wrong(f.at(name), "Input should be an object", "dict_type")
	}
	return dictionary
}

func (f fields) flag(name string) bool {
	value, ok := f.values[name]
	if !ok {
		return false
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(v) {
		case "1", "on", "t", "true", "y", "yes":
			return true
		case "0", "off", "f", "false", "n", "no":
			return false
		}
	case json.Number, float64:
		if record.Equal(v, 0) || record.Equal(v, 1) {
			return record.Truthy(v)
		}
	}
	f.wrong(f.at(name), "Input should be a valid boolean", "bool_type")
	return false
}

func (f fields) counted(name string) bool {
	value, ok := f.values[name]
	if !ok {
		return false
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		if wholeNumber.MatchString(pytext.Strip(v)) {
			return strings.ContainsAny(v, "123456789")
		}
	case json.Number, float64:
		text := record.PyStr(v)
		number, err := strconv.ParseFloat(text, 64)
		whole := err == nil && number == math.Trunc(number) && math.Abs(number) < 1<<63
		if whole || !strings.ContainsAny(text, ".eEn") {
			return number != 0
		}
	}
	f.wrong(f.at(name), "Input should be a valid integer", "int_type")
	return false
}

func readRun(payload []byte) (actorRun, error) {
	r := &reader{}
	data, err := record.Decode(payload)
	if err != nil {
		return actorRun{}, fault.Wrap(validationError, err, "1 validation error for ApifyRun\n  Invalid JSON: %s [type=json_invalid]", err.Error())
	}
	run := r.run(r.object("", data))
	if len(r.problems) == 0 {
		return run, nil
	}
	plural := "s"
	if len(r.problems) == 1 {
		plural = ""
	}
	return actorRun{}, fault.Wrap(validationError, nil, "%d validation error%s for ApifyRun\n%s",
		len(r.problems), plural, strings.Join(r.problems, "\n"))
}

func (r *reader) run(f fields) actorRun {
	run := actorRun{health: f.choice("health", "healthy", "degraded", "failed"), nextCursors: map[string]string{}}
	for i, value := range f.list("posts", true) {
		run.posts = append(run.posts, r.post(r.object(fmt.Sprintf("posts.%d", i), value)))
	}
	for i, value := range f.list("accounts", true) {
		run.accounts = append(run.accounts, r.account(r.object(fmt.Sprintf("accounts.%d", i), value)))
	}
	if value, ok := f.present("nextCursors"); ok {
		cursors, isObject := value.(record.Record)
		if !isObject {
			r.wrong("nextCursors", "Input should be an object", "dict_type")
		}
		for _, handle := range slices.Sorted(maps.Keys(cursors)) {
			run.nextCursors[handle] = r.string("nextCursors."+handle, cursors[handle])
		}
	}
	run.cause = f.optional("error")
	return run
}

func (r *reader) post(f fields) post {
	p := post{
		id: f.text("id"), author: f.text("author"), text: f.text("text"), url: f.text("url"),
		published: f.text("publishedAt"),
	}
	for i, value := range f.list("referencedPosts", false) {
		place := fmt.Sprintf("%s.%d", f.at("referencedPosts"), i)
		p.referenced = append(p.referenced, r.referenced(r.object(place, value)))
	}
	return p
}

func (r *reader) referenced(f fields) referencedPost {
	return referencedPost{
		relation: f.choice("relation", "quoted", "replied_to", "linked"),
		id:       f.text("id"), author: f.optional("author"), url: f.text("url"),
		published: utcTime(f.optional("publishedAt")), text: f.optional("text"),
		cause: f.optional("error"), diagnostics: f.dictionary("diagnostics"),
	}
}

func utcTime(value *string) *string {
	if value == nil {
		return nil
	}
	at, err := timeprec.ParseTime(*value)
	if err != nil {
		return nil
	}
	text := timeprec.ISO(at)
	return &text
}

func (r *reader) account(f fields) accountRun {
	return accountRun{
		handle: f.text("handle"), failed: f.choice("status", "ok", "failed") == "failed",
		posts: f.counted("posts"), historyGap: f.flag("historyGap"),
		cause: f.optional("error"), diagnostics: f.dictionary("diagnostics"),
	}
}
