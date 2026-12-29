package markdown

import (
	"strings"
	"testing"
)

func TestBadgeColorsAndLabels(t *testing.T) {
	t.Parallel()

	containsInOrder(t, renderBody(t, ":badge[默认]"), `m2h-badge-gray">默认</span>`)
	for _, color := range []string{"gray", "blue", "green", "yellow", "orange", "red", "purple", "cyan"} {
		source := ":badge[已完成]{color=" + color + "}"
		body := renderBody(t, source)
		want := `<span class="m2h-badge m2h-badge-` + color + `">已完成</span>`
		if !strings.Contains(body, want) {
			t.Errorf("%s: got %s", source, body)
		}
	}
	body := renderBody(t, ":badge[**草稿**] :badge[<em> & 文本] :smile: :badge[P0]{color=red}。")
	containsInOrder(t, body, `class="m2h-badge m2h-badge-gray">**草稿**</span>`,
		"&lt;em&gt; &amp; 文本</span>", "😄", `m2h-badge-red">P0</span>。`)
}

func TestBadgeLeavesOtherMarkdownAlone(t *testing.T) {
	t.Parallel()

	for _, source := range []string{
		":badge[]", ":badge[ ]", ":badge[unclosed", ":badge[a[b]]", ":badge[a\nb]",
		":badge[x]{style=red}", ":badge[x]{color=unknown}", ":badge[x]{color=green",
		`:badge[x]{color=red" onclick="bad}`, "\\:badge[escaped]",
		"`:badge[code]`", "$:badge[math]$", "```md\n:badge[code]\n```",
	} {
		if body := renderBody(t, source); strings.Contains(body, "m2h-badge") {
			t.Errorf("unexpected badge for %q: %s", source, body)
		}
	}
	const source = ":badge[foo](page.md) :badge[bar][ref] :badge[ref] [ref]\n\n[ref]: guide.md"
	body := renderBody(t, source)
	containsInOrder(t, body, `:badge<a href="page.md">foo</a>`, `:badge<a href="guide.md">bar</a>`,
		`m2h-badge-gray">ref</span>`, `<a href="guide.md">ref</a>`)
	if got := Inspect([]byte(source)); len(got.References) != 3 || len(got.UndefinedReferences) != 0 {
		t.Fatalf("references = %+v, missing = %+v", got.References, got.UndefinedReferences)
	}
}

func TestBadgeEscapedBrackets(t *testing.T) {
	t.Parallel()

	body := renderBody(t, `:badge[预览\[1\]]{color=blue} :badge[末尾\\] :badge[未闭合\]`)
	containsInOrder(t, body, `m2h-badge-blue">预览[1]</span>`, `m2h-badge-gray">末尾\</span>`, ":badge[未闭合]")
	const source = `:badge[外链\]](page.md) :badge[ok] :badge[未闭合\]`
	containsInOrder(t, renderBody(t, source), `:badge<a href="page.md">外链]</a>`, `m2h-badge-gray">ok</span>`, ":badge[未闭合]")
	if got := Inspect([]byte(source)); len(got.References) != 1 || got.References[0].Destination != "page.md" {
		t.Errorf("links: %+v", got.References)
	}
}

func TestInspectBadgeLabels(t *testing.T) {
	t.Parallel()

	const source = ":badge[^2^] [:badge[详情]{color=blue} ++ctrl++ {++新增++}](guide.md) [^missing]"
	got := Inspect([]byte(source))
	if len(got.UndefinedFootnotes) != 1 || got.UndefinedFootnotes[0].Label != "missing" {
		t.Errorf("footnotes = %+v", got.UndefinedFootnotes)
	}
	if len(got.References) != 1 || got.References[0].Text != "详情 Ctrl 新增" || got.References[0].Destination != "guide.md" {
		t.Errorf("references = %+v", got.References)
	}
}

func TestBadgeAndSuperscriptVisibleText(t *testing.T) {
	t.Parallel()

	containsInOrder(t, renderBody(t, `![:badge[A &amp; B] :badge[\&copy;] m^2^](img.png)`),
		`alt="A &amp; B &amp;copy; m2"`)
	const source = "# :badge[待审]{color=blue} m^2^\n\n" +
		"| 状态 | 数量 |\n| --- | --- |\n| :badge[已完成]{color=green} | 2^128^ |"
	rendered, err := Render([]byte(source), RenderOptions{SourcePath: "doc.md", URLMode: URLWeb})
	if err != nil {
		t.Fatal(err)
	}
	projection := projectForSearchSource(t, source)
	if rendered.Title != "待审 m2" || len(rendered.Headings) != 1 || rendered.Headings[0].Text != rendered.Title ||
		projection.Title != rendered.Title || len(projection.Chunks) != 3 ||
		projection.Chunks[0].HeadingID != rendered.Headings[0].ID ||
		projection.Chunks[2].Text != "已完成 2128" {
		t.Fatalf("render = %+v, projection = %+v", rendered, projection)
	}
	containsInOrder(t, rendered.Body, `m2h-badge-blue">待审</span> m<sup>2</sup>`,
		`m2h-badge-green">已完成</span>`, "2<sup>128</sup>")
}
