package markdown

import (
	"bufio"
	"bytes"
	"html"
	pathpkg "path"
	"strings"

	emojiast "github.com/yuin/goldmark-emoji/ast"
	"github.com/yuin/goldmark/ast"
	extensionast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	goldmarkhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
)

// SearchChunkKind classifies one searchable chunk by the semantic role of its
// content. The Goldmark AST node types stay inside this package: consumers see
// only these three roles.
type SearchChunkKind uint8

const (
	// SearchChunkHeading is a heading's own text (H1–H6).
	SearchChunkHeading SearchChunkKind = iota + 1
	// SearchChunkText is visible prose: paragraphs, list items, table rows
	// and blockquotes.
	SearchChunkText
	// SearchChunkCode includes fenced and indented code, including Mermaid
	// source and unsupported fence languages. Timeline events are prose.
	SearchChunkCode
)

// SearchChunk is one semantic unit of searchable document content. Text is the
// visible text: link and image destinations never enter it, while link text,
// image alt text and inline code do. HeadingID/HeadingText carry the section
// the chunk belongs to (its own heading for a heading chunk, the enclosing
// heading for everything else), so a matcher never has to map source
// positions back to sections. An empty HeadingID means "before the first
// anchored heading".
type SearchChunk struct {
	Kind        SearchChunkKind
	Text        string
	HeadingID   string
	HeadingText string
	TabID       string
}

// SearchProjection is the search-facing projection of one document. Title is
// the first-H1 fallback title (frontmatter preference stays with the caller
// via PreferredTitle); Chunks are the semantic units in document order. The
// projection is produced from the same single Goldmark parse that yields
// heading anchors, so a caller needing title, anchors and searchable content
// together never parses a document twice.
type SearchProjection struct {
	Title  string
	Chunks []SearchChunk
}

// ProjectForSearch parses source with the exact engine and heading-id context
// used for rendering, and projects the AST into searchable semantic chunks.
// Because the parser context is identical to Render's, chunk heading ids are
// byte-for-byte the rendered anchors — CJK slugs and duplicate -1/-2 suffixes
// included. Raw HTML blocks are deliberately not indexed in this first
// version; inline raw HTML markup is dropped by the text collector.
func ProjectForSearch(source []byte, sourcePath string) (SearchProjection, error) {
	normalized, err := normalizeSourcePath(sourcePath)
	if err != nil {
		return SearchProjection{}, err
	}
	engine := newEngine()
	context := parser.NewContext(parser.WithIDs(newGitHubIDs()))
	document := engine.Parser().Parse(text.NewReader(source), parser.WithContext(context))

	projection := SearchProjection{Chunks: []SearchChunk{}}
	// section carries the nearest anchored heading; every text and code chunk
	// that follows until the next heading inherits it.
	section := SearchChunk{}
	title := ""
	outerSection := SearchChunk{}
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if _, ok := node.(*TabItem); ok {
				section = outerSection
			}
			return ast.WalkContinue, nil
		}
		switch typed := node.(type) {
		case *TabItem:
			outerSection = section
			section.TabID = typed.ID
			projection.appendText(typed.Title, section)
		case *ast.Heading:
			headingText := normalizeTitle(inlineText(typed, source))
			id := headingAnchorID(typed)
			if headingText != "" {
				projection.Chunks = append(projection.Chunks, SearchChunk{
					Kind:        SearchChunkHeading,
					Text:        headingText,
					HeadingID:   id,
					HeadingText: headingText,
					TabID:       section.TabID,
				})
			}
			if id != "" {
				section = SearchChunk{
					Kind:        SearchChunkHeading,
					Text:        headingText,
					HeadingID:   id,
					HeadingText: headingText,
					TabID:       section.TabID,
				}
			}
			if typed.Level == 1 && title == "" {
				title = headingText
			}
			return ast.WalkSkipChildren, nil
		case *mathBlock:
			projection.appendText(string(typed.Lines().Value(source)), section)
			return ast.WalkSkipChildren, nil
		case *timelineEvent:
			projection.appendText(typed.when+" "+typed.title, section)
		case *ast.Paragraph, *ast.TextBlock, *extensionast.DefinitionTerm:
			// Terms hold inline children directly. Descriptions contain
			// ordinary blocks, so the walker handles them without duplication.
			projection.appendText(inlineText(node, source), section)
			return ast.WalkSkipChildren, nil
		case *extensionast.TableHeader, *extensionast.TableRow:
			// One chunk per row keeps cell context together in a snippet;
			// cell separators become spaces, exactly as in the rendered row.
			// The header row's cells hang directly off TableHeader — there is
			// no TableRow node for it.
			var builder strings.Builder
			for cell := typed.FirstChild(); cell != nil; cell = cell.NextSibling() {
				builder.WriteString(inlineText(cell, source))
				builder.WriteByte(' ')
			}
			projection.appendText(builder.String(), section)
			return ast.WalkSkipChildren, nil
		case *ast.FencedCodeBlock:
			if isTimeline(typed) {
				return ast.WalkContinue, nil
			}
			projection.appendCode(typed.Lines(), source, section)
			return ast.WalkSkipChildren, nil
		case *ast.CodeBlock:
			projection.appendCode(typed.Lines(), source, section)
			return ast.WalkSkipChildren, nil
		case *ast.HTMLBlock:
			// Raw HTML blocks are not indexed: the text-without-markup
			// extraction they would need is a separate projection step.
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})

	if title == "" {
		title = pathpkg.Base(normalized)
	}
	projection.Title = title
	return projection, nil
}

