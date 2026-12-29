package markdown

import (
	"bytes"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"
)

// byteRange is one half-open [start, stop) span of the source.
type byteRange struct {
	start int
	stop  int
}

// literalRanges collects math nodes, literal code, timeline headers
// and inline code span contents. Everything
// inside them is literal text the link and footnote parsers never saw, so
// the source scan must never report syntax found there. Ranges come from the
// AST rather than a hand-rolled block parser, which keeps the scan in lock
// step with real parsing — including indented code inside list items and
// code spans inside blockquotes.
func literalRanges(document ast.Node) []byteRange {
	ranges := make([]byteRange, 0)
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch typed := node.(type) {
		case *mathInline:
			ranges = append(ranges, byteRange{start: typed.segment.Start, stop: typed.segment.Stop})
		case *mathBlock, *ast.CodeBlock, *ast.FencedCodeBlock, *timelineEvent:
			// Only the event headers are literal inside a parsed timeline.
			if block, ok := node.(*ast.FencedCodeBlock); ok && isTimeline(block) {
				return ast.WalkContinue, nil
			}
			lines := typed.Lines()
			if lines.Len() == 0 {
				return ast.WalkContinue, nil
			}
			ranges = append(ranges, byteRange{
				start: lines.At(0).Start,
				stop:  lines.At(lines.Len() - 1).Stop,
			})
		case *ast.CodeSpan:
			for child := typed.FirstChild(); child != nil; child = child.NextSibling() {
				if text, ok := child.(*ast.Text); ok {
					ranges = append(ranges, byteRange{start: text.Segment.Start, stop: text.Segment.Stop})
				}
			}
		}
		return ast.WalkContinue, nil
	})
	return ranges
}

// rawHTMLRanges collects the exact byte ranges Goldmark passes through as raw
// HTML: whole HTML blocks (comment blocks among them) and individual inline
// raw-HTML tag/comment nodes. Text between inline tags remains ordinary
// Markdown source and must stay scannable — CommonMark parses, for example,
// the emphasis in <del>*text*</del> even though the tags themselves are raw.
func rawHTMLRanges(document ast.Node) []byteRange {
	ranges := make([]byteRange, 0)
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch typed := node.(type) {
		case *ast.HTMLBlock:
			lines := typed.Lines()
			if lines.Len() == 0 {
				return ast.WalkContinue, nil
			}
			start := lines.At(0).Start
			stop := lines.At(lines.Len() - 1).Stop
			if typed.HasClosure() && typed.ClosureLine.Stop > stop {
				stop = typed.ClosureLine.Stop
			}
			ranges = append(ranges, byteRange{start: start, stop: stop})
		case *ast.RawHTML:
			if typed.Segments.Len() == 0 {
				return ast.WalkContinue, nil
			}
			first := typed.Segments.At(0)
			last := typed.Segments.At(typed.Segments.Len() - 1)
			ranges = append(ranges, byteRange{start: first.Start, stop: last.Stop})
		}
		return ast.WalkContinue, nil
	})
	sort.Slice(ranges, func(left, right int) bool {
		return ranges[left].start < ranges[right].start
	})
	return ranges
}

// inlineSyntaxRanges protects badge labels and inline link destinations and
// titles. Brackets there cannot start a nested reference or footnote.
func inlineSyntaxRanges(document ast.Node, source []byte) []byteRange {
	ranges := make([]byteRange, 0)
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var reference *ast.ReferenceLink
		switch typed := node.(type) {
		case *badgeNode:
			// Include both brackets. A label such as :badge[^2^] would
			// otherwise look like a footnote to the source scanner.
			if label, ok := typed.FirstChild().(*ast.Text); ok {
				ranges = append(ranges, byteRange{start: label.Segment.Start - 1, stop: label.Segment.Stop + 1})
			}
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			reference = typed.Reference
		case *ast.Image:
			reference = typed.Reference
		default:
			return ast.WalkContinue, nil
		}
		open := node.Pos()
		if open < 0 || open >= len(source) {
			return ast.WalkContinue, nil
		}
		if source[open] == '!' {
			open++
		}
		if open >= len(source) || source[open] != '[' {
			return ast.WalkContinue, nil
		}
		// In an accepted link or image such as [^2^](unit.md), the
		// opening bracket cannot also introduce a footnote.
		if open+1 < len(source) && source[open+1] == '^' {
			ranges = append(ranges, byteRange{start: open, stop: open + 1})
		}
		if reference != nil {
			return ast.WalkContinue, nil
		}
		textClose, found := matchBracket(source, open, true)
		if !found || textClose+1 >= len(source) || source[textClose+1] != '(' {
			return ast.WalkContinue, nil
		}
		if stop, ok := inlineLinkSyntaxEnd(source, textClose+1); ok {
			ranges = append(ranges, byteRange{start: textClose + 1, stop: stop})
		}
		return ast.WalkContinue, nil
	})
	return ranges
}

