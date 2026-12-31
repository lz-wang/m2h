package kb

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/workspace"
)

var keyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func Edit(data []byte, c Input) ([]byte, error) {
	content := []byte(*c.Content)
	switch c.Mode {
	case "append":
		return bytes.Join([][]byte{data, content}, nil), nil
	case "replace":
		old := []byte(c.Target)
		if bytes.Count(data, old) != 1 {
			return nil, errors.New("replacement must match exactly once")
		}
		return bytes.Replace(data, old, content, 1), nil
	case "section":
		_, start, end, err := workspace.Extract(data, c.Target, "")
		if err != nil {
			return nil, err
		}
		lines := bytes.SplitAfter(data, []byte("\n"))
		if end < len(lines) && len(lines[end]) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
			return nil, errors.New("end the replacement section with a newline")
		}
		return bytes.Join([][]byte{bytes.Join(lines[:start-1], nil), content, bytes.Join(lines[end:], nil)}, nil), nil
	case "set":
		return setField(data, c.Target, *c.Content)
	}
	return nil, errors.New("unknown edit mode")
}

// Update only one simple scalar line. Refuse edits which would reformat
// nested values or discard comments and other source-level information.
func setField(data []byte, key, value string) ([]byte, error) {
	body, meta, err := markdown.ParseFrontMatter(data)
	if err != nil {
		return nil, err
	}
	nl := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		nl = "\r\n"
	}
	field := key + ": " + strconv.Quote(value)
	if meta == nil {
		return append([]byte("---"+nl+field+nl+"---"+nl), data...), nil
	}
	prefix := string(data[:len(data)-len(body)])
	lines := strings.SplitAfter(prefix, "\n")
	raw := prefix[len(lines[0]):]
	closeAt := strings.LastIndex(raw, "---")
	if closeAt < 0 {
		return nil, errors.New("missing YAML delimiter")
	}
	var doc yaml.Node
	if err = yaml.Unmarshal([]byte(raw[:closeAt]), &doc); err != nil {
		return nil, err
	}
	found := false
	if len(doc.Content) > 0 {
		root := doc.Content[0]
		if root.Style&yaml.FlowStyle != 0 {
			return nil, errors.New("edit block-style frontmatter only")
		}
		for i := 0; i+1 < len(root.Content); i += 2 {
			k, v := root.Content[i], root.Content[i+1]
			if k.Value != key {
				continue
			}
			if found || v.Kind != yaml.ScalarNode || k.Line != v.Line || v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || k.Column != 1 || v.Anchor != "" {
				return nil, errors.New("field must be a unique single-line scalar")
			}
			found = true
			if v.LineComment != "" {
				field += " " + v.LineComment
			}
			lines[k.Line] = field + nl
		}
	}
	if found {
		prefix = strings.Join(lines, "")
	} else {
		prefix = lines[0] + field + nl + prefix[len(lines[0]):]
	}
	updated := append([]byte(prefix), body...)
	_, after, e := markdown.ParseFrontMatter(updated)
	if e != nil || after == nil {
		return nil, errors.New("invalid updated frontmatter")
	}
	for _, entry := range after.Entries {
		if entry.Key == key && entry.Value == value {
			return updated, nil
		}
	}
	return nil, errors.New("could not preserve field value")
}

// Diff emits a single, exact hunk after removing common prefix and suffix
// lines. Its memory and runtime are linear even for highly repetitive text.
func Diff(name, from, to string, a, b []byte) string {
	if bytes.Equal(a, b) {
		return ""
	}
	x, y := strings.SplitAfter(string(a), "\n"), strings.SplitAfter(string(b), "\n")
	if x[len(x)-1] == "" {
		x = x[:len(x)-1]
	}
	if y[len(y)-1] == "" {
		y = y[:len(y)-1]
	}
	offset := 0
	for len(x) > 0 && len(y) > 0 && x[0] == y[0] {
		x = x[1:]
		y = y[1:]
		offset++
	}
	for len(x) > 0 && len(y) > 0 && x[len(x)-1] == y[len(y)-1] {
		x = x[:len(x)-1]
		y = y[:len(y)-1]
	}
	var out strings.Builder
	extent := func(n int) string {
		start := offset + 1
		if n == 0 {
			start--
		}
		return fmt.Sprintf("%d,%d", start, n)
	}
	fmt.Fprintf(&out, "--- %s\t%s\n+++ %s\t%s\n@@ -%s +%s @@\n", path.Clean(name), from, path.Clean(name), to, extent(len(x)), extent(len(y)))
	for i, lines := range [][]string{x, y} {
		for _, line := range lines {
			out.WriteByte("-+"[i])
			out.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return out.String()
}
