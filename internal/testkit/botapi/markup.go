package botapi

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type Entity struct {
	Type           string
	Offset, Length int
	URL, Language  string
}

var (
	htmlTags = map[string]string{
		"b": "bold", "strong": "bold", "i": "italic", "em": "italic", "u": "underline", "ins": "underline",
		"s": "strikethrough", "strike": "strikethrough", "del": "strikethrough", "tg-spoiler": "spoiler", "code": "code",
		"pre": "pre", "a": "text_link", "blockquote": "blockquote",
	}
	namedEntities = map[string]string{"lt": "<", "gt": ">", "amp": "&", "quot": `"`}
	entityTypes   = []string{
		"mention", "hashtag", "cashtag", "bot_command", "url", "email", "phone_number", "bold", "italic", "underline",
		"strikethrough", "spoiler", "blockquote", "expandable_blockquote", "code", "pre", "text_link",
	}
	reference = regexp.MustCompile(`^&(#x[0-9a-fA-F]+|#[0-9]+|[a-zA-Z]+);?`)
	attribute = regexp.MustCompile(`^\s*([a-zA-Z-]+)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
)

const blank = " \t\r\n\v\f\u00a0\u200b\u200c\u200d\u2060\ufeff"

func units(text string) int { return len(utf16.Encode([]rune(text))) }

func formatted(body Object, field, entities string) (string, []Entity, error) {
	raw := text(body, field)
	if !utf8.ValidString(raw) {
		return "", nil, refuse(400, "strings must be encoded in UTF-8")
	}
	var found []Entity
	var err error
	switch mode := text(body, "parse_mode"); mode {
	case "HTML":
		raw, found, err = parseHTML(raw)
	case "":
		found, err = given(raw, body[entities])
	default:
		err = refuse(400, "unsupported parse_mode")
	}
	if err != nil {
		return "", nil, err
	}
	raw, found = trimmed(raw, found)
	return raw, found, nil
}

func unescape(raw string) (text string, size int) {
	matched := reference.FindStringSubmatch(raw)
	if matched == nil {
		return "&", 1
	}
	if name, isNumber := strings.CutPrefix(matched[1], "#"); isNumber {
		base := 10
		if hex, isHex := strings.CutPrefix(name, "x"); isHex {
			name, base = hex, 16
		}
		code, err := strconv.ParseInt(name, base, 32)
		if err != nil || code == 0 || !utf8.ValidRune(rune(code)) {
			return "&", 1
		}
		return string(rune(code)), len(matched[0])
	}
	if known, ok := namedEntities[matched[1]]; ok {
		return known, len(matched[0])
	}
	return "&", 1
}

type opened struct {
	tag    string
	entity Entity
	at     int
}

func parseHTML(raw string) (string, []Entity, error) {
	var out strings.Builder
	var stack []opened
	var found []Entity
	size := 0
	write := func(text string) { out.WriteString(text); size += units(text) }
	for i := 0; i < len(raw); {
		switch {
		case raw[i] == '&':
			decoded, n := unescape(raw[i:])
			write(decoded)
			i += n
			continue
		case raw[i] != '<':
			_, n := utf8.DecodeRuneInString(raw[i:])
			write(raw[i : i+n])
			i += n
			continue
		}
		begin := i
		i++
		closing := i < len(raw) && raw[i] == '/'
		if closing {
			i++
		}
		start := i
		for i < len(raw) && !strings.ContainsRune(" \t\r\n>", rune(raw[i])) {
			i++
		}
		if i == len(raw) {
			return "", nil, refuse(400, "can't parse entities: Unclosed start tag at byte offset %d", begin)
		}
		tag := strings.ToLower(raw[start:i])
		if closing {
			if len(stack) == 0 {
				return "", nil, refuse(400, "can't parse entities: Unexpected end tag at byte offset %d", begin)
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if tag != "" && tag != top.tag {
				return "", nil, refuse(400, "can't parse entities: Unmatched end tag at byte offset %d, expected \"</%s>\", found \"</%s>\"", begin, top.tag, tag)
			}
			end := strings.IndexByte(raw[i:], '>')
			if end < 0 {
				return "", nil, refuse(400, "can't parse entities: Unclosed end tag at byte offset %d", begin)
			}
			i += end + 1
			top.entity.Length = size - top.entity.Offset
			if top.entity.Length > 0 && (top.tag != "a" || linkable(top.entity.URL)) {
				found = append(found, top.entity)
			}
			continue
		}
		kind, known := htmlTags[tag]
		if !known {
			return "", nil, refuse(400, "can't parse entities: Unsupported start tag \"%s\" at byte offset %d", tag, begin)
		}
		entity := Entity{Type: kind, Offset: size}
		for {
			matched := attribute.FindStringSubmatch(raw[i:])
			if matched == nil {
				break
			}
			i += len(matched[0])
			if tag == "a" && strings.EqualFold(matched[1], "href") {
				entity.URL = decoded(strings.Trim(matched[2], `"'`))
			}
		}
		rest := strings.TrimLeft(raw[i:], " \t\r\n")
		if !strings.HasPrefix(rest, ">") {
			return "", nil, refuse(400, "can't parse entities: Unclosed start tag at byte offset %d", begin)
		}
		i = len(raw) - len(rest) + 1
		stack = append(stack, opened{tag: tag, entity: entity, at: begin})
	}
	if len(stack) > 0 {
		return "", nil, refuse(400, "can't parse entities: Can't find end tag corresponding to start tag \"%s\"", stack[len(stack)-1].tag)
	}
	return out.String(), found, nil
}