// inlineLinkSyntaxEnd returns the offset just past an accepted inline link's
// closing parenthesis. It mirrors Goldmark's destination/title grammar only
// to recover a position after the AST has already established acceptance.
func inlineLinkSyntaxEnd(source []byte, open int) (int, bool) {
	index := skipInlineLinkSpace(source, open+1)
	if index >= len(source) {
		return 0, false
	}
	if source[index] == ')' {
		return index + 1, true
	}

	if source[index] == '<' {
		index++
		closed := false
		for index < len(source) {
			switch source[index] {
			case '\\':
				index += 2
			case '>':
				index++
				closed = true
			default:
				index++
			}
			if closed {
				break
			}
		}
		if !closed {
			return 0, false
		}
	} else {
		depth := 0
		for index < len(source) {
			current := source[index]
			switch {
			case current == '\\':
				index += 2
			case current == '(':
				depth++
				index++
			case current == ')' && depth == 0:
				return index + 1, true
			case current == ')':
				depth--
				index++
			case isASCIISpace(current):
				goto title
			default:
				index++
			}
		}
		return 0, false
	}

title:
	index = skipInlineLinkSpace(source, index)
	if index >= len(source) {
		return 0, false
	}
	if source[index] == ')' {
		return index + 1, true
	}
	opener := source[index]
	if opener != '\'' && opener != '"' && opener != '(' {
		return 0, false
	}
	closer := opener
	if opener == '(' {
		closer = ')'
	}
	index++
	for index < len(source) {
		if source[index] == '\\' {
			index += 2
			continue
		}
		if source[index] == closer {
			index++
			index = skipInlineLinkSpace(source, index)
			if index < len(source) && source[index] == ')' {
				return index + 1, true
			}
			return 0, false
		}
		index++
	}
	return 0, false
}

func skipInlineLinkSpace(source []byte, index int) int {
	for index < len(source) && isASCIISpace(source[index]) {
		index++
	}
	return index
}

// pendingFence is one fenced code block whose opener line the AST gives no
// anchor for — no content lines and no info string — held until the walk
// reaches a later offset that bounds where its opener can sit.
type pendingFence struct {
	index int // position in the fences slice
	lower int // source offset the walk had consumed when the block appeared
}

// extractFences walks the AST's fenced code blocks, recovering each opener
// line's position and span from the source. Whether something is a fence and
// what language it carries is the parser's verdict alone: a line scanner
// guessing at raw text gets containers wrong (blockquote and list item lines
// carry their marker before the fence) and counts fence-looking lines inside
// raw HTML blocks. Only the position is recovered here — the AST keeps a
// fence's content but strips the fence lines themselves. The opener lines
// come back as protected ranges: their info strings are literal text.
//
// Closure is decided the same way — by the parser, not by prefix guessing:
// the closing fence, when present, is exactly the line after the block's
// last content line (CommonMark puts nothing between content and closer;
// blank lines are content). That line closed the fence only when the parser
// handed it to nothing else: a dedented or re-marked line has already left
// the fence's container and becomes the first line of a new node, so it can
// no longer close anything.
func extractFences(document ast.Node, source []byte) ([]CodeFence, []byteRange) {
	locator := newSourceLocator(source)
	fences := make([]CodeFence, 0)
	openers := make([]byteRange, 0)
	contentStops := make([]int, 0)
	occupied := make([]int, 0)
	cursor := 0
	pending := make([]pendingFence, 0)

	// resolve locates every pending opener. The window since a fence's lower
	// bound holds nothing but that fence's own lines, so the first
	// fence-shaped line in it is the opener; consecutive fences resolve in
	// order, each search resuming past the previous fence's closing line.
	resolve := func(upper int) {
		after := 0
		for _, fence := range pending {
			opener, past, found := locateFencePair(source, locator, max(fence.lower, after), upper)
			if !found {
				continue
			}
			line, column := locator.locate(opener)
			fences[fence.index].Position = Position{Line: line, Column: column}
			openers[fence.index] = lineSpan(source, opener)
			occupied = append(occupied, opener)
			after = past
		}
		pending = pending[:0]
	}

	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if start, ok := nodeOffset(node); ok {
			// A node with a source position bounds every still-pending fence.
			resolve(start)
			occupied = append(occupied, start)
		}
		if end, ok := nodeSourceEnd(node); ok && end > cursor {
			cursor = end
		}
		block, ok := node.(*ast.FencedCodeBlock)
		if !ok {
			return ast.WalkContinue, nil
		}
		index := len(fences)
		fences = append(fences, CodeFence{Language: string(block.Language(source))})
		openers = append(openers, byteRange{})
		contentStop := -1
		if lines := block.Lines(); lines.Len() > 0 {
			contentStop = lines.At(lines.Len() - 1).Stop
		}
		contentStops = append(contentStops, contentStop)
		if anchor, hasContent := fenceAnchor(block); anchor >= 0 {
			var opener int
			if hasContent {
				// The first content line follows the opener line directly;
				// the segment itself may start mid-line (container prefix).
				opener = locator.previousLineStart(anchor)
			} else {
				// The info string is part of the opener line itself.
				opener = locator.lineStart(anchor)
			}
			line, column := locator.locate(opener)
			fences[index].Position = Position{Line: line, Column: column}
			openers[index] = lineSpan(source, opener)
			occupied = append(occupied, opener)
		} else {
			pending = append(pending, pendingFence{index: index, lower: cursor})
		}
		return ast.WalkContinue, nil
	})
	resolve(len(source))

	// The closer check below consults the occupied offsets once per fence;
	// sorted and deduplicated they answer in logarithmic time instead of a
	// rescan that would multiply fence count by node count.
	sort.Ints(occupied)
	occupied = slices.Compact(occupied)

	for index := range fences {
		if openers[index].start == 0 && openers[index].stop == 0 {
			// An opener the locator could not recover carries no closer
			// either; leave it unreported rather than guess.
			continue
		}
		opener := openers[index].start
		candidate := contentStops[index]
		if candidate < 0 {
			// A content-less fence: the closer, if any, is the next line.
			candidate = min(lineStartStop(source, opener)+1, len(source))
		}
		fences[index].Closed = fenceCloseValid(source, opener, candidate, occupied)
	}
	return fences, openers
}

