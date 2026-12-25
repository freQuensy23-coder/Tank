package tgformat

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/tgformat/mistune"
)

const maxEntities = 100

func MarkdownChunks(markdown string, limit int) []Chunk {
	return markdownChunks(markdown, limit, convert, headingPoint)
}

type converter func(markdown string) (text []uint16, entities []Entity, ok bool)

type splitter func(text []uint16, entities []Entity, window int) (end int)

func markdownChunks(markdown string, limit int, convert converter, point splitter) (parts []Chunk) {
	defer func() {
		if recover() != nil {
			parts = PlainChunks(markdown, limit)
		}
	}()
	text, entities, ok := convert(markdown)
	if !ok || pytext.Strip(string(utf16.Decode(text))) == "" {
		return PlainChunks(markdown, limit)
	}
	return split(text, entities, limit, point)
}

func convert(markdown string) (text []uint16, entities []Entity, ok bool) {
	if !utf8.ValidString(markdown) {
		return nil, nil, false
	}
	b := &builder{open: map[string]*Entity{}}
	b.nodes(mistune.Parse(markdown))
	if b.unsupported {
		return nil, nil, false
	}
	text, entities = b.finish()
	return text, entities, true
}

type builder struct {
	text        []uint16
	open        map[string]*Entity
	closed      []Entity
	unsupported bool
}

func (b *builder) write(text string) {
	for _, r := range text {
		b.text = utf16.AppendRune(b.text, r)
	}
}

func (b *builder) nodes(nodes []*mistune.Node) {
	for _, node := range nodes {
		b.node(node)
	}
}

func (b *builder) node(node *mistune.Node) {
	switch node.Kind {
	case mistune.Text, mistune.InlineHTML:
		b.write(node.Raw)
	case mistune.LineBreak, mistune.SoftBreak, mistune.ThematicBreak:
		b.write("\n")
	case mistune.BlockText:
		b.nodes(node.Children)
	case mistune.Paragraph:
		b.nodes(node.Children)
		b.write("\n\n")
	case mistune.Heading:
		b.entity(Entity{Type: "bold"}, func() { b.nodes(node.Children) })
		b.write("\n\n")
	case mistune.Strong:
		b.entity(Entity{Type: "bold"}, func() { b.nodes(node.Children) })
	case mistune.Emphasis:
		b.entity(Entity{Type: "italic"}, func() { b.nodes(node.Children) })
	case mistune.CodeSpan:
		b.entity(Entity{Type: "code"}, func() { b.write(node.Raw) })
	case mistune.BlockCode:
		b.code(node)
	case mistune.BlockQuote:
		b.entity(Entity{Type: "blockquote"}, func() {
			b.write("\n")
			b.nodes(node.Children)
		})
		b.write("\n")
	case mistune.List:
		b.nodes(node.Children)
		b.write("\n")
	case mistune.ListItem:
		b.write("- ")
		b.nodes(node.Children)
		b.write("\n")
	case mistune.Link:
		b.link(node)
	case mistune.Image, mistune.BlockHTML:
		b.unsupported = true
	case mistune.BlankLine:
	}
}

func (b *builder) entity(entity Entity, content func()) {
	if b.open[entity.Type] == nil {
		entity.Offset = len(b.text)
		b.open[entity.Type] = &entity
	}
	content()
	if outer := b.open[entity.Type]; outer != nil {
		outer.Length = len(b.text) - outer.Offset
		b.closed = append(b.closed, *outer)
		delete(b.open, entity.Type)
	}
}

func (b *builder) code(node *mistune.Node) {
	language := ""
	if info := mistune.Unescape(pytext.Strip(node.Info)); info != "" {
		fields := pytext.Fields(info)
		if len(fields) == 0 {
			b.unsupported = true
			return
		}
		language = fields[0]
	}
	b.entity(Entity{Type: "pre", Language: &language}, func() { b.write(node.Raw) })
	b.write("\n")
}

func (b *builder) link(node *mistune.Node) {
	url := "#harmful-link"
	if safeURL(node.URL) {
		url = mistune.Unescape(node.URL)
	}
	if strings.HasPrefix(url, "mailto:") {
		b.unsupported = true
		return
	}
	b.entity(Entity{Type: "text_link", URL: &url}, func() { b.nodes(node.Children) })
}

