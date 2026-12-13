// Package toon writes tool results as TOON (Token-Oriented Object Notation):
// "key: value" lines and CSV-style tables for uniform arrays. Multi-line
// text is not inlined; the field refers to a plain-text block appended after
// the document.
package toon

import (
	"fmt"
	"strconv"
	"strings"
)

type Doc struct {
	body   strings.Builder
	blocks strings.Builder
	nblock int
}

func (d *Doc) Field(key string, value any) {
	fmt.Fprintf(&d.body, "%s: %s\n", key, scalar(value))
}

// Table writes a uniform array as name[N]{cols}: followed by one row per item.
func (d *Doc) Table(name string, cols []string, rows [][]any) {
	if len(rows) == 0 {
		fmt.Fprintf(&d.body, "%s[0]:\n", name)
		return
	}
	fmt.Fprintf(&d.body, "%s[%d]{%s}:\n", name, len(rows), strings.Join(cols, ","))
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, v := range row {
			cells[i] = scalar(v)
		}
		d.body.WriteString("  " + strings.Join(cells, ",") + "\n")
	}
}

// Text returns the value to store for a piece of free text: the text itself
// when it fits on a line, otherwise a reference to a block headed by label.
func (d *Doc) Text(label, text string) string {
	if !strings.Contains(text, "\n") {
		return text
	}
	d.nblock++
	fmt.Fprintf(&d.blocks, "\n--- %d: %s ---\n%s\n", d.nblock, label, text)
	return fmt.Sprintf("<see text block %d>", d.nblock)
}

func (d *Doc) String() string {
	return strings.TrimRight(d.body.String()+d.blocks.String(), "\n")
}

func scalar(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case string:
		return quote(v)
	case int:
		return strconv.Itoa(v)
	case bool:
		return strconv.FormatBool(v)
	}
	return quote(fmt.Sprint(v))
}

// quote leaves a string bare unless that would change how it parses.
func quote(s string) string {
	if !needsQuote(s) {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

func needsQuote(s string) bool {
	if s == "" || s != strings.TrimSpace(s) || s[0] == '-' {
		return true
	}
	switch s {
	case "true", "false", "null":
		return true
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return true
	}
	return strings.ContainsAny(s, ",:\"\\[]{}\n\r\t")
}
