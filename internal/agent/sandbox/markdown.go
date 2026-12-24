package sandbox

import (
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	maxDepth = 400
	maxCells = 1 << 18
)

var (
	dropped = map[atom.Atom]bool{
		atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true, atom.Svg: true,
		atom.Iframe: true, atom.Object: true, atom.Embed: true, atom.Canvas: true, atom.Nav: true,
		atom.Head: true, atom.Button: true, atom.Select: true, atom.Textarea: true,
	}
	blocks = map[atom.Atom]bool{
		atom.Address: true, atom.Article: true, atom.Aside: true, atom.Body: true, atom.Dd: true,
		atom.Details: true, atom.Dialog: true, atom.Div: true, atom.Dl: true, atom.Dt: true,
		atom.Fieldset: true, atom.Figcaption: true, atom.Figure: true, atom.Footer: true, atom.Form: true,
		atom.Header: true, atom.Html: true, atom.Main: true, atom.P: true, atom.Section: true,
		atom.Summary: true, atom.Caption: true,
	}
	spaces     = regexp.MustCompile(`[ \t\r\n\f]+`)
	blankLines = regexp.MustCompile(`\n{3,}`)
	lineEnds   = regexp.MustCompile(`[ \t]+\n`)
)

type writer struct {
	stop    func() bool
	stopped bool
}

type stoppable struct {
	io.Reader
	stop    func() bool
	stopped bool
}

func (s *stoppable) Read(p []byte) (int, error) {
	if s.stopped = s.stopped || s.stop(); s.stopped {
		return 0, io.ErrUnexpectedEOF
	}
	return s.Reader.Read(p)
}

func markdown(page string, stop func() bool) (text string, finished bool) {
	source := &stoppable{Reader: strings.NewReader(page), stop: stop}
	root, err := html.Parse(source)
	if err != nil {
		return page, !source.stopped
	}
	w := &writer{stop: stop}
	text = tidy(w.inside(root, 0))
	if title := pageTitle(root); title != "" && !strings.Contains(text, title) {
		text = strings.TrimSpace("# " + title + "\n\n" + text)
	}
	return text, !w.stopped
}

func tidy(text string) string {
	if strings.Contains(text, " \n") || strings.Contains(text, "\t\n") {
		text = lineEnds.ReplaceAllString(text, "\n")
	}
	if strings.Contains(text, "\n\n\n") {
		text = blankLines.ReplaceAllString(text, "\n\n")
	}
	return strings.Trim(text, "\n ")
}

func pageTitle(n *html.Node) string {
	if n.DataAtom == atom.Svg || n.DataAtom == atom.Body {
		return ""
	}
	if n.DataAtom == atom.Title {
		return flat(rawText(n, 0))
	}
	for child := range n.ChildNodes() {
		if title := pageTitle(child); title != "" {
			return title
		}
	}
	return ""
}

func flat(text string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(text, " "))
}

func rawText(n *html.Node, depth int) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	if depth > maxDepth {
		return ""
	}
	var out strings.Builder
	for child := range n.ChildNodes() {
		out.WriteString(rawText(child, depth+1))
	}
	if n.DataAtom == atom.Br {
		return "\n"
	}
	return out.String()
}

func attribute(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func (w *writer) inside(n *html.Node, depth int) string {
	if depth > maxDepth {
		return flat(rawText(n, 0))
	}
	var out strings.Builder
	for child := range n.ChildNodes() {
		if w.stopped = w.stopped || w.stop(); w.stopped {
			return ""
		}
		part := w.render(child, depth+1)
		if strings.HasPrefix(part, " ") && (out.Len() == 0 || strings.HasSuffix(out.String(), " ") || strings.HasSuffix(out.String(), "\n")) {
			part = strings.TrimLeft(part, " ")
		}
		out.WriteString(part)
	}
	return out.String()
}

func (w *writer) render(n *html.Node, depth int) string {
	switch n.Type {
	case html.TextNode:
		return spaces.ReplaceAllString(n.Data, " ")
	case html.ElementNode:
		return w.element(n, depth)
	case html.DocumentNode:
		return w.inside(n, depth)
	}
	return ""
}

func block(text string) string {
	text = tidy(text)
	if text == "" {
		return ""
	}
	return "\n\n" + text + "\n\n"
}

func (w *writer) element(n *html.Node, depth int) string {
	switch tag := n.DataAtom; {
	case dropped[tag]:
		return ""
	case blocks[tag]:
		return block(w.inside(n, depth))
	}
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		if title := flat(w.inside(n, depth)); title != "" {
			return "\n\n" + strings.Repeat("#", int(n.Data[1]-'0')) + " " + title + "\n\n"
		}
		return ""
	case atom.Br:
		return "\n"
	case atom.Hr:
		return "\n\n---\n\n"
	case atom.Pre:
		return "\n\n" + fence(rawText(n, 0)) + "\n\n"
	case atom.Blockquote:
		return block(prefixed(tidy(w.inside(n, depth)), "> ", "> "))
	case atom.Ul, atom.Ol, atom.Menu:
		return w.list(n, depth)
	case atom.Li:
		return block(w.inside(n, depth))
	case atom.Table:
		return w.table(n, depth)
	case atom.A:
		return w.link(n, depth)
	case atom.Img:
		return picture(n)
	case atom.Strong, atom.B:
		return wrapped(w.inside(n, depth), "**")
	case atom.Em, atom.I:
		return wrapped(w.inside(n, depth), "_")
	case atom.Code, atom.Kbd, atom.Samp:
		return wrapped(rawText(n, 0), "`")
	}
	return w.inside(n, depth)
}

