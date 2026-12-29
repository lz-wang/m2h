package markdown

import (
	"reflect"
	"strings"
	"testing"
)

func TestDefinitionList(t *testing.T) {
	t.Parallel()

	const source = "# 词表\n\n**Agent**\n: 采集指标。\n: 查阅 [配置](guide.md)。\n\n" +
		"面积 m^2^\n: :badge[待核对]{color=orange} ++esc++ {++新增++}\n"
	result, err := Render([]byte(source), RenderOptions{SourcePath: "docs/index.md", URLMode: URLWeb})
	if err != nil {
		t.Fatal(err)
	}
	containsInOrder(t, result.Body, "<dl>", "<dt><strong>Agent</strong></dt>", "<dd>采集指标。</dd>",
		`<dd>查阅 <a href="/doc/docs/guide.md">配置</a>。</dd>`, "<dt>面积 m<sup>2</sup></dt>", "</dl>")
	inspection := Inspect([]byte(source))
	if len(inspection.References) != 1 || inspection.References[0].Destination != "guide.md" || inspection.References[0].Line != 5 {
		t.Errorf("references: %+v", inspection.References)
	}
	var texts []string
	for _, chunk := range projectForSearchSource(t, source).Chunks {
		if chunk.HeadingID != "词表" {
			t.Errorf("lost section: %+v", chunk)
		}
		texts = append(texts, chunk.Text)
	}
	want := []string{"词表", "Agent", "采集指标。", "查阅 配置。", "面积 m2", "待核对 Esc 新增"}
	if !reflect.DeepEqual(texts, want) {
		t.Errorf("search text = %q, want %q", texts, want)
	}

	shared, err := RenderShare([]byte(source), "docs/index.md", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	containsInOrder(t, shared.Body, "<dl>", "<dt>面积 m<sup>2</sup></dt>",
		`<dd><span class="m2h-badge m2h-badge-orange">待核对</span>`, "</dd>", "</dl>")
}

func TestDefinitionListInsideAlert(t *testing.T) {
	t.Parallel()

	for _, source := range []string{
		"> [!NOTE]\n> 术语\n> : 说明",
		"> [!note]\n>\n> 术语\n> : 说明",
	} {
		body := renderBody(t, source)
		containsInOrder(t, body, `class="markdown-alert markdown-alert-note"`, "<dl>", "<dt>术语</dt>", "<dd>说明</dd>", "</dl>", "</div>")
		if strings.Contains(body, "[!") {
			t.Errorf("marker leaked: %s", body)
		}
		chunks := projectForSearchSource(t, source).Chunks
		if len(chunks) != 2 || chunks[0].Text != "术语" || chunks[1].Text != "说明" {
			t.Errorf("search: %+v", chunks)
		}
	}
	body := renderBody(t, "> [!TIP]\n> : 普通文字")
	containsInOrder(t, body, "markdown-alert-tip", "<p>: 普通文字</p>")
	containsInOrder(t, renderBody(t, "> [!Tip]\n延续上一段\n\n> 前文\n>\n> [!NOTE]\n> : 解释"),
		"markdown-alert-tip", "<p>延续上一段</p>", "</div>", "<blockquote>", "<dt>[!NOTE]</dt>", "<dd>解释</dd>")
}

func TestDefinitionListRequiresSpaceAfterColon(t *testing.T) {
	t.Parallel()

	body := renderBody(t, "正文\n:smile: 与 :badge[草稿]\n:无空格\n\\: 普通文字\n\n```md\n术语\n: 定义\n```")
	if strings.Contains(body, "<dl>") {
		t.Errorf("unexpected definition list: %s", body)
	}
	containsInOrder(t, body, "😄", `m2h-badge-gray">草稿</span>`, ":无空格", ": 普通文字")
}
