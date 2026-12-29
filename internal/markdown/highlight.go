package markdown

import (
	"bytes"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	goldmarkhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

func init() {
	// Chroma's Markdown lexer looks up nested fence languages itself. Register
	// the same plain text it would emit on a miss, before any concurrent use.
	// Otherwise every nested example scans all filename patterns.
	for _, name := range []string{"mermaid", "timeline"} {
		lexers.Register(chroma.MustNewLexer(&chroma.Config{Name: name}, lexers.PlaintextRules))
	}
}

// Render timelines here and preserve escaped source for Mermaid and malformed
// timelines. Delegate other languages to the standard highlighter.
type fenceHighlighting struct{}

func (fenceHighlighting) Extend(engine goldmark.Markdown) {
	engine.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(fenceHighlighting{}, 200)))
}

type fenceFunc struct{ render renderer.NodeRendererFunc }

func (f *fenceFunc) Register(kind ast.NodeKind, render renderer.NodeRendererFunc) {
	if kind == ast.KindFencedCodeBlock {
		f.render = render
	}
}

func (fenceHighlighting) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	var plain, highlighted fenceFunc
	goldmarkhtml.NewRenderer().RegisterFuncs(&plain)
	highlighting.NewHTMLRenderer(
		highlighting.WithStyle("github"),
		highlighting.WithFormatOptions(html.WithClasses(true)),
	).RegisterFuncs(&highlighted)
	reg.Register(ast.KindFencedCodeBlock, func(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		block := node.(*ast.FencedCodeBlock)
		if isTimeline(block) {
			return renderTimeline(w, entering)
		}
		language := block.Language(source)
		if bytes.EqualFold(language, []byte("mermaid")) || bytes.Equal(language, []byte("timeline")) {
			return plain.render(w, source, node, entering)
		}
		return highlighted.render(w, source, node, entering)
	})
}
