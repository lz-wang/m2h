package workspace

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/search"
)

type Hit struct {
	Path    string  `json:"path"`
	Title   string  `json:"title"`
	Snippet string  `json:"snippet,omitempty"`
	TabID   string  `json:"tabId,omitempty"`
	Heading *Anchor `json:"heading,omitempty"`
	URL     string  `json:"url,omitempty"`
}

type Anchor struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Source interface {
	List(context.Context) ([]string, error)
	Raw(context.Context, string) ([]byte, error)
	Search(context.Context, string) ([]Hit, error)
	Recent(context.Context, string) ([]RecentDocument, error)
	Link(string, string) string
}

type Local struct {
	Root    string
	Options files.DiscoverOptions
}

func Open(root string, options files.DiscoverOptions, ignore bool) (*Local, error) {
	if err := files.ValidateDiscoverOptions(options); err != nil {
		return nil, err
	}
	input, err := files.Resolve(root)
	if err != nil {
		return nil, err
	}
	if input.Kind != files.KindDirectory {
		return nil, fmt.Errorf("workspace requires a directory")
	}
	if ignore {
		options.Ignore, err = files.NewGitIgnore(input.Path)
		if err != nil {
			return nil, err
		}
	}
	return &Local{input.Path, options}, nil
}

func (l *Local) List(ctx context.Context) ([]string, error) {
	d, err := files.Discover(ctx, l.Root, l.Options)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(d.Markdown))
	for _, e := range d.Markdown {
		paths = append(paths, e.RelativePath)
	}
	return paths, nil
}

func (l *Local) Link(string, string) string { return "" }