// fenceCloseValid reports whether the candidate line — the one right after a
// fence's last content, or right after its opener when it has none — is that
// fence's explicit closing line. The line must belong to no other node
// (offsets records every node start and located fence opener, sorted and
// deduplicated, consulted by binary search), must open with a run of the
// opener's own fence character at least as long, and may carry nothing but
// blanks after the run — the exact shape CommonMark closes fences by.
func fenceCloseValid(source []byte, opener int, candidate int, offsets []int) bool {
	if candidate >= len(source) {
		// No line left: the fence ran to the end of the file.
		return false
	}
	stop := lineStartStop(source, candidate)
	if next := sort.SearchInts(offsets, candidate); next < len(offsets) && offsets[next] < stop {
		return false
	}
	char, openRun, prefixed := fenceRun(source[opener:lineStartStop(source, opener)])
	if !prefixed {
		return false
	}
	content := source[candidate:stop][containerPrefixLength(source[candidate:stop]):]
	run := 0
	for run < len(content) && content[run] == char {
		run++
	}
	return run >= openRun && util.IsBlank(content[run:])
}

// fenceAnchor returns a source offset that locates a fence's opener line:
// the first content line (whose start the opener line directly precedes), or
// the info string (which is part of the opener line). hasContent tells the
// two apart; (-1, false) means the bare fence carries neither.
func fenceAnchor(block *ast.FencedCodeBlock) (anchor int, hasContent bool) {
	if lines := block.Lines(); lines.Len() > 0 {
		return lines.At(0).Start, true
	}
	if block.Info != nil {
		return block.Info.Segment.Start, false
	}
	return -1, false
}

// nodeSourceEnd returns the offset just past a node's own source text, for
// walk-position tracking: text segments for inline nodes, block lines for
// block nodes. Nodes carrying no position (an entity string, an empty fence)
// report false and leave the cursor alone.
func nodeSourceEnd(node ast.Node) (int, bool) {
	switch typed := node.(type) {
	case *ast.Text:
		return typed.Segment.Stop, true
	case *ast.RawHTML:
		if typed.Segments.Len() > 0 {
			return typed.Segments.At(typed.Segments.Len() - 1).Stop, true
		}
	}
	// Lines() panics on inline nodes; only block nodes carry block lines.
	if node.Type() != ast.TypeBlock {
		return 0, false
	}
	if lines := node.Lines(); lines != nil && lines.Len() > 0 {
		return lines.At(lines.Len() - 1).Stop, true
	}
	return 0, false
}

// locateFencePair locates a bare fence's opener line between lower and
// upper, plus the offset just past its closing line. The first line whose
// content — after any container prefix of blockquote and list markers —
// opens a fence run is the opener; the closer is the next line whose run of
// the same character is at least as long, trailing nothing but spaces, and
// an unclosed fence runs to upper.
func locateFencePair(source []byte, locator sourceLocator, lower int, upper int) (int, int, bool) {
	for index := sort.SearchInts(locator.lineStarts, lower); index < len(locator.lineStarts); index++ {
		opener := locator.lineStarts[index]
		if opener >= upper {
			break
		}
		char, run, prefixed := fenceRun(source[opener:lineStartStop(source, opener)])
		if !prefixed || run < 3 {
			continue
		}
		return opener, locateFenceClose(source, locator, index+1, char, run, upper), true
	}
	return 0, 0, false
}

// locateFenceClose returns the offset just past the closing fence line at or
// after the given line index, or upper when the fence never closes.
func locateFenceClose(source []byte, locator sourceLocator, index int, char byte, run int, upper int) int {
	for ; index < len(locator.lineStarts); index++ {
		start := locator.lineStarts[index]
		if start >= upper {
			break
		}
		line := source[start:lineStartStop(source, start)]
		content := line[containerPrefixLength(line):]
		length := 0
		for length < len(content) && content[length] == char {
			length++
		}
		if length >= run && util.IsBlank(content[length:]) {
			return min(start+len(line)+1, len(source))
		}
	}
	return upper
}