func decoded(raw string) string {
	var out strings.Builder
	for i := 0; i < len(raw); {
		if raw[i] == '&' {
			text, n := unescape(raw[i:])
			out.WriteString(text)
			i += n
			continue
		}
		out.WriteByte(raw[i])
		i++
	}
	return out.String()
}

func linkable(url string) bool {
	rest, scheme := url, ""
	if at := strings.Index(url, "://"); at >= 0 {
		scheme, rest = strings.ToLower(url[:at]), url[at+3:]
	}
	host, _, _ := strings.Cut(rest, "/")
	return (scheme == "" || scheme == "http" || scheme == "https" || scheme == "tg" || scheme == "ton") &&
		host != "" && !strings.ContainsAny(host, " #?") && (scheme == "tg" || strings.Contains(host, ".") || strings.HasPrefix(host, "localhost"))
}

func given(raw string, value any) ([]Entity, error) {
	if value == nil {
		return nil, nil
	}
	list, ok := value.([]any)
	if !ok {
		return nil, refuse(400, "can't parse entities: expected an Array of MessageEntity")
	}
	encoded := utf16.Encode([]rune(raw))
	var found []Entity
	for _, one := range list {
		fields, _ := one.(Object)
		kind := text(fields, "type")
		if !slices.Contains(entityTypes, kind) {
			return nil, refuse(400, "can't parse entities: unsupported entity type \"%s\"", kind)
		}
		_, hasOffset := fields["offset"].(json.Number)
		_, hasLength := fields["length"].(json.Number)
		entity := Entity{
			Type: kind, Offset: int(number(fields, "offset")), Length: int(number(fields, "length")), URL: text(fields, "url"),
			Language: text(fields, "language"),
		}
		end := entity.Offset + entity.Length
		switch {
		case !hasOffset || entity.Offset < 0:
			return nil, refuse(400, "receive an entity with incorrect offset %d", entity.Offset)
		case !hasLength || entity.Length < 0:
			return nil, refuse(400, "receive an entity with incorrect length %d", entity.Length)
		case end > len(encoded):
			return nil, refuse(400, "entity ends after the end of the text")
		case split(encoded, entity.Offset):
			return nil, refuse(400, "entity begins in a middle of a UTF-16 symbol at byte offset %d", entity.Offset)
		case split(encoded, end):
			return nil, refuse(400, "entity ends in a middle of a UTF-16 symbol at byte offset %d", end)
		case entity.Length == 0, kind == "text_link" && !linkable(entity.URL):
			continue
		}
		if len(found) < 100 {
			found = append(found, entity)
		}
	}
	return found, nil
}

func split(encoded []uint16, at int) bool {
	return at > 0 && at < len(encoded) && encoded[at]&0xfc00 == 0xdc00 && encoded[at-1]&0xfc00 == 0xd800
}

func trimmed(raw string, entities []Entity) (string, []Entity) {
	if strings.Trim(raw, blank) == "" {
		return "", nil
	}
	left := strings.TrimLeft(raw, " \t\r\n")
	cut := units(raw) - units(left)
	left = strings.TrimRight(left, " \t\r\n")
	size := units(left)
	var kept []Entity
	for _, entity := range entities {
		begin, end := max(entity.Offset-cut, 0), min(entity.Offset+entity.Length-cut, size)
		if end > begin {
			entity.Offset, entity.Length = begin, end-begin
			kept = append(kept, entity)
		}
	}
	return left, kept
}

func rich(value any) error {
	message, _ := value.(Object)
	blocks, _ := message["blocks"].([]any)
	if len(blocks) == 0 {
		return refuse(400, "message text is empty")
	}
	size, count := 0, len(blocks)
	for _, value := range blocks {
		block, _ := value.(Object)
		switch text(block, "type") {
		case "paragraph":
			n, err := richText(block["text"])
			if err != nil || n == 0 {
				return refuse(400, "can't parse rich message: wrong paragraph")
			}
			size += n
		case "table":
			lines, _ := block["cells"].([]any)
			count += len(lines)
			for _, line := range lines {
				cells, _ := line.([]any)
				for _, cell := range cells {
					fields, _ := cell.(Object)
					n, err := richText(fields["text"])
					if err != nil {
						return err
					}
					size += n
				}
			}
		default:
			return refuse(400, "can't parse rich message: unknown block type \"%s\"", text(block, "type"))
		}
	}
	if size > mostRich || count > mostBlocks {
		return refuse(400, "rich message is too long")
	}
	return nil
}

func richText(value any) (int, error) {
	switch value := value.(type) {
	case string:
		return utf8.RuneCountInString(value), nil
	case []any:
		total := 0
		for _, part := range value {
			n, err := richText(part)
			if err != nil {
				return 0, err
			}
			total += n
		}
		return total, nil
	case Object:
		if text(value, "type") == "bold" {
			return richText(value["text"])
		}
	}
	return 0, refuse(400, "can't parse rich message: wrong text")
}
