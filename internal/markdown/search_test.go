package markdown

import (
	"reflect"
	"strings"
	"testing"
)

func projectForSearchSource(t *testing.T, source string) SearchProjection {
	t.Helper()
	return projectForSearchPath(t, source, "doc.md")
}

func projectForSearchPath(t *testing.T, source, sourcePath string) SearchProjection {
	t.Helper()
	projection, err := ProjectForSearch([]byte(source), sourcePath)
	if err != nil {
		t.Fatalf("ProjectForSearch() returned error: %v", err)
	}
	return projection
}

func TestExtendedMarkupVisibleText(t *testing.T) {
	t.Parallel()

	const source = "# ++ctrl+shift+k++\n\n## {++保存++} {~~旧~>新~~}\n\n" +
		"按 ++ctrl+alt+del++ {==重点==} {>>评注<<} {--删除--}\n\n" +
		"| 键位 | 修订 |\n| --- | --- |\n| ++esc++ | {~~甲~>乙~~} |\n"
	result, err := Render([]byte(source), RenderOptions{SourcePath: "doc.md"})
	if err != nil {
		t.Fatal(err)
	}
	title, err := Title([]byte(source), "doc.md")
	if err != nil {
		t.Fatal(err)
	}
	projection := projectForSearchSource(t, source)
	if result.Title != "Ctrl+Shift+K" || title != result.Title || projection.Title != result.Title {
		t.Errorf("render %q, title %q, search %q", result.Title, title, projection.Title)
	}
	want := []Heading{
		{Level: 1, ID: "ctrlshiftk", Text: "Ctrl+Shift+K", Line: 1},
		{Level: 2, ID: "保存-旧新", Text: "保存 旧新", Line: 3},
	}
	inspection := Inspect([]byte(source))
	if !reflect.DeepEqual(result.Headings, want) || !reflect.DeepEqual(inspection.Headings, want) {
		t.Errorf("headings = %+v, want %+v", result.Headings, want)
	}
	if len(inspection.EmptySections) != 1 || inspection.EmptySections[0].Text != want[0].Text {
		t.Errorf("empty sections = %+v", inspection.EmptySections)
	}
	var got []string
	for _, chunk := range projection.Chunks {
		got = append(got, chunk.Text)
	}
	if !reflect.DeepEqual(got, []string{"Ctrl+Shift+K", "保存 旧新", "按 Ctrl+Alt+Del 重点 评注 删除", "键位 修订", "Esc 甲乙"}) {
		t.Errorf("search text = %q", got)
	}
}

func TestInlineTextPreservesLiteralEntities(t *testing.T) {
	t.Parallel()

	const source = "# A &amp; B &#50; ++a&amp;b++ {++&lt;++} `&gt;` m\\^2^"
	const want = "A & B 2 a&amp;b &lt; &gt; m^2^"
	title, err := Title([]byte(source), "doc.md")
	if err != nil {
		t.Fatal(err)
	}
	if search := projectForSearchSource(t, source); title != want || search.Title != want {
		t.Errorf("title = %q, search = %q, want %q", title, search.Title, want)
	}
}

func TestInlineTextMatchesHTMLEscapes(t *testing.T) {
	t.Parallel()

	const source = `# \&amp; &#38;lt; &#0065; \&copy; {++&amp;++} ++&lt;++`
	const want = "&amp; &lt; A &copy; &amp; &lt;"
	rendered, err := Render([]byte(source), RenderOptions{SourcePath: "doc.md"})
	if err != nil {
		t.Fatal(err)
	}
	search := projectForSearchSource(t, source)
	if rendered.Title != want || search.Title != want {
		t.Errorf("title = %q, search = %q, want %q (rendered %s)", rendered.Title, search.Title, want, rendered.Body)
	}
}

func TestExtendedMarkupImageAlt(t *testing.T) {
	t.Parallel()

	const source = `![++ctrl+esc++ {~~旧~>新~~} {++a"&b++} **说明** &amp; \&lt;](x.png)`
	const want = `Ctrl+Esc 旧新 a"&b 说明 & &lt;`
	if body := renderBody(t, source); !strings.Contains(body, `alt="Ctrl+Esc 旧新 a&quot;&amp;b 说明 &amp; &amp;lt;"`) {
		t.Errorf("image alt is missing or unescaped: %s", body)
	}
	if got := Inspect([]byte(source)).References; len(got) != 1 || got[0].Text != want {
		t.Errorf("inspection: %+v", got)
	}
	if chunks := projectForSearchSource(t, source).Chunks; len(chunks) != 1 || chunks[0].Text != want {
		t.Errorf("search: %+v", chunks)
	}
}

func TestProjectForSearchTitleFallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		source string
		path   string
		want   string
	}{
		{
			name:   "first H1 becomes the title",
			source: "# 指南标题\n\n正文",
			path:   "doc.md",
			want:   "指南标题",
		},
		{
			name:   "no H1 falls back to the file name",
			source: "## 只有二级标题\n\n正文",
			path:   "fallback-name.md",
			want:   "fallback-name.md",
		},
		{
			name:   "first H1 wins over later H1s",
			source: "# First\n\n# Second",
			path:   "doc.md",
			want:   "First",
		},
		{
			name:   "empty H1 falls back to the file name",
			source: "#\n\n正文",
			path:   "doc.md",
			want:   "doc.md",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			projection := projectForSearchPath(t, test.source, test.path)
			if projection.Title != test.want {
				t.Errorf("Title = %q, want %q", projection.Title, test.want)
			}
		})
	}
}

func TestProjectForSearchInvalidSourcePath(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"", "/abs/path.md", "../escape.md"} {
		if _, err := ProjectForSearch([]byte("# t"), path); err == nil {
			t.Errorf("ProjectForSearch(%q) expected an error", path)
		}
	}
}

// The fallback title must mean what the reader sees: an autolink heading
// renders its label (the URL itself) as the heading text, so the search
// projection's fallback title is that same label — not the file name.
func TestProjectForSearchAutolinkHeadingTitleMatchesRender(t *testing.T) {
	t.Parallel()

	source := "# <https://example.com/guide>\n\n正文"
	projection := projectForSearchSource(t, source)
	rendered, err := Render([]byte(source), RenderOptions{SourcePath: "doc.md"})
	if err != nil {
		t.Fatalf("Render() returned error: %v", err)
	}
	if rendered.Title != "https://example.com/guide" {
		t.Fatalf("rendered title = %q, want the autolink label", rendered.Title)
	}
	if projection.Title != rendered.Title {
		t.Errorf("Title = %q, want %q (identical to the rendered title)", projection.Title, rendered.Title)
	}
}

// Frontmatter is not the projection's concern: callers split it before
// projecting the body (invalid frontmatter keeps the whole source
// searchable, per the server contract). A source that still contains the
// block is ordinary Markdown — here the YAML line surfaces as regular
// content, and the frontmatter title is never preferred over the body H1.
func TestProjectForSearchDoesNotHandleFrontmatter(t *testing.T) {
	t.Parallel()

	projection := projectForSearchSource(t, "---\ntitle: FM 标题\n---\n\n# 正文标题\n")
	var texts []string
	for _, chunk := range projection.Chunks {
		texts = append(texts, chunk.Text)
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "title: FM 标题") {
		t.Errorf("expected the unsplit frontmatter to stay searchable: %v", texts)
	}
	if projection.Title != "正文标题" {
		t.Errorf("Title = %q, want 正文标题", projection.Title)
	}
}

// The heading ids must be byte-identical to the anchors Render produces, so
// a search hit can deep-link to the exact section.
func TestProjectForSearchHeadingIDsMatchRender(t *testing.T) {
	t.Parallel()

	source := "## 指南 安装\n\n## Guide\n\n### Guide\n\n## 7. 代码\n"

	projection := projectForSearchSource(t, source)
	rendered, err := Render([]byte(source), RenderOptions{SourcePath: "doc.md"})
	if err != nil {
		t.Fatalf("Render() returned error: %v", err)
	}

	ids := make([]string, 0, len(rendered.Headings))
	for _, chunk := range projection.Chunks {
		if chunk.Kind == SearchChunkHeading {
			ids = append(ids, chunk.HeadingID)
		}
	}
	want := make([]string, 0, len(rendered.Headings))
	for _, heading := range rendered.Headings {
		want = append(want, heading.ID)
	}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("heading ids = %v, want %v", ids, want)
	}
	for i, heading := range rendered.Headings {
		if projection.Chunks[i].Text != heading.Text {
			t.Errorf("heading %d text = %q, want %q", i, projection.Chunks[i].Text, heading.Text)
		}
	}
}