// fenceRun reports the fence character and run length a line opens with
// after any container prefix, or prefixed=false when the line does not open
// with a fence run.
func fenceRun(line []byte) (char byte, run int, prefixed bool) {
	content := line[containerPrefixLength(line):]
	if len(content) < 3 {
		return 0, 0, false
	}
	char = content[0]
	if char != '`' && char != '~' {
		return 0, 0, false
	}
	for run < len(content) && content[run] == char {
		run++
	}
	if run < 3 {
		return 0, 0, false
	}
	return char, run, true
}

// containerPrefixLength counts the bytes a container can put before a fence
// opener — blockquote markers, list markers and the indentation around
// them.
func containerPrefixLength(line []byte) int {
	index := 0
	for index < len(line) {
		current := line[index]
		switch {
		case current == ' ' || current == '\t' || current == '>' || current == '-' || current == '+' || current == '*' || current == ')' || current == '.' || (current >= '0' && current <= '9'):
			index++
		default:
			return index
		}
	}
	return index
}

// lineStartStop returns the offset of the newline ending the line that
// starts at start, or the end of source for the last line.
func lineStartStop(source []byte, start int) int {
	if index := bytes.IndexByte(source[start:], '\n'); index >= 0 {
		return start + index
	}
	return len(source)
}

// lineSpan returns the [start, stop) span of the line starting at start,
// newline excluded.
func lineSpan(source []byte, start int) byteRange {
	return byteRange{start: start, stop: lineStartStop(source, start)}
}

// sourceScanner walks one document's source once, recovering syntax the
// final AST can no longer represent: uses the parser rejected. It never
// re-parses what the AST still knows — headings, resolved references, tables
// and fenced code blocks come from the AST — and never reports anything
// inside code, because code is literal text no parser ever interpreted.
type sourceScanner struct {
	source       []byte
	locator      sourceLocator
	code         []byteRange // AST code ranges, sorted by start
	rawHTML      []byteRange // AST raw HTML ranges, sorted by start
	inlineSyntax []byteRange // badge labels and inline link destinations/titles
	fenceLines   []byteRange // the fence opener lines, from the AST fences
}

// CodeFence is one fenced code block the parser accepted. The AST keeps the
// content lines but strips the fence lines, so only the opener position is
// recovered from the source. Position is the opening fence line, column 1.
// Closed reports whether the source carries an explicit closing fence line:
// CommonMark lets a fence end implicitly at the end of the file or its
// container, which still parses but usually means the author lost the
// closer.
type CodeFence struct {
	Language string
	Position Position
	Closed   bool
}

// newSourceScanner prepares a scan over source, skipping the protected code,
// raw HTML, inline syntax and fence ranges the AST identified.
func newSourceScanner(source []byte, code []byteRange, rawHTML []byteRange, inlineSyntax []byteRange, fenceLines []byteRange) *sourceScanner {
	scanner := &sourceScanner{
		source:       source,
		locator:      newSourceLocator(source),
		code:         code,
		rawHTML:      rawHTML,
		inlineSyntax: inlineSyntax,
		fenceLines:   fenceLines,
	}
	sort.Slice(scanner.code, func(left, right int) bool {
		return scanner.code[left].start < scanner.code[right].start
	})
	sort.Slice(scanner.rawHTML, func(left, right int) bool {
		return scanner.rawHTML[left].start < scanner.rawHTML[right].start
	})
	sort.Slice(scanner.inlineSyntax, func(left, right int) bool {
		return scanner.inlineSyntax[left].start < scanner.inlineSyntax[right].start
	})
	return scanner
}

// inCode reports whether offset sits inside literal code/math or a fence line,
// where nothing the scanner looks for can be real syntax.
func (scanner *sourceScanner) inCode(offset int) bool {
	index := sort.Search(len(scanner.code), func(index int) bool {
		return scanner.code[index].stop > offset
	})
	if index < len(scanner.code) && scanner.code[index].start <= offset {
		return true
	}
	for _, span := range scanner.fenceLines {
		if span.start <= offset && offset < span.stop {
			return true
		}
	}
	return false
}

// protected reports whether offset sits anywhere the Markdown parser never
// interprets brackets: badges, code, fence lines, exact raw-HTML nodes, or the
// destination/title syntax of an accepted inline link. The syntax candidate
// scans stop here; the unicode scan is a source-quality scan and keeps a
// wider domain, using inCode alone.
func (scanner *sourceScanner) protected(offset int) bool {
	if scanner.inCode(offset) {
		return true
	}
	index := sort.Search(len(scanner.rawHTML), func(index int) bool {
		return scanner.rawHTML[index].stop > offset
	})
	if index < len(scanner.rawHTML) && scanner.rawHTML[index].start <= offset {
		return true
	}
	index = sort.Search(len(scanner.inlineSyntax), func(index int) bool {
		return scanner.inlineSyntax[index].stop > offset
	})
	return index < len(scanner.inlineSyntax) && scanner.inlineSyntax[index].start <= offset
}

