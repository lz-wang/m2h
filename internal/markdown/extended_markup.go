package markdown

import (
	"bytes"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// markupKind selects the HTML tag for a markupNode.
type markupKind uint8

const (
	markupMark markupKind = iota
	markupInsert
	markupSuperscript
)

// KindMarkup is shared by mark, insertion and superscript nodes.
var KindMarkup = ast.NewNodeKind("Markup")

// Goldmark parses nested inline markup inside ==...== and ^^...^^.
// A superscript has a single text child.
type markupNode struct {
	ast.BaseInline
	Markup markupKind
}

// Dump implements ast.Node.Dump.
func (n *markupNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

// Kind implements ast.Node.Kind.
func (n *markupNode) Kind() ast.NodeKind { return KindMarkup }

// markupDelimiterProcessor implements parser.DelimiterProcessor for a single
// trigger byte. Two instances exist: '=' for mark and '^' for insert.
type markupDelimiterProcessor struct {
	char byte
	kind markupKind
}

func (p *markupDelimiterProcessor) IsDelimiter(b byte) bool { return b == p.char }

func (p *markupDelimiterProcessor) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char
}

func (p *markupDelimiterProcessor) OnMatch(_ int) ast.Node {
	return &markupNode{Markup: p.kind}
}

// markupParser handles a single caret separately from paired delimiters.
type markupParser struct {
	char      byte
	processor parser.DelimiterProcessor
}

// newMarkupParser returns an InlineParser for the given trigger byte and
// resulting markup kind.
func newMarkupParser(char byte, kind markupKind) parser.InlineParser {
	return &markupParser{char: char, processor: &markupDelimiterProcessor{char: char, kind: kind}}
}

func (p *markupParser) Trigger() []byte { return []byte{p.char} }

func (p *markupParser) Parse(_ ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	// Goldmark retries at the next byte after a failed match. Never split
	// longer runs into shorter delimiters or scan the same run repeatedly.
	if before == rune(p.char) {
		return nil
	}
	line, segment := block.PeekLine()
	if p.char == '^' && !bytes.HasPrefix(line, []byte("^^")) {
		return parseSuperscript(block, line, segment)
	}

	delimiter := parser.ScanDelimiter(line, before, 2, p.processor)
	if delimiter == nil || delimiter.OriginalLength != 2 {
		return nil
	}

	delimiter.Segment = segment.WithStop(segment.Start + 2)
	block.Advance(2)
	pc.PushDelimiter(delimiter)
	return delimiter
}

func (*markupParser) CloseBlock(ast.Node, parser.Context) {}

// A superscript is a single text token. Never consume part of an insertion,
// a link, a code span, math, an HTML tag or an escaped closing caret.
func parseSuperscript(block text.Reader, line []byte, segment text.Segment) ast.Node {
	end := 1 + bytes.IndexAny(line[1:], "^[]`$<>\\")
	if end <= 1 || line[end] != '^' || (end+1 < len(line) && line[end+1] == '^') {
		return nil
	}
	if bytes.IndexFunc(line[1:end], unicode.IsSpace) >= 0 {
		return nil
	}
	// A bare [^label^] is a footnote reference even when the definition
	// is missing. Explicit link and image labels may contain superscript.
	tail := line[end+1:]
	if block.PrecendingCharacter() == '[' && len(tail) > 0 && tail[0] == ']' &&
		(len(tail) == 1 || (tail[1] != '(' && tail[1] != '[')) {
		return nil
	}
	node := &markupNode{Markup: markupSuperscript}
	node.AppendChild(node, ast.NewTextSegment(text.NewSegment(segment.Start+1, segment.Start+end)))
	block.Advance(end + 1)
	return node
}

// Goldmark renders the wrapped text between the open and close tags.
func renderMarkup(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		n := node.(*markupNode)
		switch n.Markup {
		case markupMark:
			_, _ = w.WriteString("</mark>")
		case markupInsert:
			_, _ = w.WriteString("</ins>")
		case markupSuperscript:
			_, _ = w.WriteString("</sup>")
		}
		return ast.WalkContinue, nil
	}
	n := node.(*markupNode)
	switch n.Markup {
	case markupMark:
		_, _ = w.WriteString("<mark>")
	case markupInsert:
		_, _ = w.WriteString("<ins>")
	case markupSuperscript:
		_, _ = w.WriteString("<sup>")
	}
	return ast.WalkContinue, nil
}

// ExtendedMarkupExtension adds m2h's extra inline and block markup on top of
// GFM: ==mark==, ^^insert^^, ^superscript^, badges, Critic and ++keys++. Convert
// and Web preview both pick it up automatically because they share newEngine.
var ExtendedMarkupExtension goldmark.Extender = &extendedMarkupExtension{}

type extendedMarkupExtension struct{}

func (e *extendedMarkupExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(
		util.Prioritized(newMarkupParser('=', markupMark), 500),
		util.Prioritized(newMarkupParser('^', markupInsert), 500),
		util.Prioritized(newCriticInlineParser(), 200),
		util.Prioritized(newKeysParser(), 500),
		util.Prioritized(&badgeParser{}, 500),
	), parser.WithBlockParsers(
		util.Prioritized(newCriticBlockParser(), 650),
	))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&extendedMarkupHTMLRenderer{}, 500),
	))
}

// extendedMarkupHTMLRenderer renders every node kind introduced by
// ExtendedMarkupExtension. Capabilities added in later phases (Critic, Keys)
// register their render funcs here too.
type extendedMarkupHTMLRenderer struct{}

func (r *extendedMarkupHTMLRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindMarkup, renderMarkup)
	reg.Register(KindCriticInline, renderCriticInline)
	reg.Register(KindCriticBlock, renderCriticBlock)
	reg.Register(KindKeys, renderKeys)
	reg.Register(kindBadge, renderBadge)
}
