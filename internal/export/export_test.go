package export

import (
	"bytes"
	"context"
	"html"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/lz-wang/m2h/internal/markdown"
)

func writeFixture(t *testing.T, root, relative, contents string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func defaultOptions(input string) Options {
	return Options{
		Input: input,
		Mode:  markdown.ModeAuto,
		Width: markdown.WidthStandard,
	}
}

func TestRunExportsSingleFileToDefaultAndExplicitOutput(t *testing.T) {
	root := t.TempDir()
	source := writeFixture(t, root, "guide.md", "# Guide\n\n[Next](next.md)")
	writeFixture(t, root, "next.md", "# Next")

	result, err := Run(context.Background(), defaultOptions(source))
	if err != nil {
		t.Fatal(err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := result.Output, filepath.Join(resolvedRoot, "guide.html"); got != want {
		t.Fatalf("default output = %q, want %q", got, want)
	}
	defaultHTML, err := os.ReadFile(filepath.Join(root, "guide.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<!doctype html>", "<title>Guide</title>", `href="next.md"`, `class="markdown-body"`, `class="m2h-mode-auto"`, `data-width="standard"`} {
		if !bytes.Contains(defaultHTML, []byte(want)) {
			t.Errorf("default output does not contain %q", want)
		}
	}

	// Output is a filename in the source directory — the exported HTML keeps
	// referencing the source tree's images and links.
	options := defaultOptions(source)
	options.Output = "index.html"
	options.Mode = markdown.ModeDark
	named, err := Run(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := named.Output, filepath.Join(resolvedRoot, "index.html"); got != want {
		t.Fatalf("named output = %q, want %q", got, want)
	}
	namedHTML, err := os.ReadFile(filepath.Join(root, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(namedHTML, []byte(`class="m2h-mode-dark"`)) {
		t.Fatal("named output did not use dark mode")
	}
}

func TestRunRejectsDirectoryInput(t *testing.T) {
	source := t.TempDir()
	writeFixture(t, source, "guide.md", "# Guide")

	_, err := Run(context.Background(), defaultOptions(source))
	if err == nil || !strings.Contains(err.Error(), "export requires a Markdown file") {
		t.Fatalf("Run() error = %v, want Markdown-file requirement", err)
	}
	if _, err := os.Stat(filepath.Join(source, "guide.html")); !os.IsNotExist(err) {
		t.Fatal("directory input produced output")
	}
}

func TestRunRequiresForceToOverwrite(t *testing.T) {
	root := t.TempDir()
	source := writeFixture(t, root, "guide.md", "# Guide")
	target := filepath.Join(root, "guide.html")

	if err := os.WriteFile(target, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), defaultOptions(source))
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("Run() error = %v, want already-exists error", err)
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "existing" {
		t.Fatalf("rejected run overwrote output: %q", contents)
	}

	options := defaultOptions(source)
	options.Force = true
	if _, err := Run(context.Background(), options); err != nil {
		t.Fatalf("Run(--force) returned error: %v", err)
	}
	contents, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(contents, []byte("<title>Guide</title>")) {
		t.Fatal("--force did not replace the output HTML")
	}
}

func TestRunRejectsInvalidInputAndOutputTypes(t *testing.T) {
	root := t.TempDir()
	markdownFile := writeFixture(t, root, "guide.md", "# Guide")
	textFile := writeFixture(t, root, "guide.txt", "text")

	tests := []struct {
		name    string
		options Options
		want    string
	}{
		{name: "missing input option", options: Options{Mode: markdown.ModeAuto}, want: "input path is required"},
		{name: "non Markdown file", options: defaultOptions(textFile), want: "export requires a Markdown file"},
		{name: "same output", options: func() Options { options := defaultOptions(markdownFile); options.Output = "guide.md"; return options }(), want: "output conflicts with input"},
		{name: "output subdirectory", options: func() Options {
			options := defaultOptions(markdownFile)
			options.Output = "public/index.html"
			return options
		}(), want: "must be a plain filename, not a path"},
		{name: "output escapes directory", options: func() Options {
			options := defaultOptions(markdownFile)
			options.Output = "../guide.html"
			return options
		}(), want: "must be a plain filename, not a path"},
		{name: "absolute output", options: func() Options {
			options := defaultOptions(markdownFile)
			options.Output = "/tmp/guide.html"
			return options
		}(), want: "must be a plain filename, not a path"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if _, err := Run(context.Background(), test.options); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Run() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestRunValidatesOptionsBeforeInputAccess(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, options := range []Options{
		{Input: missing, Mode: "sepia"},
		{Input: missing, Mode: markdown.ModeAuto, Width: "narrow"},
	} {
		if _, err := Run(context.Background(), options); err == nil || strings.Contains(err.Error(), "missing") {
			t.Fatalf("Run() error = %v, want option error before input error", err)
		}
	}
}

func TestRunResolvesSymlinkedInput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary on Windows")
	}
	source := t.TempDir()
	writeFixture(t, source, "real.md", "# Real")
	alias := filepath.Join(source, "alias.md")
	if err := os.Symlink(filepath.Join(source, "real.md"), alias); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), defaultOptions(alias)); err != nil {
		t.Fatal(err)
	}
	// The input symlink is resolved to its target, so the HTML lands beside
	// the real file, not the alias.
	if _, err := os.Stat(filepath.Join(source, "real.html")); err != nil {
		t.Fatalf("real.html missing: %v", err)
	}
}

func TestRunHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := writeFixture(t, t.TempDir(), "guide.md", "# Guide")
	if _, err := Run(ctx, defaultOptions(source)); err == nil {
		t.Fatal("Run() ignored cancellation")
	}
}

func TestWriteAtomicReturnsErrorsAndCleansTemporaryFiles(t *testing.T) {
	root := t.TempDir()
	blocker := writeFixture(t, root, "blocker", "file")
	existingDirectory := filepath.Join(root, "existing")
	if err := os.Mkdir(existingDirectory, 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		run  func() error
	}{
		{name: "write parent is file", run: func() error { return writeAtomic(filepath.Join(blocker, "child"), []byte("data"), 0o644) }},
		{name: "write destination is directory", run: func() error { return writeAtomic(existingDirectory, []byte("data"), 0o644) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if err := test.run(); err == nil {
				t.Fatal("helper succeeded, want error")
			}
		})
	}

	matches, err := filepath.Glob(filepath.Join(root, ".m2h-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files were not cleaned: %v", matches)
	}
}

func TestExportReportsReadAndWritePermissionErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission semantics differ on Windows")
	}

	t.Run("source unreadable", func(t *testing.T) {
		source := writeFixture(t, t.TempDir(), "guide.md", "# Guide")
		if err := os.Chmod(source, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(source, 0o644) })
		if _, err := Run(context.Background(), defaultOptions(source)); err == nil || !strings.Contains(err.Error(), "read Markdown") {
			t.Fatalf("Run() error = %v, want read error", err)
		}
	})

	t.Run("source directory unwritable", func(t *testing.T) {
		root := t.TempDir()
		source := writeFixture(t, root, "guide.md", "# Guide")
		if err := os.Chmod(root, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
		if _, err := Run(context.Background(), defaultOptions(source)); err == nil || !strings.Contains(err.Error(), "write HTML") {
			t.Fatalf("Run() error = %v, want write error", err)
		}
	})
}

func TestRunReportsMissingInput(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := Run(context.Background(), defaultOptions(missing)); err == nil || !strings.Contains(err.Error(), "input") {
		t.Fatalf("Run() error = %v, want missing input error", err)
	}
}

func TestRunExportPreservesRichContent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := writeFixture(t, root, "guide.md",
		"# Guide\n\nInline $E = mc^2$ here.\n\n```mermaid\nflowchart LR\n    A-->B\n```\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n")
	if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
		t.Fatal(err)
	}

	html, err := os.ReadFile(filepath.Join(root, "guide.html"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(html)
	for _, want := range []string{
		`class="language-mermaid"`,
		"$E = mc^2$",
		`<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/katex@0.18.4/dist/katex.min.css">`,
		`<script src="https://cdn.jsdelivr.net/npm/katex@0.18.4/dist/katex.min.js"></script>`,
		`<script src="https://cdn.jsdelivr.net/npm/katex@0.18.4/dist/contrib/auto-render.min.js"></script>`,
		`<script src="https://cdn.jsdelivr.net/npm/mermaid@12.2.0/dist/mermaid.min.js"></script>`,
		`<script src="https://cdn.jsdelivr.net/npm/tablesort@5.3.0/dist/tablesort.min.js"></script>`,
		`<script type="module">`,
		"export function enhanceSortableTables(",
		"renderMathInElement",
		`var LITERAL_DOLLAR_CLASS = "m2h-literal-dollar"`,
		"protectLiteralDollars(root)",
		"ignoredClasses: [LITERAL_DOLLAR_CLASS]",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("export output missing %q", want)
		}
	}
	for _, unwanted := range []string{
		"data:font/woff2",
		`src="data:`,
		`.m2h/`,
		// Export loads only the Tablesort core from the CDN; the typed
		// comparators the WebUI embeds stay Web-only, so no comparator URL
		// (the pre-simplification dist/tablesort.date.js was invalid anyway —
		// upstream ships comparators under dist/sorts/) may appear.
		"tablesort.date",
		"tablesort.dotsep",
		"tablesort.filesize",
		"tablesort.monthname",
		"tablesort.number",
		"dist/sorts",
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("CDN output unexpectedly embeds %q", unwanted)
		}
	}
}

