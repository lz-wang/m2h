package markdown

import (
	"bytes"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var kindBadge = ast.NewNodeKind("Badge")

type badgeNode struct {
	ast.BaseInline
	color string
}

func (*badgeNode) Kind() ast.NodeKind { return kindBadge }

func (n *badgeNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"Color": n.color}, nil)
}

type badgeParser struct{}

func (*badgeParser) Trigger() []byte { return []byte{':'} }

// Parse :badge[label] with an optional {color=name}. Leave the reader in
// place on failure so emoji and ordinary Markdown links still work.
func (*badgeParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	const prefix = ":badge["
	line, segment := block.PeekLine()
	rest, ok := bytes.CutPrefix(line, []byte(prefix))
	if !ok {
		return nil
	}
	labelEnd := badgeLabelEnd(rest)
	if labelEnd <= 0 || len(bytes.TrimSpace(rest[:labelEnd])) == 0 {
		return nil
	}

	end := len(prefix) + labelEnd + 1
	color, size := badgeColor(line[end:])
	if color == "" {
		return nil
	}

	// A text child gives headings, search and image alt text the label alone.
	node := &badgeNode{color: color}
	start := segment.Start + len(prefix)
	node.AppendChild(node, ast.NewTextSegment(text.NewSegment(start, start+labelEnd)))
	block.Advance(end + size)
	return node
}

// Skip escaped brackets and backslash pairs. An unescaped opening bracket
// belongs to ordinary Markdown, which can contain nested labels.
func badgeLabelEnd(rest []byte) int {
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\\':
			i++
		case '[':
			return -1
		case ']':
			return i
		}
	}
	return -1
}

// Only the listed colors can enter the HTML class. Reject link suffixes
// and malformed attributes instead of consuming just the label.
func badgeColor(suffix []byte) (string, int) {
	if len(suffix) == 0 {
		return "gray", 0
	}
	switch suffix[0] {
	case '(', '[':
		return "", 0
	case '{':
		const prefix = "{color="
		value, ok := bytes.CutPrefix(suffix, []byte(prefix))
		if !ok {
			return "", 0
		}
		end := bytes.IndexAny(value, "{}")
		if end < 0 || value[end] != '}' {
			return "", 0
		}
		switch color := string(value[:end]); color {
		case "gray", "blue", "green", "yellow", "orange", "red", "purple", "cyan":
			return color, len(prefix) + end + 1
		}
		return "", 0
	}
	return "gray", 0
}

func (*badgeParser) CloseBlock(ast.Node, parser.Context) {}

func renderBadge(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString(`<span class="m2h-badge m2h-badge-` + node.(*badgeNode).color + `">`)
	} else {
		_, _ = w.WriteString("</span>")
	}
	return ast.WalkContinue, nil
}