// undefinedReferences returns the located reference uses whose labels the
// parser rejected, in source order, at most as many per label as the parser
// rejected — the scan can find bracket pairs the parser never attempted to
// resolve (inside a link title, say), and those must not become diagnostics.
// Only the explicit [text][label] and collapsed [text][] forms express clear
// reference intent; a bare [label] is bracketed prose far more often than a
// broken shortcut link, so it is deliberately not reported (a defined
// [label] still resolves and never reaches this list either way).
func (scanner *sourceScanner) undefinedReferences(missing map[string]int) []ReferenceUse {
	remaining := make(map[string]int, len(missing))
	maps.Copy(remaining, missing)
	uses := make([]ReferenceUse, 0)
	for _, candidate := range scanner.referenceUseCandidates() {
		label := NormalizeReferenceLabel(candidate.label)
		if remaining[label] > 0 {
			remaining[label]--
			uses = append(uses, ReferenceUse{Label: candidate.label, Position: candidate.position})
		}
	}
	return uses
}

// referenceUseCandidate is one [text][label] or [text][] occurrence in
// unprotected source.
type referenceUseCandidate struct {
	label    string
	position Position
}

// referenceUseCandidates finds every explicit reference-style use —
// [text][label] and the collapsed [text][], with an optional ! image
// marker — in unprotected source. Bracket matching is nesting-aware for the
// text part (link text may contain balanced brackets) and first-closing for
// the label part, mirroring how Goldmark closes the two bracket groups.
// Escaped brackets never match, and no bracket search crosses a blank line.
func (scanner *sourceScanner) referenceUseCandidates() []referenceUseCandidate {
	candidates := make([]referenceUseCandidate, 0)
	source := scanner.source
	for offset := 0; offset < len(source); {
		switch current := source[offset]; current {
		case '\\':
			// An escaped character can never open a bracket.
			offset += 2
			continue
		case '[':
			if !scanner.protected(offset) {
				textClose, found := matchBracket(source, offset, true)
				if found && textClose+1 < len(source) && source[textClose+1] == '[' && !scanner.protected(textClose+1) {
					labelOpen := textClose + 1
					if labelClose, ok := matchBracket(source, labelOpen, false); ok {
						label := source[labelOpen+1 : labelClose]
						if len(label) == 0 {
							// Collapsed use: the label is the link text itself.
							label = source[offset+1 : textClose]
						}
						if NormalizeReferenceLabel(string(label)) != "" {
							line, column := scanner.locator.locate(offset)
							candidates = append(candidates, referenceUseCandidate{
								label:    string(label),
								position: Position{Line: line, Column: column},
							})
						}
						offset = labelClose + 1
						continue
					}
				}
			}
			offset++
		default:
			offset++
		}
	}
	return candidates
}

// footnoteUseCandidate is one [^label] occurrence in unprotected source.
type footnoteUseCandidate struct {
	label    string
	position Position
}

// undefinedFootnotes returns the located [^label] uses whose label no
// definition matches. Unlike link references, an unresolved footnote leaves
// plain text with no parser hook to observe, so candidates are compared
// against the collected definitions by exact bytes — the comparison
// Goldmark's own footnote parser applies.
func (scanner *sourceScanner) undefinedFootnotes(definitions []Footnote) []FootnoteReference {
	defined := make(map[string]struct{}, len(definitions))
	for _, footnote := range definitions {
		defined[footnote.Label] = struct{}{}
	}
	uses := make([]FootnoteReference, 0)
	for _, candidate := range scanner.footnoteUseCandidates() {
		if _, resolved := defined[candidate.label]; !resolved {
			uses = append(uses, FootnoteReference{Label: candidate.label, Position: candidate.position})
		}
	}
	return uses
}

// footnoteUseCandidates finds every [^label] form in unprotected source.
// The label closes on the same line — the footnote parser never scans past
// a newline — and escaped brackets never match.
func (scanner *sourceScanner) footnoteUseCandidates() []footnoteUseCandidate {
	candidates := make([]footnoteUseCandidate, 0)
	source := scanner.source
	for offset := 0; offset < len(source); offset++ {
		if source[offset] == '\\' {
			offset++
			continue
		}
		if source[offset] != '[' || offset+1 >= len(source) || source[offset+1] != '^' || scanner.protected(offset) {
			continue
		}
		labelStart := offset + 2
		close := bytes.IndexByte(source[labelStart:], ']')
		if close < 0 {
			continue
		}
		close += labelStart
		// The label must close on the same line it opened.
		if bytes.IndexByte(source[labelStart:close], '\n') >= 0 {
			continue
		}
		label := source[labelStart:close]
		if len(bytes.TrimSpace(label)) == 0 {
			continue
		}
		line, column := scanner.locator.locate(offset)
		candidates = append(candidates, footnoteUseCandidate{
			label:    string(label),
			position: Position{Line: line, Column: column},
		})
		offset = close
	}
	return candidates
}

