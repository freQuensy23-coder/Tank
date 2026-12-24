package testkit

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/store"
)

const administrator = "postgres"

var (
	dollarQuote = regexp.MustCompile(`^\$([A-Za-z_][A-Za-z0-9_]*)?\$`)
	variableUse = regexp.MustCompile(`^:(?:'(\w+)'|"(\w+)"|(\w+))`)
	wordEnd     = regexp.MustCompile(`\w$`)
	escapeStart = regexp.MustCompile(`(^|\W)[eE]$`)
)

func RunScript(t testing.TB, s *store.Store, text string) []string {
	t.Helper()
	ctx := Context(t)
	var conn *pgx.Conn
	connect := func(role string) error {
		target := AdminURL(t, s)
		switch role {
		case administrator:
		case serviceRole, agentRole, replayAgentRole:
			target = roleURL(t, databaseOf(s), role)
		default:
			return fmt.Errorf("the script connects as the unknown role %s", role)
		}
		next, err := pgx.Connect(ctx, target)
		if err != nil {
			return err
		}
		if conn != nil {
			closeAdmin(conn)
		}
		conn = next
		return nil
	}
	if err := connect(administrator); err != nil {
		t.Fatal(err)
	}
	defer func() { closeAdmin(conn) }()
	run := &script{
		variables: map[string]string{},
		connect:   connect,
		query:     func(sql string) (table, error) { return simpleQuery(ctx, conn, sql) },
	}
	if err := run.execute(text); err != nil {
		t.Fatalf("%v\nlast output: %s", err, strings.Join(run.output[max(0, len(run.output)-3):], "\n"))
	}
	return run.output
}

func simpleQuery(ctx context.Context, conn *pgx.Conn, sql string) (table, error) {
	results, err := conn.PgConn().Exec(ctx, sql).ReadAll()
	if err != nil || len(results) == 0 {
		return table{}, err
	}
	last := results[len(results)-1]
	var found table
	for _, field := range last.FieldDescriptions {
		found.columns = append(found.columns, field.Name)
	}
	found.rows = last.Rows
	return found, nil
}

type table struct {
	columns []string
	rows    [][][]byte
}

type script struct {
	variables map[string]string
	output    []string
	connect   func(role string) error
	query     func(sql string) (table, error)
}

func (s *script) execute(text string) error {
	var statement strings.Builder
	depth := 0
	for i := 0; i < len(text); {
		rest := text[i:]
		taken, written := 1, rest[:1]
		switch {
		case rest[0] == '\\':
			taken = through(rest, "\n")
			command := statement.String()
			used, err := s.meta(strings.TrimSpace(rest[1:taken]), command)
			if err != nil {
				return at(text, i, err)
			}
			written = "\n"
			if used {
				statement.Reset()
				depth = 0
			}
		case strings.HasPrefix(rest, "--"):
			taken, written = through(rest, "\n"), "\n"
		case strings.HasPrefix(rest, "/*"):
			taken, written = through(rest, "*/"), " "
		case strings.HasPrefix(rest, "::"):
			taken, written = 2, "::"
		case rest[0] == '\'':
			taken = 1 + literal(rest[1:], '\'', escapeStart.MatchString(statement.String()))
			written = rest[:taken]
		case rest[0] == '"':
			taken = 1 + literal(rest[1:], '"', false)
			written = rest[:taken]
		case rest[0] == '$':
			if tag := dollarQuote.FindString(rest); tag != "" && !wordEnd.MatchString(statement.String()) {
				taken = len(tag) + through(rest[len(tag):], tag)
				written = rest[:taken]
			}
		case rest[0] == ':':
			if used, value, known := s.variable(rest); known {
				taken, written = used, value
			}
		case rest[0] == '(':
			depth++
		case rest[0] == ')':
			depth--
		case rest[0] == ';' && depth == 0:
			found, err := s.query(statement.String())
			if err != nil {
				return at(text, i, err)
			}
			s.print(found)
			statement.Reset()
			written = ""
		}
		statement.WriteString(written)
		i += taken
	}
	if left := strings.TrimSpace(statement.String()); left != "" {
		return fmt.Errorf("the script ends inside the statement %s", left)
	}
	return nil
}

