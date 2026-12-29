package markdown

import (
	"strings"
	"testing"
)

func BenchmarkFenceRendering(b *testing.B) {
	diagram := "```mermaid\ngraph TD\n  A-->B\n```\n\n"
	nested := "````markdown\n" + diagram + "````\n\n"
	for _, test := range []struct{ name, source string }{
		{"plain", strings.Replace(diagram, "mermaid", "", 1)},
		{"go", "~~~go\nvar x = 42\n~~~\n\n"},
		{"unknown", strings.Replace(diagram, "mermaid", "m2h-test-unknown", 1)},
		{"mermaid", diagram},
		{"nested", nested},
		{"both", nested + diagram},
	} {
		b.Run(test.name, func(b *testing.B) {
			src := []byte(strings.Repeat(test.source, 20))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				got, err := Render(src, RenderOptions{URLMode: URLWeb, SourcePath: "example.md"})
				if err != nil {
					b.Fatal(err)
				}
				if (test.name == "mermaid" || test.name == "both") && strings.Count(got.Body, "class=\"language-mermaid\"") != 20 {
					b.Fatal("missing Mermaid code elements")
				}
			}
		})
	}
}

func TestMermaidFencesPreserveSourceAndHighlightExamples(t *testing.T) {
	t.Parallel()
	diagram := "~~~mermaid\ngraph TD\n A-->B[<p>&]\n~~~\n\n"
	nested := "~~~~markdown\n```mermaid\ngraph TD\n X-->Y\n```\n~~~~\n\n"
	goCode := "~~~go\nvar x = 42\n~~~\n\n"
	unknown := "~~~m2h-test-unknown\nA < B\n~~~\n"
	got, err := Render([]byte(diagram+nested+goCode+unknown), RenderOptions{SourcePath: "example.md"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<pre><code class=\"language-mermaid\">graph TD\n A--&gt;B[&lt;p&gt;&amp;]\n</code></pre>",
		"X--&gt;Y",
		"class=\"kd\">var",
		"<pre><code class=\"language-m2h-test-unknown\">A &lt; B\n</code></pre>",
	} {
		if !strings.Contains(got.Body, want) {
			t.Errorf("missing %q in %s", want, got.Body)
		}
	}
	if strings.Count(got.Body, "language-mermaid") != 1 || strings.Count(got.Body, "class=\"chroma\"") != 2 {
		t.Fatalf("unexpected fence handling: %s", got.Body)
	}
}
