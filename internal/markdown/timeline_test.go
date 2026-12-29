package markdown

import (
	"strings"
	"testing"
)

func TestTimeline(t *testing.T) {
	t.Parallel()
	source := []byte("```timeline\n2026-03-02 [done] 整理目录\n  合并 **重复页面**。\n\n" +
		"09:30 [active] 开放预览\n  执行 `make build`。\n  [指南][guide]\n" +
		"2020 [todo] Verify the changes\n上线日 [flag] 完成\n<next> <b>标题</b> & text\n```\n\n[guide]: ./guide.md#test\n")
	result, err := Render(source, RenderOptions{SourcePath: "docs/index.md", URLMode: URLWeb, WebBasePath: "/wiki"})
	if err != nil {
		t.Fatal(err)
	}
	body := result.Body
	for _, want := range []string{
		`<ol class="m2h-timeline" role="list">`, `m2h-timeline-done`, `aria-label="已完成"`,
		`<p>合并 <strong>重复页面</strong>。</p>`, `m2h-timeline-active`, `>09:30</span>`,
		`<span class="m2h-timeline-badge">进行中</span>`, `<p>执行 <code>make build</code>。</p>`,
		`<p><a href="/wiki/doc/docs/guide.md#test">指南</a></p>`,
		`m2h-timeline-todo`, `Verify the changes`, `m2h-timeline-flag`, `>上线日</span>`,
		`<li class="m2h-timeline-event">`, `&lt;next&gt;`, `&lt;b&gt;标题&lt;/b&gt; &amp; text`,
	} {
		_, after, found := strings.Cut(body, want)
		if !found {
			t.Fatalf("missing or out of order %q in %s", want, result.Body)
		}
		body = after
	}
	if len(result.Headings) != 0 || strings.Count(result.Body, "</li>") != 5 {
		t.Fatal(result.Body)
	}
}

func TestTimelineInspectionAndSearch(t *testing.T) {
	t.Parallel()
	source := []byte("# Plan\r\n\r\n> ~~~timeline\r\n> 2026 [done] Start [^literal]\r\n" +
		">   [Guide](guide.md) and **notes**\r\n>   [^missing] `[^code]`\r\n> ~~~\r\n")
	inspection := Inspect(source)
	if len(inspection.CodeFences) != 1 || !inspection.CodeFences[0].Closed || inspection.CodeFences[0].Position.Line != 3 {
		t.Fatalf("fences: %+v", inspection.CodeFences)
	}
	if len(inspection.References) != 1 || inspection.References[0].Line != 5 || inspection.References[0].Destination != "guide.md" {
		t.Fatalf("references: %+v", inspection.References)
	}
	if len(inspection.UndefinedFootnotes) != 1 || inspection.UndefinedFootnotes[0].Position.Line != 6 {
		t.Fatalf("footnotes: %+v", inspection.UndefinedFootnotes)
	}
	got, err := ProjectForSearch(source, "plan.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Chunks) != 4 || got.Chunks[1].Text != "2026 Start [^literal]" ||
		got.Chunks[2].Kind != SearchChunkText || got.Chunks[2].Text != "Guide and notes" || got.Chunks[2].HeadingID != "plan" {
		t.Fatalf("chunks: %+v", got.Chunks)
	}
}

func TestTimelineFallback(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"```timeline\n\n```", "```timeline\n  orphan description\n```",
		"```timeline\n2026\n```", "```timeline\n2026 [active]  \n```",
		"```timeline\n2025 valid\n  [ignored](bad.md)\n2026 [typo] invalid\n```",
		"```timeline\n2026 valid\n one space\n```", "```timeline\n2026 unclosed\n",
		"```timeline extra\n2026 event\n```", "```mermaid\ntimeline\n  2026 : Event\n```",
		"````markdown\n```timeline\n2026 event\n```\n````",
	} {
		result, err := Render([]byte(source), RenderOptions{SourcePath: "example.md"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(result.Body, "<pre") || strings.Contains(result.Body, "m2h-timeline") ||
			len(Inspect([]byte(source)).References) != 0 {
			t.Fatalf("expected code for %q, got %s", source, result.Body)
		}
	}
}

func TestTimelineShareAndLinkPolicy(t *testing.T) {
	t.Parallel()
	source := []byte("```timeline\n2026 [flag] Launch\n  [site](javascript:alert(1)) [guide](../guide.md)\n```")
	result, err := Render(source, RenderOptions{SourcePath: "plan.md", URLMode: URLWeb})
	if err != nil || strings.Contains(result.Body, "javascript:") || !strings.Contains(result.Body, InvalidLocalReferencePath) {
		t.Fatalf("link policy: %v %s", err, result.Body)
	}
	share, err := RenderShare(source, "plan.md", nil)
	if err != nil || !strings.Contains(share.Body, `aria-label="里程碑"`) || !strings.Contains(share.Body, "Launch") ||
		strings.Contains(share.Body, "javascript:") || strings.Contains(share.Body, "../guide.md") {
		t.Fatalf("share: %v %s", err, share.Body)
	}
}