// reversedLinks finds (text)[destination] forms in unprotected source where
// the destination clearly reads as a URL or path. The parenthesized-then-
// bracketed shape also occurs in ordinary prose — f(x)[0], array[index] —
// so only destinations that obviously name a target count, trading recall
// for precision: a vague case unreported beats a correct one falsely
// flagged.
func (scanner *sourceScanner) reversedLinks() []ReversedLink {
	links := make([]ReversedLink, 0)
	source := scanner.source
	for offset := 0; offset < len(source); offset++ {
		switch source[offset] {
		case '\\':
			offset++
		case '(':
			if scanner.protected(offset) {
				continue
			}
			close := bytes.IndexByte(source[offset+1:], ')')
			if close < 0 {
				continue
			}
			close += offset + 1
			// A link typo sits on one line; text spanning lines is prose.
			if bytes.IndexByte(source[offset+1:close], '\n') >= 0 {
				continue
			}
			destinationOpen := close + 1
			if destinationOpen >= len(source) || source[destinationOpen] != '[' || scanner.protected(destinationOpen) {
				continue
			}
			destinationClose := bytes.IndexByte(source[destinationOpen+1:], ']')
			if destinationClose < 0 {
				continue
			}
			destinationClose += destinationOpen + 1
			if bytes.IndexByte(source[destinationOpen+1:destinationClose], '\n') >= 0 {
				continue
			}
			text := bytes.TrimSpace(source[offset+1 : close])
			destination := string(source[destinationOpen+1 : destinationClose])
			if len(text) == 0 || !looksLikeDestination(destination) {
				continue
			}
			line, column := scanner.locator.locate(offset)
			links = append(links, ReversedLink{
				Text:        string(text),
				Destination: destination,
				Position:    Position{Line: line, Column: column},
			})
			offset = destinationClose
		}
	}
	return links
}

// destinationExtensions are the suffixes that make a dot-suffixed token read
// as a file target. A bare dot is prose far more often than a link — version
// numbers like v1.2, section numbers like 1.2.3 — so only known extensions
// count, trading recall for precision like the rest of this heuristic.
var destinationExtensions = map[string]bool{
	"md": true, "markdown": true, "mdx": true,
	"html": true, "htm": true,
	"pdf": true, "epub": true,
	"png": true, "jpg": true, "jpeg": true, "gif": true, "svg": true,
	"webp": true, "bmp": true, "ico": true, "avif": true,
	"js": true, "mjs": true, "ts": true, "css": true,
	"json": true, "yaml": true, "yml": true, "toml": true, "xml": true,
	"csv": true, "tsv": true, "txt": true, "rst": true, "adoc": true, "tex": true,
	"zip": true, "tar": true, "gz": true, "7z": true,
	"doc": true, "docx": true, "xls": true, "xlsx": true, "ppt": true, "pptx": true,
}

// looksLikeDestination reports whether a bracketed value obviously names a
// link target: a known scheme, an anchor, a rooted or relative path, or a
// token with a known file extension.
func looksLikeDestination(destination string) bool {
	switch {
	case destination == "":
		return false
	case strings.HasPrefix(destination, "http://"),
		strings.HasPrefix(destination, "https://"),
		strings.HasPrefix(destination, "mailto:"),
		strings.HasPrefix(destination, "tel:"),
		strings.HasPrefix(destination, "#"),
		strings.HasPrefix(destination, "./"),
		strings.HasPrefix(destination, "../"),
		strings.HasPrefix(destination, "/"):
		return true
	}
	if strings.ContainsAny(destination, " \t") {
		return false
	}
	if strings.Contains(destination, "/") {
		return true
	}
	dot := strings.LastIndex(destination, ".")
	if dot <= 0 {
		return false
	}
	return destinationExtensions[strings.ToLower(destination[dot+1:])]
}

// mojibakePatterns are multi-character UTF-8 signatures of text that was
// decoded as Latin-1 and re-encoded: curly punctuation ("â€™"), accented
// letters ("Ã©"), an embedded BOM ("ï»¿") and the prefix of a truncated
// four-byte emoji ("ðŸ"). Single characters like a lone Ã or Â never
// appear here — they are legitimate letters in several languages.
var mojibakePatterns = []string{
	"â€™", "â€œ", "â€", "â€“", "â€”", "â€¦",
	"Ã©", "Ã¨", "Ã«", "Ã±", "Ã¼", "Ã¶", "Ã¤", "Ã§",
	"Â«", "Â»", "Â°", "Â ",
	"ï»¿",
	"ðŸ",
}

