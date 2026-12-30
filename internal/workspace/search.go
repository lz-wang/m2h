// Package workspace provides file-based queries shared by the CLI and HTTP service.
package workspace

import (
	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/search"
)

// SearchDocument turns one document's bytes — already read through the
// shared resolveVisibleDocument boundary — into a searchable Document.
// Invalid frontmatter must not fail the whole scan: the sidebar
// still lists such documents (and /api/document answers 422 for them), so
// the projection degrades to the full source with empty description and
// tags and the frontmatter-derived title preference off — the document
// stays searchable, and opening it still lands on the existing 422 page.
func SearchDocument(contents []byte, relativePath string) (search.Document, error) {
	source := contents
	var frontMatter *markdown.FrontMatter
	if body, metadata, err := markdown.ParseFrontMatter(contents); err == nil {
		source = body
		frontMatter = metadata
	}
	projection, err := markdown.ProjectForSearch(source, relativePath)
	if err != nil {
		return search.Document{}, err
	}
	document := search.Document{
		Path:   relativePath,
		Title:  markdown.PreferredTitle(frontMatter, projection.Title),
		Chunks: projection.Chunks,
	}
	if frontMatter != nil {
		document.Description = frontMatter.Description
		document.Tags = frontMatter.Tags
	}
	return document, nil
}
