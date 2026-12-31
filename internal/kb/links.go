package kb

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
)

// Rewrite updates source spans only. Reparse the result to check that each
// destination changed exactly as intended, including shared definitions.
func Rewrite(data []byte, from, to string, moves, entries map[string]string) ([]byte, error) {
	body, _, err := markdown.ParseFrontMatter(data)
	if err != nil {
		return nil, err
	}
	facts := markdown.Inspect(body)
	lines := bytes.SplitAfter(body, []byte("\n"))
	expected := make([]string, len(facts.References))
	type replacement struct {
		line, start int
		old, next   string
	}
	edits := map[[2]int]replacement{}
	for i, r := range facts.References {
		old := r.Destination
		expected[i] = old
		local, ok := markdown.ParseLocalDestination(old)
		if !ok {
			continue
		}
		escaped, ok := markdown.ResolveLocalDestination(from, "", local)
		if !ok {
			continue
		}
		dest, e := files.DecodeRelativePath(escaped)
		if escaped == "." {
			dest = "."
		} else if e != nil {
			continue
		}
		next := moves[dest]
		if next == "" && entries[dest] != "" {
			next = moves[entries[dest]]
		}
		if next == "" {
			if path.Dir(from) == path.Dir(to) || local.Base == markdown.DestinationBaseRoot {
				continue
			}
			next = dest
		}
		if local.Base == markdown.DestinationBaseRoot {
			next = "/" + next
		} else {
			rel, e := filepath.Rel(filepath.FromSlash(path.Dir(to)), filepath.FromSlash(next))
			if e != nil {
				return nil, e
			}
			next = filepath.ToSlash(rel)
		}
		encoded := (&url.URL{Path: next}).EscapedPath()
		encoded = strings.NewReplacer("(", "%28", ")", "%29", "&", "%26", ":", "%3A").Replace(encoded)
		if at := strings.IndexAny(old, "?#"); at >= 0 {
			encoded += old[at:]
		}
		if encoded == old {
			continue
		}
		expected[i] = encoded
		line, col := r.Line-1, r.Column-1
		if r.ReferenceLabel != "" {
			for _, def := range facts.ReferenceDefinitions {
				if markdown.NormalizeReferenceLabel(def.Label) == markdown.NormalizeReferenceLabel(r.ReferenceLabel) {
					line, col = def.Position.Line-1, def.Position.Column-1
					break
				}
			}
		}
		if line < 0 || line >= len(lines) || col < 0 || col >= len(lines[line]) {
			return nil, fmt.Errorf("%s: cannot locate %q", from, old)
		}
		s := string(lines[line])
		start := col
		if r.Kind != markdown.ReferenceRawHTML {
			marker := "]("
			if r.ReferenceLabel != "" {
				marker = "]:"
			}
			pos := strings.Index(s[col:], marker)
			if pos < 0 {
				return nil, fmt.Errorf("%s:%d: ambiguous link %q", from, line+1, old)
			}
			start = col + pos + 2
			start = len(s) - len(strings.TrimLeft(s[start:], " \t"))
			if strings.HasPrefix(s[start:], "<") {
				start++
			}
		}
		if !strings.HasPrefix(s[start:], old) {
			return nil, fmt.Errorf("%s:%d: cannot safely rewrite %q", from, line+1, old)
		}
		edits[[2]int{line, start}] = replacement{line, start, old, encoded}
	}
	if len(edits) == 0 {
		return data, nil
	}
	var ordered []replacement
	for _, e := range edits {
		ordered = append(ordered, e)
	}
	slices.SortFunc(ordered, func(a, b replacement) int { return b.start - a.start })
	for _, e := range ordered {
		line := lines[e.line]
		lines[e.line] = bytes.Join([][]byte{line[:e.start], []byte(e.next), line[e.start+len(e.old):]}, nil)
	}
	updated := bytes.Join(lines, nil)
	refs := markdown.Inspect(updated).References
	if len(refs) != len(expected) {
		return nil, errors.New("rewrite changed the number of links")
	}
	for i, r := range refs {
		if r.Destination != expected[i] || r.Kind != facts.References[i].Kind {
			return nil, fmt.Errorf("%s:%d: ambiguous rewrite", from, r.Line)
		}
	}
	return bytes.Join([][]byte{data[:len(data)-len(body)], updated}, nil), nil
}
