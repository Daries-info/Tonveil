package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"

	"golang.org/x/term"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// line reads a line from stdin; at its end the answer is empty.
func (c *cli) line() string {
	line, err := c.in.ReadString('\n')
	c.ended = c.ended || err != nil
	return strings.TrimRight(line, "\r\n")
}

// ask shows a question and returns the answer.
func (c *cli) ask(key i18n.Key, args ...any) string {
	fmt.Fprint(c.info, c.text(key, args...))
	return strings.TrimSpace(c.line())
}

// confirm is true only if the answer is yes.
func (c *cli) confirm(key i18n.Key, args ...any) bool {
	switch strings.ToLower(c.ask(key, args...)) {
	case "y", "yes", "j", "ja":
		return true
	}
	return false
}

// secret reads without showing what is typed; without a terminal it takes a
// line from stdin. Secrets are never taken from the command line.
func (c *cli) secret(key i18n.Key, args ...any) (string, error) {
	fmt.Fprint(c.info, c.text(key, args...))
	if f, ok := c.stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		typed, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(c.info)
		return string(typed), err
	}
	return c.line(), nil
}

// newSecret asks twice on a terminal, so a slip does not lock anybody out.
func (c *cli) newSecret(key i18n.Key, args ...any) (string, error) {
	first, err := c.secret(key, args...)
	if err != nil {
		return "", err
	}
	if f, ok := c.stdin.(*os.File); !ok || !term.IsTerminal(int(f.Fd())) {
		return first, nil
	}
	again, err := c.secret(i18n.CtlRepeat)
	if err != nil {
		return "", err
	}
	if again != first {
		return "", fail(i18n.CtlMismatch)
	}
	return first, nil
}

// content is the content of a file, or of stdin for "-".
func (c *cli) content(file string) ([]byte, error) {
	if file == "-" {
		return io.ReadAll(c.in)
	}
	return os.ReadFile(file)
}

// secretFile is a secret kept in a file, without the line break at its end.
func (c *cli) secretFile(file string) (string, error) {
	if file == "-" {
		return c.line(), nil
	}
	data, err := os.ReadFile(file)
	return strings.TrimRight(string(data), "\r\n"), err
}

// clean keeps text from a server from steering the terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return ' '
		}
		return r
	}, s)
}

// format shows one value in a table or a list of fields.
func format(v any) string {
	switch v := v.(type) {
	case nil:
		return "-"
	case string:
		return clean(v)
	case json.Number:
		return v.String()
	case bool:
		return fmt.Sprint(v)
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			if _, nested := item.(map[string]any); nested {
				data, _ := json.Marshal(v)
				return clean(string(data))
			}
			parts[i] = format(item)
		}
		if len(parts) == 0 {
			return "-"
		}
		return strings.Join(parts, ",")
	}
	data, _ := json.Marshal(v)
	return clean(string(data))
}

// table prints rows under the names of their fields.
func (c *cli) table(rows []map[string]any, columns []string) {
	w := tabwriter.NewWriter(c.out, 2, 4, 2, ' ', 0)
	fmt.Fprintln(w, strings.ToUpper(strings.Join(columns, "\t")))
	for _, row := range rows {
		cells := make([]string, len(columns))
		for i, name := range columns {
			cells[i] = format(row[name])
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
	_ = w.Flush()
}

// fields prints one object, its identity first.
func (c *cli) fields(object map[string]any) {
	names := make([]string, 0, len(object))
	for name := range object {
		names = append(names, name)
	}
	rank := func(name string) int {
		if i := slices.Index([]string{"id", "name", "username"}, name); i >= 0 {
			return i
		}
		return 10
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	w := tabwriter.NewWriter(c.out, 2, 4, 2, ' ', 0)
	for _, name := range names {
		if nested, ok := object[name].(map[string]any); ok {
			inner := make([]string, 0, len(nested))
			for key := range nested {
				inner = append(inner, key)
			}
			slices.Sort(inner)
			for _, key := range inner {
				fmt.Fprintf(w, "%s.%s\t%s\n", name, key, format(nested[key]))
			}
			continue
		}
		fmt.Fprintf(w, "%s\t%s\n", name, format(object[name]))
	}
	_ = w.Flush()
}

// raw prints an answer as JSON.
func (c *cli) raw(data []byte) {
	var indented bytes.Buffer
	if json.Indent(&indented, bytes.TrimSpace(data), "", "  ") != nil {
		indented.Reset()
		indented.Write(data)
	}
	fmt.Fprintln(c.out, indented.String())
}

// print shows an answer: a list as a table with the given columns, anything
// else field by field. Nothing is printed for an empty answer.
func (c *cli) print(data []byte, columns []string) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if c.json {
		c.raw(data)
		return nil
	}
	var object map[string]any
	if err := decodeJSON(data, &object); err != nil {
		return errors.Join(fail(i18n.CtlUnreadable), err)
	}
	items, list := object["items"].([]any)
	if !list || columns == nil {
		c.fields(object)
		return nil
	}
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if row, ok := item.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	c.table(rows, columns)
	return nil
}