// invisibleNames maps the invisible characters the scan tracks to their
// code point names. ZWJ (U+200D) and variation selectors (U+FE0F) are
// deliberately absent: emoji sequences like ❤️ and 👩‍❤️‍👨 depend on them.
var invisibleNames = map[rune]string{
	0x00AD: "SOFT HYPHEN",
	0x200B: "ZERO WIDTH SPACE",
	0x2060: "WORD JOINER",
	0xFEFF: "ZERO WIDTH NO-BREAK SPACE",
	// Bidi embeddings and overrides can flip or scramble surrounding text —
	// suspicious wherever they appear.
	0x202A: "LEFT-TO-RIGHT EMBEDDING",
	0x202B: "RIGHT-TO-LEFT EMBEDDING",
	0x202C: "POP DIRECTIONAL FORMATTING",
	0x202D: "LEFT-TO-RIGHT OVERRIDE",
	0x202E: "RIGHT-TO-LEFT OVERRIDE",
	0x2066: "LEFT-TO-RIGHT ISOLATE",
	0x2067: "RIGHT-TO-LEFT ISOLATE",
	0x2068: "FIRST STRONG ISOLATE",
	0x2069: "POP DIRECTIONAL ISOLATE",
}

// alwaysSuspicious reports whether an invisible character is suspicious in
// any position: the bidi embedding and override controls.
func alwaysSuspicious(char rune) bool {
	return (char >= 0x202A && char <= 0x202E) || (char >= 0x2066 && char <= 0x2069)
}

// unicodeFindings reports mojibake signatures and suspicious invisible
// characters outside code. Raw HTML is fair game here — the broken bytes
// ship to the browser inside it too — so the scan skips code alone, a wider
// domain than the syntax scans' protected(). Invisible characters only
// count in suspicious positions — line start or end, next to whitespace, or
// in a consecutive run — because legitimate text uses them in far more
// places than attacks do.
func (scanner *sourceScanner) unicodeFindings() ([]Mojibake, []InvisibleCharacter) {
	mojibake := make([]Mojibake, 0)
	for _, pattern := range mojibakePatterns {
		signature := []byte(pattern)
		for offset := bytes.Index(scanner.source, signature); offset >= 0; {
			if !scanner.inCode(offset) {
				line, column := scanner.locator.locate(offset)
				mojibake = append(mojibake, Mojibake{Pattern: pattern, Position: Position{Line: line, Column: column}})
			}
			next := bytes.Index(scanner.source[offset+1:], signature)
			if next < 0 {
				break
			}
			offset += 1 + next
		}
	}

	invisible := make([]InvisibleCharacter, 0)
	source := scanner.source
	for offset, char := range string(source) {
		name, tracked := invisibleNames[char]
		if !tracked || scanner.inCode(offset) {
			continue
		}
		if alwaysSuspicious(char) || scanner.suspiciousPosition(offset, char) {
			line, column := scanner.locator.locate(offset)
			invisible = append(invisible, InvisibleCharacter{Rune: char, Name: name, Position: Position{Line: line, Column: column}})
		}
	}
	return mojibake, invisible
}

// suspiciousPosition reports whether an invisible character at offset sits
// where legitimate text would not put it: the start or end of a line, next
// to whitespace, or directly beside another invisible character.
func (scanner *sourceScanner) suspiciousPosition(offset int, char rune) bool {
	source := scanner.source
	previous, previousWidth := lastRuneBefore(source, offset)
	next, nextWidth := nextRuneAfter(source, offset+len(string(char)))

	if offset == 0 || previous == '\n' {
		return true // line start
	}
	if offset+len(string(char)) >= len(source) || next == '\n' {
		return true // line end
	}
	if previous == ' ' || previous == '\t' || next == ' ' || next == '\t' {
		return true // adjacent whitespace
	}
	if previousWidth > 0 {
		if _, invisible := invisibleNames[previous]; invisible {
			return true
		}
	}
	if nextWidth > 0 {
		if _, invisible := invisibleNames[next]; invisible {
			return true
		}
	}
	return false
}

// lastRuneBefore decodes the rune ending at offset with its byte width.
func lastRuneBefore(source []byte, offset int) (rune, int) {
	if offset <= 0 {
		return 0, 0
	}
	decoded, size := utf8.DecodeLastRune(source[:offset])
	return decoded, size
}

// nextRuneAfter decodes the rune starting at offset with its byte width.
func nextRuneAfter(source []byte, offset int) (rune, int) {
	if offset >= len(source) {
		return 0, 0
	}
	decoded, size := utf8.DecodeRune(source[offset:])
	return decoded, size
}

// matchBracket returns the index of the ']' closing the '[' at open. With
// nesting, inner '[' increase the depth (balanced link text); without it the
// first ']' closes, mirroring Goldmark's non-nesting reference-label
// closure. Backslash escapes skip their character and a blank line ends the
// search, because no inline construct spans paragraphs.
func matchBracket(source []byte, open int, nesting bool) (int, bool) {
	depth := 1
	for offset := open + 1; offset < len(source); offset++ {
		switch source[offset] {
		case '\\':
			offset++
		case '\n':
			if offset+1 < len(source) && source[offset+1] == '\n' {
				return 0, false
			}
		case '[':
			if nesting {
				depth++
			}
		case ']':
			depth--
			if depth == 0 {
				return offset, true
			}
		}
	}
	return 0, false
}