func TestProjectForSearchDuplicateHeadingIDs(t *testing.T) {
	t.Parallel()

	projection := projectForSearchSource(t, "## Backend\n\nA\n\n## Backend\n\nB\n")

	var ids []string
	for _, chunk := range projection.Chunks {
		if chunk.Kind == SearchChunkText {
			ids = append(ids, chunk.HeadingID)
		}
	}
	want := []string{"backend", "backend-1"}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("section ids = %v, want %v", ids, want)
	}
}

func TestProjectForSearchChunks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		source string
		want   []SearchChunk
	}{
		{
			name:   "paragraph text",
			source: "使用 Goldmark 进行解析。",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "使用 Goldmark 进行解析。"},
			},
		},
		{
			name:   "link text stays, link URL does not",
			source: "使用 [Goldmark](https://github.com/yuin/goldmark) 进行解析。",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "使用 Goldmark 进行解析。"},
			},
		},
		{
			name:   "image alt stays, image URL does not",
			source: "![系统架构](architecture.png)",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "系统架构"},
			},
		},
		{
			name:   "autolink label is searchable display text",
			source: "访问 <https://example.com/goldmark> 了解更多",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "访问 https://example.com/goldmark 了解更多"},
			},
		},
		{
			name:   "soft line break becomes a space",
			source: "第一行\n第二行",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "第一行 第二行"},
			},
		},
		{
			name:   "hard line break becomes a space",
			source: "第一行  \n第二行",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "第一行 第二行"},
			},
		},
		{
			name:   "inline code",
			source: "调用 `SearchDocument` 完成匹配。",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "调用 SearchDocument 完成匹配。"},
			},
		},
		{
			name:   "inline raw HTML markup is dropped",
			source: "一种 <b>加粗</b> 的写法",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "一种 加粗 的写法"},
			},
		},
		{
			name:   "raw HTML block is not indexed",
			source: "<div class=\"widget\">widget 内文字</div>",
			want:   []SearchChunk{},
		},
		{
			name:   "fenced code keeps its source",
			source: "```go\nfunc SearchDocument() {}\n```",
			want: []SearchChunk{
				{Kind: SearchChunkCode, Text: "func SearchDocument() {}"},
			},
		},
		{
			name:   "indented code",
			source: "正文：\n\n    indented_code_line()",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "正文："},
				{Kind: SearchChunkCode, Text: "indented_code_line()"},
			},
		},
		{
			name:   "tight list items",
			source: "- 第一项\n- 第二项\n",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "第一项"},
				{Kind: SearchChunkText, Text: "第二项"},
			},
		},
		{
			name:   "loose list paragraphs",
			source: "- 第一项\n\n- 第二项\n",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "第一项"},
				{Kind: SearchChunkText, Text: "第二项"},
			},
		},
		{
			name:   "list item with code",
			source: "- 列表说明\n\n  ```go\n  code_in_list()\n  ```\n",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "列表说明"},
				{Kind: SearchChunkCode, Text: "code_in_list()"},
			},
		},
		{
			name:   "blockquote",
			source: "> 引用文字",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "引用文字"},
			},
		},
		{
			name:   "table rows become text chunks",
			source: "| 引擎 | 用途 |\n| --- | --- |\n| Goldmark | 解析 |\n",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "引擎 用途"},
				{Kind: SearchChunkText, Text: "Goldmark 解析"},
			},
		},
		{
			name:   "task list markers leave no text",
			source: "- [ ] 未完成事项\n- [x] 已完成事项\n",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "未完成事项"},
				{Kind: SearchChunkText, Text: "已完成事项"},
			},
		},
		{
			name:   "emoji is searchable",
			source: "发布 :rocket: 版本",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "发布 🚀 版本"},
			},
		},
		{
			name:   "strikethrough and highlights",
			source: "~~移除~~ ==标记== 文本",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "移除 标记 文本"},
			},
		},
		{
			name:   "supported and removed diagram sources are searchable",
			source: "```mermaid\ngraph TD\n  A-->B\n```\n\n```vega-lite\n{\"mark\": \"bar\"}\n```\n",
			want: []SearchChunk{
				{Kind: SearchChunkCode, Text: "graph TD\n  A-->B"},
				{Kind: SearchChunkCode, Text: "{\"mark\": \"bar\"}"},
			},
		},
		{
			name:   "footnote definition text stays searchable",
			source: "正文[^1]\n\n[^1]: 脚注内容",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "正文"},
				{Kind: SearchChunkText, Text: "脚注内容"},
			},
		},
		{
			name:   "HTML entities resolve like rendered text",
			source: "a &amp; b",
			want: []SearchChunk{
				{Kind: SearchChunkText, Text: "a & b"},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			projection := projectForSearchSource(t, test.source)
			if !reflect.DeepEqual(projection.Chunks, test.want) {
				t.Errorf("chunks mismatch:\n got %+v\nwant %+v", projection.Chunks, test.want)
			}
			for _, chunk := range projection.Chunks {
				if chunk.HeadingID != "" || chunk.HeadingText != "" {
					t.Errorf("chunk before any heading carries section %q/%q", chunk.HeadingID, chunk.HeadingText)
				}
			}
		})
	}
}

