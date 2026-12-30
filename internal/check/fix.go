package check

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/workspace"
)

type Edit struct {
	Path        string `json:"path"`
	StartByte   int    `json:"startByte"`
	EndByte     int    `json:"endByte"`
	Replacement string `json:"replacement"`
	Hash        string `json:"hash"`
	Applied     bool   `json:"applied"`
}

// Only remove full whitespace-only lines. Preserve trailing hard-break spaces.
func newlineEdit(data []byte) *Edit {
	if !utf8.Valid(data) {
		return nil
	}
	newline := "\n"
	if i := bytes.LastIndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		newline = "\r\n"
	}
	last := bytes.LastIndexFunc(data, func(r rune) bool { return r != '\r' && r != '\n' && r != ' ' && r != '\t' })
	end := 0
	if last >= 0 {
		end = len(data)
		if i := bytes.IndexByte(data[last:], '\n'); i >= 0 {
			end = last + i
		}
		if end > 0 && data[end-1] == '\r' {
			end--
			newline = "\r\n"
		}
	}
	return &Edit{StartByte: end, EndByte: len(data), Replacement: newline, Hash: workspace.Hash(data)}
}

func apply(ctx context.Context, scope documentScope, result *Result, options Options) error {
	byPath := map[string]document{}
	for _, doc := range scope.documents {
		byPath[doc.display] = doc
	}
	for _, d := range result.Diagnostics {
		if d.Edit == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		doc := byPath[d.Path]
		edit := *d.Edit
		edit.Path = d.Path
		if !options.DryRun {
			if err := applyEdit(scope.root, doc, edit); err != nil {
				return fmt.Errorf("fix %q: %w", d.Path, err)
			}
			edit.Applied = true
		}
		result.Edits = append(result.Edits, edit)
	}
	return nil
}

func applyEdit(dir string, doc document, edit Edit) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.FromSlash(doc.relative)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular file")
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return err
	}
	verify := func(b []byte) bool { return workspace.Hash(b) == edit.Hash }
	if !verify(data) {
		return files.ErrConflict
	}
	next := append(bytes.Clone(data[:edit.StartByte]), edit.Replacement...)
	return files.Replace(root, name, next, info.Mode(), true, verify)
}