func (l *Local) Raw(ctx context.Context, p string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cleaned, err := files.CleanRelativePath(p)
	if err != nil || cleaned != p || !files.DocumentAllowed(p, l.Options) {
		return nil, fs.ErrNotExist
	}
	if err = files.RequireExactPath(l.Root, p); err != nil {
		return nil, err
	}
	target, err := files.CanonicalPath(filepath.Join(l.Root, filepath.FromSlash(p)))
	if err != nil || !files.IsWithin(l.Root, target) {
		return nil, fs.ErrNotExist
	}
	rel, err := filepath.Rel(l.Root, target)
	if err != nil {
		return nil, err
	}
	rel = filepath.ToSlash(rel)
	if !files.Visible(rel, l.Options.SkipHidden) {
		return nil, fs.ErrNotExist
	}
	if m := l.Options.Ignore; m != nil {
		for _, name := range []string{p, rel} {
			ignored, err := m.Ignored(name, false)
			if err != nil {
				return nil, err
			}
			if ignored {
				return nil, fs.ErrNotExist
			}
		}
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(filepath.FromSlash(rel))
	if err != nil || !info.Mode().IsRegular() {
		return nil, fs.ErrNotExist
	}
	return root.ReadFile(filepath.FromSlash(rel))
}

func (l *Local) scan(ctx context.Context, visit func(string, []byte) error) error {
	paths, err := l.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range paths {
		data, err := l.Raw(ctx, p)
		if err != nil {
			return err
		}
		if err = visit(p, data); err != nil {
			return err
		}
	}
	return nil
}

func (l *Local) Search(ctx context.Context, q string) ([]Hit, error) {
	query := search.PrepareQuery(q)
	var matches []search.Result
	err := l.scan(ctx, func(p string, data []byte) error {
		doc, err := SearchDocument(data, p)
		if err != nil {
			return err
		}
		prepared := search.PrepareDocument(doc)
		if hit, ok := query.Match(&prepared); ok {
			matches = append(matches, hit)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	search.SortResults(matches)
	hits := make([]Hit, 0, min(50, len(matches)))
	for _, m := range matches[:cap(hits)] {
		hit := Hit{Path: m.Path, Title: m.Title, Snippet: m.Snippet, TabID: m.TabID}
		if m.HeadingID != "" {
			hit.Heading = &Anchor{m.HeadingID, m.HeadingText}
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

func (l *Local) Recent(ctx context.Context, kind string) ([]RecentDocument, error) {
	times := map[string]time.Time{}
	items := []RecentDocument{}
	err := l.scan(ctx, func(p string, data []byte) error {
		info, err := os.Stat(filepath.Join(l.Root, p))
		if err != nil {
			return err
		}
		times[p] = info.ModTime()
		body, f, err := markdown.ParseFrontMatter(data)
		if err != nil {
			body = data
			f = nil
		}
		title, err := markdown.Title(body, p)
		if err != nil {
			return err
		}
		title = markdown.PreferredTitle(f, title)
		var created, updated string
		if f != nil {
			created = f.CreatedDate
			updated = f.UpdatedDate
		}
		a, b := Dated(p, title, created, times[p]), Dated(p, title, updated, times[p])
		if kind == "created" {
			items = append(items, a)
		} else if a.Date != b.Date {
			items = append(items, b)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(items, func(a, b RecentDocument) int {
		return cmp.Or(cmp.Compare(b.Date, a.Date), times[b.Path].Compare(times[a.Path]), cmp.Compare(a.Path, b.Path))
	})
	return items[:min(10, len(items))], nil
}

func Hash(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func ParseLines(value string) (int, int, error) {
	left, right, _ := strings.Cut(value, ":")
	start, e1 := strconv.Atoi(left)
	end, e2 := strconv.Atoi(right)
	if e1 != nil || e2 != nil || start < 1 || end < start {
		return 0, 0, fmt.Errorf("expected --lines START:END (1-based, inclusive)")
	}
	return start, end, nil
}

// Extract includes the requested heading and all its children. Preserve CRLF.
func Extract(data []byte, section, lines string) ([]byte, int, int, error) {
	parts := bytes.SplitAfter(data, []byte("\n"))
	if len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	start, end := 1, len(parts)
	if lines != "" {
		a, b, err := ParseLines(lines)
		if err != nil || b > end {
			return nil, 0, 0, fmt.Errorf("invalid line range %q", lines)
		}
		start, end = a, b
	}
	if section != "" {
		body, _, err := markdown.ParseFrontMatter(data)
		if err != nil {
			return nil, 0, 0, err
		}
		offset := markdown.FrontMatterLineOffset(data) - 1
		level := 0
		for _, h := range markdown.Inspect(body).Headings {
			if level == 0 && h.ID == section {
				start = h.Line + offset
				level = h.Level
				continue
			}
			if level != 0 && h.Level <= level {
				end = h.Line + offset - 1
				break
			}
		}
		if level == 0 || start < 1 || end < start || end > len(parts) {
			return nil, 0, 0, fmt.Errorf("section %q not found", section)
		}
	}
	return bytes.Join(parts[start-1:end], nil), start, end, nil
}

func Inspect(p string, data []byte) (map[string]any, error) {
	body, f, err := markdown.ParseFrontMatter(data)
	if err != nil {
		return nil, err
	}
	title, err := markdown.Title(body, p)
	if err != nil {
		return nil, err
	}
	meta := map[string]string{}
	if f != nil {
		for _, e := range f.Entries {
			meta[e.Key] = e.Value
		}
	}
	facts := markdown.Inspect(body)
	facts.ShiftLines(markdown.FrontMatterLineOffset(data) - 1)
	headings, links, assets := []any{}, []any{}, []any{}
	for _, h := range facts.Headings {
		headings = append(headings, map[string]any{"id": h.ID, "text": h.Text, "level": h.Level, "line": h.Line})
	}
	for _, r := range facts.References {
		item := map[string]any{"destination": r.Destination, "line": r.Line, "column": r.Column, "text": r.Text}
		local, ok := markdown.ParseLocalDestination(r.Destination)
		if r.Route == markdown.ReferenceRouteAsset || (ok && !markdown.RoutesToDocument(local.Path) && !strings.HasSuffix(local.Path, "/")) {
			assets = append(assets, item)
		} else {
			links = append(links, item)
		}
	}
	return map[string]any{"path": p, "title": markdown.PreferredTitle(f, title), "frontmatter": meta, "headings": headings, "links": links, "assets": assets, "extensions": facts.Extensions, "hash": Hash(data), "bytes": len(data)}, nil
}