func TestProjectForSearchSectionAttribution(t *testing.T) {
	t.Parallel()

	projection := projectForSearchSource(t, "## Backend\n\nA\n\nB\n\n```go\ncode()\n```\n\n### Inner\n\nC\n")

	want := []SearchChunk{
		{Kind: SearchChunkHeading, Text: "Backend", HeadingID: "backend", HeadingText: "Backend"},
		{Kind: SearchChunkText, Text: "A", HeadingID: "backend", HeadingText: "Backend"},
		{Kind: SearchChunkText, Text: "B", HeadingID: "backend", HeadingText: "Backend"},
		{Kind: SearchChunkCode, Text: "code()", HeadingID: "backend", HeadingText: "Backend"},
		{Kind: SearchChunkHeading, Text: "Inner", HeadingID: "inner", HeadingText: "Inner"},
		{Kind: SearchChunkText, Text: "C", HeadingID: "inner", HeadingText: "Inner"},
	}
	if !reflect.DeepEqual(projection.Chunks, want) {
		t.Errorf("chunks mismatch:\n got %+v\nwant %+v", projection.Chunks, want)
	}
}

func TestProjectForSearchChineseHeadingSection(t *testing.T) {
	t.Parallel()

	projection := projectForSearchSource(t, "## 安装指南\n\n运行安装命令。\n")

	if len(projection.Chunks) != 2 {
		t.Fatalf("chunk count = %d, want 2", len(projection.Chunks))
	}
	heading, body := projection.Chunks[0], projection.Chunks[1]
	if heading.HeadingID != "安装指南" {
		t.Errorf("heading id = %q, want 安装指南", heading.HeadingID)
	}
	if body.HeadingID != heading.HeadingID || body.HeadingText != heading.Text {
		t.Errorf("body section = %q/%q, want %q/%q", body.HeadingID, body.HeadingText, heading.HeadingID, heading.Text)
	}
}

// Chunks always carry a non-nil slice so range walks and appends behave
// uniformly for callers.
func TestProjectForSearchEmptyDocument(t *testing.T) {
	t.Parallel()

	projection := projectForSearchSource(t, "")
	if projection.Chunks == nil || len(projection.Chunks) != 0 {
		t.Errorf("chunks = %#v, want an empty non-nil slice", projection.Chunks)
	}
	if projection.Title != "doc.md" {
		t.Errorf("Title = %q, want doc.md", projection.Title)
	}
}

func TestTabbedSearchContext(t *testing.T) {
	source := []byte("## Outer\n\n=== \"Linux\"\n\n    ### Local\n\n    linux-only\n\n=== \"macOS\"\n\n    brew-only\n\nOutside-after\n")
	projection, err := ProjectForSearch(source, "tabs.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range projection.Chunks {
		switch chunk.Text {
		case "linux-only":
			if chunk.TabID != "m2h-tab-1-1" || chunk.HeadingID != "local" {
				t.Fatalf("local context: %+v", chunk)
			}
		case "brew-only", "macOS":
			if chunk.TabID != "m2h-tab-1-2" || chunk.HeadingID != "outer" {
				t.Fatalf("inherited sibling heading: %+v", chunk)
			}
		case "Outside-after":
			if chunk.TabID != "" || chunk.HeadingID != "outer" {
				t.Fatalf("escaped tab context: %+v", chunk)
			}
		}
	}
}