// conflictState tracks how much of a conflict block the scanner has seen.
type conflictState uint8

const (
	conflictNone conflictState = iota
	conflictOurs
	conflictBase
	conflictTheirs
)

// ScanFrontMatterMergeConflicts reports unresolved Git merge-conflict
// markers inside a document's leading frontmatter block only. It exists for
// the frontmatter-parse-failure path: no AST can be built for such a
// document, so a full-source scan would misread conflict examples in the
// body — fenced or not — as real conflicts, while a genuine conflict inside
// the frontmatter is often what broke the YAML. The scan therefore covers
// the frontmatter's own bytes, delimiters included, and nothing after them;
// it reuses the exact detector the AST-based scan runs, and the verdict
// never depends on Git state or external commands. Positions are file-level:
// the frontmatter is a prefix of the source.
func ScanFrontMatterMergeConflicts(source []byte) []MergeConflict {
	_, body, ok := splitFrontMatter(source)
	if !ok {
		// ParseFrontMatter only fails once a closing delimiter confirmed the
		// block, so this is defensive: without a block there is nothing to scan.
		return nil
	}
	return scanMergeConflicts(source[:len(source)-len(body)], nil)
}

// mergeConflicts finds unresolved Git merge-conflict markers in unprotected
// source. Markers inside code, math, fence lines or raw HTML are examples,
// not conflicts, and a skipped marker never arms or closes the machine.
func (scanner *sourceScanner) mergeConflicts() []MergeConflict {
	return scanMergeConflicts(scanner.source, scanner.protected)
}

// scanMergeConflicts walks the source line by line through a small state
// machine: `<<<<<<<` arms a candidate, `|||||||` optionally enters the diff3
// base section, `=======` separates the two sides and `>>>>>>>` closes and
// reports the block once, at its opener. A lone `=======` is also a Setext
// underline and a lone `>>>>>>>` ordinary prose, so neither reports outside
// an armed block; an opener still armed at end of file is residue and
// reports. A second opener while a block is open keeps the first position —
// Git never nests conflict markers.
func scanMergeConflicts(source []byte, skip func(int) bool) []MergeConflict {
	conflicts := make([]MergeConflict, 0)
	locator := newSourceLocator(source)
	state := conflictNone
	opener := 0
	report := func(offset int) {
		line, column := locator.locate(offset)
		conflicts = append(conflicts, MergeConflict{Position: Position{Line: line, Column: column}})
	}
	for index := 0; index < len(locator.lineStarts); index++ {
		offset := locator.lineStarts[index]
		// Classify the line before consulting protection: the marker test is
		// a bounded byte scan, while skip() cascades into protected-range
		// lookups, so marker-free lines — almost every line of a healthy
		// document — must never pay for them.
		char := conflictMarker(source[offset:lineStartStop(source, offset)])
		if char == 0 {
			continue
		}
		if skip != nil && skip(offset) {
			continue
		}
		switch char {
		case '<':
			if state == conflictNone {
				state = conflictOurs
				opener = offset
			}
		case '|':
			if state == conflictOurs {
				state = conflictBase
			}
		case '=':
			if state == conflictOurs || state == conflictBase {
				state = conflictTheirs
			}
		case '>':
			if state != conflictNone {
				report(opener)
				state = conflictNone
			}
		}
	}
	if state != conflictNone {
		report(opener)
	}
	return conflicts
}

// conflictMarker classifies one line as a Git conflict marker and returns
// its character, or 0 for any other line. A marker is a run of at least 7
// identical `<`, `|`, `=` or `>` characters at the very start of the line;
// the opener, diff3 base and closer may carry a branch label after a single
// separator space (`<<<<<<< HEAD`), while the `=======` separator is bare —
// a labeled equals run is ordinary text, and so is a run butted against its
// label (`<<<<<<<HEAD`).
func conflictMarker(line []byte) byte {
	if len(line) == 0 {
		return 0
	}
	char := line[0]
	switch char {
	case '<', '|', '=', '>':
	default:
		return 0
	}
	run := 0
	for run < len(line) && line[run] == char {
		run++
	}
	if run < 7 {
		return 0
	}
	rest := bytes.TrimSuffix(line[run:], []byte{'\r'})
	if char == '=' {
		if len(bytes.TrimSpace(rest)) == 0 {
			return char
		}
		return 0
	}
	if len(rest) == 0 || rest[0] == ' ' || rest[0] == '\t' {
		return char
	}
	return 0
}

// lineStart returns the offset where the line containing offset begins.
func (locator sourceLocator) lineStart(offset int) int {
	line, _ := locator.locate(offset)
	return locator.lineStarts[line-1]
}

// previousLineStart returns the offset where the line before the one
// containing offset begins.
func (locator sourceLocator) previousLineStart(offset int) int {
	line, _ := locator.locate(offset)
	if line < 2 {
		return 0
	}
	return locator.lineStarts[line-2]
}
