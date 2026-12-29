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
	// Otherwise every nested Mermaid example scans all filename patterns.
	lexers.Register(chroma.MustNewLexer(&chroma.Config{Name: "mermaid"}, lexers.PlaintextRules))
}

// Top-level Mermaid fences must retain Goldmark's original escaped code and
// language class for the browser and HTML export. Delegate everything else
// to the standard highlighter, including its line number and style options.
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
		if bytes.EqualFold(node.(*ast.FencedCodeBlock).Language(source), []byte("mermaid")) {
			return plain.render(w, source, node, entering)
		}
		return highlighted.render(w, source, node, entering)
	})
}