func safeURL(url string) bool {
	url = pytext.LStrip(pytext.Lower(unquote(url)))
	for _, prefix := range [...]string{
		"http:", "https:", "mailto:", "tel:", "ftp:", "ftps:", "irc:", "ircs:",
		"data:image/gif;", "data:image/png;", "data:image/jpeg;", "data:image/webp;", "/", "#", "?",
	} {
		if strings.HasPrefix(url, prefix) {
			return true
		}
	}
	host, _, _ := strings.Cut(url, "/")
	return !strings.Contains(host, ":")
}

func unquote(url string) string {
	for range 3 {
		var decoded strings.Builder
		for i := 0; i < len(url); i++ {
			if url[i] == '%' && i+2 < len(url) {
				if value, err := strconv.ParseUint(url[i+1:i+3], 16, 8); err == nil {
					decoded.WriteByte(byte(value))
					i += 2
					continue
				}
			}
			decoded.WriteByte(url[i])
		}
		url = strings.ToValidUTF8(decoded.String(), "\ufffd")
	}
	return url
}

func spaceUnit(unit uint16) bool { return pytext.IsSpace(rune(unit)) }

func (b *builder) finish() (text []uint16, entities []Entity) {
	size := len(b.text)
	for size > 0 && spaceUnit(b.text[size-1]) {
		size--
	}
	entities = []Entity{}
	for _, entity := range slices.Backward(b.closed) {
		entity.Length = min(entity.Length, size-entity.Offset)
		if entity.Length > 0 {
			entities = append(entities, entity)
		}
	}
	slices.SortStableFunc(entities, func(left, right Entity) int { return left.Offset - right.Offset })
	return b.text[:size], entities
}

func split(text []uint16, entities []Entity, limit int, point splitter) []Chunk {
	var parts []Chunk
	for {
		window := limit
		if len(entities) > maxEntities {
			last := entities[maxEntities-1]
			window = min(limit, last.Offset+last.Length)
		}
		end := 0
		if len(text) > window {
			end = point(text, entities, window)
		}
		if end == 0 {
			return append(parts, Chunk{Text: string(utf16.Decode(text)), Entities: entities})
		}
		left, right := splitEntities(entities, end)
		parts = append(parts, Chunk{Text: string(utf16.Decode(text[:end])), Entities: left})
		text, entities = text[end:], right
	}
}

func plainPoint(text []uint16, _ []Entity, window int) int {
	for _, separates := range [...]func(at int) bool{
		func(at int) bool { return text[at] == '\n' },
		func(at int) bool { return spaceUnit(text[at]) },
		func(at int) bool { return at+1 == len(text) || text[at+1]&0xfc00 != 0xdc00 },
	} {
		for at := window - 1; at >= 0; at-- {
			if separates(at) {
				return at + 1
			}
		}
	}
	return 0
}

func headingPoint(text []uint16, entities []Entity, window int) int {
	end := plainPoint(text, entities, window)
	from := end
	for {
		stop := from
		for stop > 0 && spaceUnit(text[stop-1]) {
			stop--
		}
		line := stop
		for line > 0 && text[line-1] != '\n' {
			line--
		}
		heading := slices.ContainsFunc(entities, func(entity Entity) bool {
			return entity.Type == "bold" && entity.Offset == line && entity.Offset+entity.Length == stop
		})
		if !heading {
			break
		}
		from = line
	}
	if from > 0 {
		return from
	}
	for at := window - 1; at > end; at-- {
		if spaceUnit(text[at]) {
			return at + 1
		}
	}
	return end
}

func splitEntities(entities []Entity, end int) (left, right []Entity) {
	left, right = []Entity{}, []Entity{}
	for _, entity := range entities {
		stop := entity.Offset + entity.Length
		if entity.Offset < end {
			head := entity
			head.Length = min(stop, end) - entity.Offset
			left = append(left, head)
		}
		if stop > end {
			entity.Offset = max(entity.Offset-end, 0)
			entity.Length = min(entity.Length, stop-end)
			right = append(right, entity)
		}
	}
	return left, right
}