func fence(code string) string {
	run, longest := 0, 2
	for i := range len(code) {
		if code[i] != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	mark := strings.Repeat("`", longest+1)
	return mark + "\n" + strings.Trim(code, "\n") + "\n" + mark
}

func prefixed(text, first, rest string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		prefix := rest
		if i == 0 {
			prefix = first
		}
		lines[i] = strings.TrimRight(prefix+line, " ")
	}
	return strings.Join(lines, "\n")
}

func (w *writer) list(n *html.Node, depth int) string {
	number := 1
	if start := attribute(n, "start"); start != "" {
		number = max(atoiOr(start, 1), 0)
	}
	var out strings.Builder
	for child := range n.ChildNodes() {
		text := tidy(w.render(child, depth+1))
		if text == "" {
			continue
		}
		mark := "- "
		if n.DataAtom == atom.Ol {
			mark = itoa(number) + ". "
			number++
		}
		out.WriteString("\n" + prefixed(text, mark, strings.Repeat(" ", len(mark))))
	}
	if out.Len() == 0 {
		return ""
	}
	gap := "\n"
	if n.Parent == nil || n.Parent.DataAtom != atom.Li {
		gap = "\n\n"
	}
	return gap + strings.TrimPrefix(out.String(), "\n") + gap
}

func (w *writer) link(n *html.Node, depth int) string {
	text, target := w.inside(n, depth), attribute(n, "href")
	label := flat(text)
	if label == "" || target == "" || strings.HasPrefix(strings.ToLower(target), "javascript:") {
		return text
	}
	if strings.Contains(text, "\n\n") {
		label = flat(strings.ReplaceAll(label, "#", ""))
	}
	return padding(text, "["+label+"]("+strings.ReplaceAll(target, " ", "%20")+")")
}

func picture(n *html.Node) string {
	source := attribute(n, "src")
	if source == "" || strings.HasPrefix(source, "data:") {
		return flat(attribute(n, "alt"))
	}
	return "![" + flat(attribute(n, "alt")) + "](" + source + ")"
}

func padding(original, made string) string {
	if strings.TrimLeft(original, " \n") != original {
		made = " " + made
	}
	if strings.TrimRight(original, " \n") != original {
		made += " "
	}
	return made
}

func wrapped(text, mark string) string {
	core := strings.TrimSpace(text)
	if core == "" || strings.Contains(core, "\n") {
		return text
	}
	return padding(text, mark+core+mark)
}

func (w *writer) table(n *html.Node, depth int) string {
	var rows [][]string
	var caption string
	var collect func(n *html.Node, depth int)
	collect = func(n *html.Node, depth int) {
		for child := range n.ChildNodes() {
			switch child.DataAtom {
			case atom.Tr:
				if cells := w.tableCells(child, depth); len(cells) > 0 {
					rows = append(rows, cells)
				}
			case atom.Thead, atom.Tbody, atom.Tfoot:
				collect(child, depth+1)
			case atom.Caption:
				caption = tidy(w.inside(child, depth+1))
			}
		}
	}
	collect(n, depth+1)
	width := 0
	for _, row := range rows {
		width = max(width, len(row))
	}
	if width == 0 {
		return block(caption)
	}
	if width == 1 {
		parts := []string{caption}
		for _, row := range rows {
			parts = append(parts, row[0])
		}
		return block(strings.Join(parts, "\n\n"))
	}
	var out strings.Builder
	out.WriteString(caption + "\n\n")
	padded := width <= maxCells/len(rows)
	for i, row := range rows {
		for padded && len(row) < width {
			row = append(row, "")
		}
		for j, cell := range row {
			row[j] = strings.ReplaceAll(flat(cell), "|", `\|`)
		}
		out.WriteString("| " + strings.Join(row, " | ") + " |\n")
		if i == 0 {
			out.WriteString("|" + strings.Repeat(" --- |", width) + "\n")
		}
	}
	return block(out.String())
}

func (w *writer) tableCells(row *html.Node, depth int) []string {
	var cells []string
	for child := range row.ChildNodes() {
		if child.DataAtom == atom.Td || child.DataAtom == atom.Th {
			cells = append(cells, tidy(w.inside(child, depth+1)))
		}
	}
	return cells
}