// appendText adds one prose chunk when its normalized text is non-empty.
func (projection *SearchProjection) appendText(raw string, section SearchChunk) {
	text := normalizeTitle(raw)
	if text == "" {
		return
	}
	projection.Chunks = append(projection.Chunks, SearchChunk{
		Kind:        SearchChunkText,
		Text:        text,
		HeadingID:   section.HeadingID,
		HeadingText: section.HeadingText,
		TabID:       section.TabID,
	})
}

// appendCode adds one code chunk from the block's own source lines.
func (projection *SearchProjection) appendCode(lines *text.Segments, source []byte, section SearchChunk) {
	var builder strings.Builder
	for i := 0; i < lines.Len(); i++ {
		segment := lines.At(i)
		builder.Write(segment.Value(source))
	}
	code := strings.TrimSpace(builder.String())
	if code == "" {
		return
	}
	projection.Chunks = append(projection.Chunks, SearchChunk{
		Kind:        SearchChunkCode,
		Text:        code,
		HeadingID:   section.HeadingID,
		HeadingText: section.HeadingText,
		TabID:       section.TabID,
	})
}

// inlineText collects visible text for titles, headings and search. Links and
// images contribute their labels, never their destinations. Custom leaf nodes
// must contribute the same text as their HTML renderers.
func inlineText(node ast.Node, source []byte) string {
	var builder strings.Builder
	// Use the renderer's single pass over escapes and entities. Resolving
	// them separately would decode the literal entity in \&amp; twice.
	var escaped bytes.Buffer
	var writer *bufio.Writer
	writeText := func(value []byte, raw bool) {
		if raw || bytes.IndexAny(value, "\\&\x00") < 0 {
			builder.Write(value)
			return
		}
		if writer == nil {
			writer = bufio.NewWriterSize(&escaped, 256)
		}
		escaped.Reset()
		goldmarkhtml.DefaultWriter.Write(writer, value)
		_ = writer.Flush()
		builder.WriteString(html.UnescapeString(escaped.String()))
	}
	_ = ast.Walk(node, func(current ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch typed := current.(type) {
		case *keysNode:
			for i, key := range typed.keys {
				if i > 0 {
					builder.WriteByte('+')
				}
				builder.WriteString(key.display)
			}
		case *criticInlineNode:
			if typed.kind == criticSubstitution {
				builder.Write(typed.old)
				builder.Write(typed.new)
			} else {
				builder.Write(typed.content)
			}
		case *mathInline:
			builder.Write(typed.segment.Value(source))
		case *ast.Text:
			writeText(typed.Segment.Value(source), typed.IsRaw())
			// Both break kinds separate the lines the reader sees; without
			// the space a hard break would glue its two words together.
			if typed.SoftLineBreak() || typed.HardLineBreak() {
				builder.WriteByte(' ')
			}
			return ast.WalkSkipChildren, nil
		case *ast.String:
			writeText(typed.Value, typed.IsRaw())
			return ast.WalkSkipChildren, nil
		case *ast.RawHTML:
			return ast.WalkSkipChildren, nil
		case *ast.AutoLink:
			builder.Write(typed.Label(source))
			return ast.WalkSkipChildren, nil
		case *emojiast.Emoji:
			// newEngine renders emoji as Unicode characters; the searched
			// text is the same characters the reader sees.
			builder.WriteString(string(typed.Value.Unicode))
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return builder.String()
}

// headingAnchorID returns the anchor id the parser context assigned to the
// heading, or "" when the heading carries none — the same extraction
// extractHeadings applies for the table of contents.
func headingAnchorID(heading *ast.Heading) string {
	rawID, ok := heading.AttributeString("id")
	if !ok {
		return ""
	}
	id, ok := rawID.([]byte)
	if !ok {
		return ""
	}
	return string(id)
}