func (s *script) meta(line, statement string) (used bool, err error) {
	name, rest, _ := strings.Cut(line, " ")
	words, err := s.words(rest)
	if err != nil {
		return false, err
	}
	switch {
	case name == "pset":
		return false, nil
	case name == "echo":
		s.output = append(s.output, strings.Join(words, " "))
		return false, nil
	case name == "set" && len(words) > 0:
		s.variables[words[0]] = strings.Join(words[1:], "")
		return false, nil
	case name == "c" && len(words) == 2 && words[0] == "-":
		return false, s.connect(words[1])
	case name == "gset" && len(words) <= 1:
		return true, s.keep(statement, strings.Join(words, ""))
	}
	return false, fmt.Errorf(`the command \%s is not supported`, line)
}

func (s *script) keep(statement, prefix string) error {
	found, err := s.query(statement)
	if err != nil {
		return err
	}
	if len(found.rows) != 1 {
		return fmt.Errorf(`\gset needs one row, the statement gave %d`, len(found.rows))
	}
	for i, value := range found.rows[0] {
		if value == nil {
			delete(s.variables, prefix+found.columns[i])
			continue
		}
		s.variables[prefix+found.columns[i]] = string(value)
	}
	return nil
}

func (s *script) print(found table) {
	for _, row := range found.rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = string(cell)
		}
		s.output = append(s.output, strings.Join(cells, "|"))
	}
}

func (s *script) variable(text string) (length int, value string, known bool) {
	match := variableUse.FindStringSubmatch(text)
	if match == nil {
		return 0, "", false
	}
	value, known = s.variables[match[1]+match[2]+match[3]]
	switch {
	case match[1] != "":
		value = "'" + strings.ReplaceAll(value, "'", "''") + "'"
		if strings.Contains(value, `\`) {
			value = " E" + strings.ReplaceAll(value, `\`, `\\`)
		}
	case match[2] != "":
		value = quoted(value)
	}
	return len(match[0]), value, known
}

func (s *script) words(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	open := false
	for i := 0; i < len(text); {
		rest := text[i:]
		switch rest[0] {
		case ' ', '\t':
			if open {
				words = append(words, word.String())
				word.Reset()
				open = false
			}
			i++
			continue
		case '\'':
			end := 1 + literal(rest[1:], '\'', true)
			if end < 2 || rest[end-1] != '\'' {
				return nil, errors.New("a command has an unterminated quoted word")
			}
			word.WriteString(unquote(rest[1 : end-1]))
			i += end
		case ':':
			used, value, known := s.variable(rest)
			if !known {
				used, value = 1, ":"
			}
			word.WriteString(value)
			i += used
		default:
			word.WriteByte(rest[0])
			i++
		}
		open = true
	}
	if open {
		words = append(words, word.String())
	}
	return words, nil
}

func unquote(text string) string {
	return strings.NewReplacer("''", "'", `\n`, "\n", `\t`, "\t", `\\`, `\`, `\'`, "'").Replace(text)
}

func literal(text string, quote byte, escapes bool) int {
	for i := 0; i < len(text); i++ {
		switch {
		case escapes && text[i] == '\\':
			i++
		case text[i] == quote && i+1 < len(text) && text[i+1] == quote:
			i++
		case text[i] == quote:
			return i + 1
		}
	}
	return len(text)
}

func through(text, end string) int {
	if i := strings.Index(text, end); i >= 0 {
		return i + len(end)
	}
	return len(text)
}

func at(text string, offset int, err error) error {
	return fmt.Errorf("line %d: %w", 1+strings.Count(text[:offset], "\n"), err)
}
