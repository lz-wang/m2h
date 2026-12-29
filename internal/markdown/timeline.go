package markdown

import (
	"bytes"
	"fmt"
	"html"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var kindTimelineEvent = ast.NewNodeKind("TimelineEvent")

// The header is literal. Each description line is a child paragraph, parsed
// by Goldmark's inline pass with the original source offsets and references.
type timelineEvent struct {
	ast.BaseBlock
	when, marker, title string
}

func (*timelineEvent) Kind() ast.NodeKind { return kindTimelineEvent }

func (*timelineEvent) IsRaw() bool { return true }

func (n *timelineEvent) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

type timelineExtension struct{}

func (e timelineExtension) Extend(m goldmark.Markdown) {
	// Delegate fence boundaries, indentation and containers to Goldmark.
	m.Parser().AddOptions(parser.WithBlockParsers(util.Prioritized(
		timelineParser{parser.NewFencedCodeBlockParser()}, 699,
	)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(e, 500)))
}

func (timelineExtension) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindTimelineEvent, renderTimelineEvent)
}

type timelineParser struct{ parser.BlockParser }

func (p timelineParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	state := p.BlockParser.Continue(node, reader, pc)
	if state != parser.Close {
		return state
	}
	block := node.(*ast.FencedCodeBlock)
	source := reader.Source()
	if block.Info != nil && bytes.Equal(block.Info.Segment.Value(source), []byte("timeline")) {
		// Only a real closing fence reaches here. Keep the parent fence for
		// inspection, and leave it untouched if any event is malformed.
		for _, event := range parseTimeline(block.Lines(), source) {
			block.AppendChild(block, event)
		}
	}
	return state
}

func isTimeline(block *ast.FencedCodeBlock) bool {
	_, ok := block.FirstChild().(*timelineEvent)
	return ok
}

func parseTimeline(lines *text.Segments, source []byte) []*timelineEvent {
	var events []*timelineEvent
	var current *timelineEvent
	for i := 0; i < lines.Len(); i++ {
		line := lines.At(i)
		line = line.TrimRightSpace(source)
		if line.IsEmpty() {
			continue
		}
		value := line.Value(source)
		if bytes.HasPrefix(value, []byte("  ")) {
			if current == nil {
				return nil
			}
			desc := ast.NewParagraph()
			desc.Lines().Append(line.TrimLeftSpace(source))
			current.AppendChild(current, desc)
			continue
		}
		when, title := timelineField(string(value))
		var marker string
		if first, rest := timelineField(title); strings.HasPrefix(first, "[") && strings.HasSuffix(first, "]") {
			marker = first[1 : len(first)-1]
			if _, ok := timelineLabels[marker]; !ok {
				return nil
			}
			title = rest
		}
		if when == "" || title == "" {
			return nil
		}
		current = &timelineEvent{when: when, marker: marker, title: title}
		current.Lines().Append(line)
		events = append(events, current)
	}
	return events
}

func timelineField(line string) (string, string) {
	if i := strings.IndexAny(line, " \t"); i >= 0 {
		return line[:i], strings.TrimLeft(line[i:], " \t")
	}
	return line, ""
}

var timelineLabels = map[string]string{
	"done": "已完成", "active": "进行中", "todo": "待处理", "flag": "里程碑",
}

func renderTimeline(w util.BufWriter, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString("<ol class=\"m2h-timeline\" role=\"list\">\n")
	} else {
		_, _ = w.WriteString("</ol>\n")
	}
	return ast.WalkContinue, nil
}

func renderTimelineEvent(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		_, _ = w.WriteString("</div></li>\n")
		return ast.WalkContinue, nil
	}
	event := node.(*timelineEvent)
	class := "m2h-timeline-event"
	if event.marker != "" {
		class += " m2h-timeline-" + event.marker
	}
	_, _ = fmt.Fprintf(w, `<li class="%s"><span class="m2h-timeline-date">%s</span>`, class, html.EscapeString(event.when))
	if event.marker == "" || event.marker == "active" {
		_, _ = w.WriteString(`<span class="m2h-timeline-track" aria-hidden="true"></span>`)
	} else {
		_, _ = fmt.Fprintf(w, `<span class="m2h-timeline-track" role="img" aria-label="%s"></span>`, timelineLabels[event.marker])
	}
	_, _ = fmt.Fprintf(w, `<div class="m2h-timeline-content"><div class="m2h-timeline-title">%s`, html.EscapeString(event.title))
	if event.marker == "active" {
		_, _ = fmt.Fprintf(w, `<span class="m2h-timeline-badge">%s</span>`, timelineLabels[event.marker])
	}
	_, _ = w.WriteString("</div>\n")
	return ast.WalkContinue, nil
}