func TestRunExportWithoutRichContentStaysLean(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := writeFixture(t, root, "guide.md", "# Guide\n\nPlain paragraph.\n\n```go\nfmt.Println(1)\n```\n")
	if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
		t.Fatal(err)
	}

	html, err := os.ReadFile(filepath.Join(root, "guide.html"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(html)
	if !strings.Contains(body, "renderMathInElement") {
		t.Errorf("plain document missing the bootstrap enhancer")
	}
	if strings.Contains(body, "cdn.jsdelivr.net") {
		t.Errorf("plain document unexpectedly loads CDN runtimes")
	}
	if strings.Contains(body, "export function enhanceSortableTables(") {
		t.Error("plain document unexpectedly embeds the table sorting module")
	}
}

func TestRunExportWritesOnlyTheHTMLFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := writeFixture(t, root, "guide.md", "# Guide\n\n$E=mc^2$")
	if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		if entry.Name() != "guide.md" {
			names = append(names, entry.Name())
		}
	}
	if !reflect.DeepEqual(names, []string{"guide.html"}) {
		t.Fatalf("export wrote extra files: %v", names)
	}
}

func TestRunExportKeepsImageReferences(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, root, "img/diagram.png", "\x89PNG\r\n\x1a\nfake-image-bytes")
	source := writeFixture(t, root, "guide.md", "# Guide\n\n![Diagram](img/diagram.png)\n\n![Remote](https://example.com/x.png)\n\n![Missing](img/nope.png)\n")
	if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
		t.Fatal(err)
	}

	html, err := os.ReadFile(filepath.Join(root, "guide.html"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(html)
	// Local, remote, and missing images all keep their original references —
	// the HTML relies on the files staying where the Markdown found them.
	for _, keep := range []string{`src="img/diagram.png"`, `src="https://example.com/x.png"`, `src="img/nope.png"`} {
		if !strings.Contains(body, keep) {
			t.Errorf("output missing preserved reference %q", keep)
		}
	}
	if strings.Contains(body, "base64") {
		t.Errorf("images should not be embedded: %s", body)
	}
}

func TestRunExportPreservesRemovedRendererCode(t *testing.T) {
	t.Parallel()
	for _, item := range []struct{ language, source string }{
		{"vega-lite", `{"mark":"bar"}`},
		{"vegalite", `{ not valid JSON`},
		{"mermaid", " \nzenuml\nAlice->Bob: Hello"},
		{"zenuml", "Alice->Bob: Hello"},
	} {
		t.Run(item.language, func(t *testing.T) {
			root := t.TempDir()
			source := writeFixture(t, root, "removed.md", "# Removed\n\n```"+item.language+"\n"+item.source+"\n```\n")
			if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile(filepath.Join(root, "removed.html"))
			if err != nil {
				t.Fatal(err)
			}
			body := string(output)
			want := `<pre><code class="language-` + item.language + `">` + strings.ReplaceAll(html.EscapeString(item.source), "&#34;", "&quot;") + "\n</code></pre>"
			if !strings.Contains(body, want) {
				t.Errorf("export lost original code: want %q", want)
			}
			for _, unwanted := range []string{"vega@", "vega-lite@", "vega-embed@", "mermaid-zenuml@", "registerExternalDiagrams", "vegaEmbed"} {
				if strings.Contains(body, unwanted) {
					t.Errorf("export contains removed runtime %q", unwanted)
				}
			}
		})
	}
}

func TestRunExportLoadsMermaidOnlyForRenderableBlocks(t *testing.T) {
	t.Parallel()
	for _, item := range []struct {
		name, source string
		wantMermaid  bool
	}{
		{"pure ZenUML", "```mermaid\nzenuml\nAlice->Bob: Hello\n```\n", false},
		{"mixed diagrams", "```mermaid\nzenuml\nAlice->Bob: Hello\n```\n\n```mermaid\nflowchart LR\nA-->B\n```\n", true},
		{"word inside label", "```mermaid\nflowchart LR\nA[zenuml label]-->B\n```\n", true},
		{"escaped HTML", "```html\n<pre><code class=\"language-mermaid\">flowchart LR</code></pre>\n```\n", false},
		{"inline language class", "<code class=\"language-mermaid\">flowchart LR</code>\n", false},
		{"HTML comment", "<!-- <pre><code class=\"language-mermaid\">flowchart LR</code></pre> -->\n", false},
		{"decoded leading whitespace", "<pre><code class=\"extra language-mermaid\">&#xfeff;&#xa0;zenuml\nAlice-&gt;Bob</code></pre>\n", false},
		{"nested source text", "<pre><code class=\"language-mermaid\"><span>zenuml</span>\nAlice-&gt;Bob</code></pre>\n", false},
		{"keyword prefix is not ZenUML", "```mermaid\nzenumlOther\n```\n", true},
	} {
		t.Run(item.name, func(t *testing.T) {
			root := t.TempDir()
			source := writeFixture(t, root, "runtimes.md", "# Runtime detection\n\n"+item.source)
			if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile(filepath.Join(root, "runtimes.html"))
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Contains(string(output), `<script src="`+newRuntimeURLs().MermaidJS+`"></script>`)
			if got != item.wantMermaid {
				t.Errorf("Mermaid script present = %v, want %v", got, item.wantMermaid)
			}
		})
	}
}

func TestRunExportLoadsKatexOnlyForEligibleText(t *testing.T) {
	t.Parallel()
	for _, item := range []struct {
		name, source string
		wantMath     bool
	}{
		{"schema fence", "```vega-lite\n{\"$schema\":\"https://example.com/schema.json\",\"mark\":\"bar\"}\n```\n", false},
		{"inline code", "`$E=mc^2$`\n", false},
		{"code and prose math", "```json\n{\"$schema\":\"ignored\"}\n```\n\n$E=mc^2$\n", true},
		{"block math", "$$\nE=mc^2\n$$\n", true},
		{"parenthesized math", `<p>\(E=mc^2\)</p>`, true},
		{"bracketed math", `<p>\[E=mc^2\]</p>`, true},
		{"script", `<script type="application/json">{"$schema":"ignored"}</script>`, false},
		{"style", `<style>.math {content:"$ignored$"}</style>`, false},
		{"noscript", `<noscript>$ignored$</noscript>`, false},
		{"textarea", `<textarea>$ignored$</textarea>`, false},
		{"option", `<select><option>$ignored$</option></select>`, false},
		{"already rendered math", `<span class="extra katex"><span>$ignored$</span></span>`, false},
		{"protected currency", `<span class="m2h-literal-dollar">$</span>`, false},
		{"attributes", `<p title="$ignored$">plain</p>`, false},
		{"HTML comment", `<!-- $ignored$ -->`, false},
		{"decoded text", `<p>&#36;E=mc^2&#36;</p>`, true},
		{"nested ignored code", `<pre><code><span>$ignored$</span></code></pre>`, false},
	} {
		t.Run(item.name, func(t *testing.T) {
			root := t.TempDir()
			source := writeFixture(t, root, "math.md", "# Runtime detection\n\n"+item.source+"\n")
			if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile(filepath.Join(root, "math.html"))
			if err != nil {
				t.Fatal(err)
			}
			urls := newRuntimeURLs()
			for _, asset := range []string{urls.KatexCSS, urls.KatexJS, urls.KatexAutoRender} {
				if got := strings.Contains(string(output), asset); got != item.wantMath {
					t.Errorf("runtime %s present = %v, want %v", asset, got, item.wantMath)
				}
			}
		})
	}
}

func TestTabbedExportSharesHTMLAndNeedsNoCDNForSwitching(t *testing.T) {
	root := t.TempDir()
	source := writeFixture(t, root, "tabs.md", "# Tabs\n\n=== \"One\"\n\n    ## 安装\n\n    first\n\n===+ \"Two\"\n\n    ## 安装\n\n    second\n")
	if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(filepath.Join(root, "tabs.html"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(output)
	for _, want := range []string{`id="m2h-tab-1-2" checked`, `data-m2h-tab-id="m2h-tab-1-2"`, `id="安装-1"`, `@media print`, `restoreTabbedHash`, `hashchange`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, "cdn.jsdelivr.net") {
		t.Fatal("tab-only export needs CDN")
	}
}

func TestExportMarkupUsesVisibleTitleAndInlineStyles(t *testing.T) {
	t.Parallel()

	source := writeFixture(t, t.TempDir(), "markup.md", "# ++esc++ {++关闭++} :badge[已完成]{color=green}\n\n面积\n: 24 m^2^\n")
	page, err := Run(context.Background(), defaultOptions(source))
	if err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(page.Output)
	if err != nil {
		t.Fatal(err)
	}
	body := string(output)
	for _, want := range []string{
		"<title>Esc 关闭 已完成</title>", ".markdown-body .m2h-badge-green",
		`<span class="m2h-badge m2h-badge-green">已完成</span>`,
		"<dt>面积</dt>", "<dd>24 m<sup>2</sup></dd>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("export missing %q", want)
		}
	}
	if strings.Contains(body, "cdn.jsdelivr.net") {
		t.Error("markup alone should not load external scripts")
	}
}

func TestTimelineExport(t *testing.T) {
	root := t.TempDir()
	source := writeFixture(t, root, "plan.md", "```timeline\n09:30 [active] Preview\n  [Guide](guide.md)\n```\n")
	if _, err := Run(context.Background(), defaultOptions(source)); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(filepath.Join(root, "plan.html"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(output)
	for _, want := range []string{`<ol class="m2h-timeline"`, `.m2h-timeline-track::after`, `<a href="guide.md">Guide</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, "cdn.jsdelivr.net") {
		t.Fatal("timeline-only export needs CDN")
	}
}

func TestExportFrontMatter(t *testing.T) {
	root := t.TempDir()
	f := writeFixture(t, root, "example.md", "---\ntitle: Display Name\ntags: [demo]\n---\n# Main Heading\n\nContent\n")
	page, err := Run(context.Background(), defaultOptions(f))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(page.Output)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "<title>Display Name</title>") {
		t.Error("page title does not use the Frontmatter title")
	}
	if strings.Contains(s, "title: Display Name") {
		t.Error("YAML source was rendered as article content")
	}
	if !strings.Contains(s, ">Main Heading</h1>") {
		t.Error("original heading missing")
	}
}

func TestInvalidFrontMatterPreservesPreviousExport(t *testing.T) {
	root := t.TempDir()
	input := writeFixture(t, root, "broken.md", "---\ntitle: [broken\n---\n# Heading\n")
	output := writeFixture(t, root, "broken.html", "previous")
	opts := defaultOptions(input)
	opts.Force = true
	if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "frontmatter") {
		t.Fatalf("unexpected export error: %v", err)
	}
	if got, err := os.ReadFile(output); err != nil || string(got) != "previous" {
		t.Fatalf("output changed: %q, %v", got, err)
	}
}
