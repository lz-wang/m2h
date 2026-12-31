package check

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/workspace"
)

// document is one Markdown file inside the checked scope. relative is the
// normalized slash path the serve command would address the document by,
// absolute is its filesystem location, and display is the path shown in
// diagnostics: the input as the user wrote it, joined with the relative path,
// so path:line:column stays resolvable from the working directory.
type document struct {
	relative string
	absolute string
	display  string
}

// documentScope mirrors the serve command's rootScope: a single Markdown file
// becomes a scope rooted at its parent directory that admits only that one
// document (sibling assets stay reachable), while a directory scope admits
// every Markdown file the discovery query matches beneath the root. Keeping
// the scope rules identical means check and the WebUI can never disagree
// about which documents exist.
type documentScope struct {
	root      string
	single    bool
	file      string // single-file scope: the only admitted document
	discovery files.DiscoverOptions
	// ignore carries the run-scoped .gitignore matcher for directory scopes
	// (nil when gitignore is off or the scope is single-file). Documents it
	// ignores leave the scope, and reference targets it ignores read as
	// unreachable — check must agree with the served workspace.
	ignore    files.IgnoreMatcher
	documents []document
}

// newSingleFileScope builds the scope for a resolved Markdown file input. The
// file's name is kept literally and never reinterpreted as a glob, so files
// named with glob metacharacters remain checkable. Filesystem identity
// (relative, absolute) comes from the resolved path, while the diagnostic
// display path keeps the input as the user wrote it: a symlinked input such
// as alias.md -> docs/real-name.md must report against alias.md, which stays
// resolvable from the working directory even though the resolved basename
// differs.
func newSingleFileScope(input string, resolved string) documentScope {
	root := filepath.Dir(resolved)
	relative := files.NormalizeRelativePath(filepath.Base(resolved))
	return documentScope{
		root:   root,
		single: true,
		file:   relative,
		documents: []document{{
			relative: relative,
			absolute: filepath.Join(root, filepath.FromSlash(relative)),
			display:  filepath.Clean(input),
		}},
	}
}

// newDirectoryScope builds the scope for a resolved directory input by
// reusing the serve command's discovery walk, so depth, glob and symlink
// safety behave identically in both commands.
func newDirectoryScope(ctx context.Context, input string, resolved string, discovery files.DiscoverOptions) (documentScope, error) {
	found, err := files.Discover(ctx, resolved, discovery)
	if err != nil {
		return documentScope{}, err
	}
	scope := documentScope{
		root:      resolved,
		discovery: discovery,
		ignore:    discovery.Ignore,
		documents: make([]document, 0, len(found.Markdown)),
	}
	for _, entry := range found.Markdown {
		scope.documents = append(scope.documents, newDocument(resolved, input, entry.RelativePath))
	}
	return scope, nil
}

func newDocument(root string, inputDir string, relative string) document {
	return document{
		relative: relative,
		absolute: filepath.Join(root, filepath.FromSlash(relative)),
		display:  filepath.Join(inputDir, filepath.FromSlash(relative)),
	}
}

// allowsDocument reports whether a normalized relative path is reachable
// through the scope, mirroring rootScope.allowsDocument on the server: a
// single-file scope admits only itself; a directory scope admits Markdown
// files that pass the hidden, depth and glob rules, while protected paths
// are refused whatever the options say.
func (scope documentScope) allowsDocument(relative string) bool {
	if scope.single {
		return relative == scope.file
	}
	return files.DocumentAllowed(relative, scope.discovery)
}

// notServedReason explains why an existing Markdown target is unreachable in
// the scope, distinguishing the single-file boundary from the hidden,
// protected, depth and glob filters so the diagnostic can say which rule
// excluded it. The order mirrors allowsDocument, so a refused target always
// reports the rule that actually refused it.
func (scope documentScope) notServedReason(relative string) notServedReason {
	if scope.single {
		return notServedSingleFile
	}
	if files.IsProtectedPath(relative) {
		return notServedProtected
	}
	if scope.discovery.SkipHidden && files.IsHiddenPath(relative) {
		return notServedHidden
	}
	if relative == "." || files.FileDepth(relative) > scope.discovery.Depth {
		return notServedDepth
	}
	return notServedGlob
}

// resolvedNotServed re-judges only the security properties — hidden or
// protected — on a target's canonical path after symlink resolution,
// mirroring rootScope.resolvedAdmittedByPolicy on the server: a visible
// alias must not publish a canonical target the discovery would refuse.
// A single-file scope serves its explicitly named input whatever it resolves
// through, so there is nothing left to refuse.
func (scope documentScope) resolvedNotServed(resolvedRelative string) (notServedReason, bool) {
	if scope.single {
		return "", false
	}
	if files.IsProtectedPath(resolvedRelative) {
		return notServedProtected, true
	}
	if scope.discovery.SkipHidden && files.IsHiddenPath(resolvedRelative) {
		return notServedHidden, true
	}
	return "", false
}

// assetNotServed reports why the assets route would refuse a non-Markdown
// target, mirroring rootScope.allowsAsset on both identities: the alias the
// reference names and the canonical path it resolves to. A single-file scope
// keeps the default hidden filtering — it has no --hidden decision of its
// own, so its neighborhood never widens the explicit input's reach.
func (scope documentScope) assetNotServed(status targetStatus) (notServedReason, bool) {
	canonical := status.resolved
	if canonical == "" {
		canonical = status.target
	}
	if files.IsProtectedPath(status.target) || files.IsProtectedPath(canonical) {
		return notServedProtected, true
	}
	if (scope.single || scope.discovery.SkipHidden) &&
		(files.IsHiddenPath(status.target) || files.IsHiddenPath(canonical)) {
		return notServedHidden, true
	}
	return "", false
}

// ignoredByPolicy reports whether the scope's .gitignore rules exclude the
// target. Single-file scopes and gitignore-off runs never ignore. The error
// (an unreadable rule file) propagates: check aborts rather than guessing.
func (scope documentScope) ignoredByPolicy(status targetStatus) (bool, error) {
	if scope.single || scope.ignore == nil {
		return false, nil
	}
	ignored, err := scope.ignore.Ignored(status.target, false)
	if err != nil || ignored || status.resolved == "" || status.resolved == status.target {
		return ignored, err
	}
	return scope.ignore.Ignored(status.resolved, false)
}

// indexedDocument is one parsed document of a check run. inspectable is
// false when its frontmatter failed to parse — the WebUI refuses such a
// document with a 422, so its references can never be followed and are not
// checked — and diagnostics carries that document-level finding.
type indexedDocument struct {
	hash string
	document
	inspectable bool
	diagnostics []Diagnostic
	frontMatter *markdown.FrontMatter
	inspection  markdown.Inspection
	anchors     map[string]struct{}
}

// indexSource reads and inspects one document for the check index,
// mirroring the serve command's document pipeline: frontmatter is split
// first, then the body is inspected with the shared Markdown engine. A
// frontmatter that fails to parse makes the document non-inspectable — the
// WebUI refuses it with a 422, so its references can never be followed —
// and yields the frontmatter.invalid diagnostic instead (unless the run
// disabled that rule). A file that vanished between discovery and reading
// returns (nil, nil).
func indexSource(current document, rules RuleSet, source []byte) (*indexedDocument, error) {
	var err error
	if source == nil {
		source, err = os.ReadFile(current.absolute)
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read Markdown %q: %w", current.absolute, err)
	}

	// Invalid UTF-8 poisons every later stage — YAML, Goldmark and the
	// WebUI would decode replacement characters instead of the author's
	// text — so the byte check runs before the frontmatter split and a
	// failure stops the pipeline at the source-level facts. Only the first
	// invalid sequence is reported; see checkInvalidUTF8.
	if rules.Enabled(RuleDocumentInvalidUTF8) && !utf8.Valid(source) {
		indexed := &indexedDocument{document: current, inspectable: false}
		indexed.diagnostics = append(indexed.diagnostics, checkInvalidUTF8(indexed, source, rules)...)
		indexed.diagnostics = append(indexed.diagnostics, checkTrailingBlankLines(indexed, source, rules)...)
		return indexed, nil
	}

	body, frontMatter, err := markdown.ParseFrontMatter(source)
	if err != nil {
		indexed := &indexedDocument{document: current, inspectable: false}
		indexed.diagnostics = append(indexed.diagnostics, checkTrailingBlankLines(indexed, source, rules)...)
		// A conflict inside the frontmatter is often what broke the YAML, so
		// the same detector runs once over the frontmatter's own bytes here.
		// The body is left alone: without an AST a fenced conflict example in
		// a Git tutorial cannot be told apart from a real conflict, and the
		// broken frontmatter already fails the document.
		if rules.Enabled(RuleDocumentMergeConflict) {
			for _, conflict := range markdown.ScanFrontMatterMergeConflicts(source) {
				indexed.diagnostics = append(indexed.diagnostics,
					indexed.diagnosticForRule(RuleDocumentMergeConflict,
						"unresolved Git merge conflict marker", conflict.Position))
			}
		}
		if rules.Enabled(RuleFrontMatterInvalid) {
			indexed.diagnostics = append(indexed.diagnostics,
				indexed.diagnosticForRule(RuleFrontMatterInvalid, err.Error(), markdown.Position{Line: 1, Column: 1}))
		}
		return indexed, nil
	}

	inspection := markdown.Inspect(body)
	// Every body fact position is body-relative; shift them past the
	// frontmatter block once so all downstream rules see file-level lines.
	inspection.ShiftLines(markdown.FrontMatterLineOffset(source) - 1)
	anchors := make(map[string]struct{}, len(inspection.Headings))
	for _, heading := range inspection.Headings {
		anchors[heading.ID] = struct{}{}
	}

	indexed := &indexedDocument{
		document: current, hash: workspace.Hash(source),
		inspectable: true,
		frontMatter: frontMatter,
		inspection:  inspection,
		anchors:     anchors,
	}
	diagnostics := checkTrailingBlankLines(indexed, source, rules)
	diagnostics = append(diagnostics, checkDocumentRules(indexed, rules)...)
	if rules.Enabled(RuleFrontMatterDateInvalid) {
		for _, entry := range frontMatterDateEntries(frontMatter) {
			if value := strings.TrimSpace(entry.Value); value != "" && !markdown.IsISODate(value) {
				// The entry position is relative to the YAML block; in the file
				// the opening `---` delimiter sits one line above it.
				line, column := 1, 1
				if entry.Line > 0 {
					line, column = entry.Line+1, max(entry.Column, 1)
				}
				diagnostics = append(diagnostics, indexed.diagnosticForRule(RuleFrontMatterDateInvalid,
					fmt.Sprintf("%s is not a valid ISO date", entry.Key),
					markdown.Position{Line: line, Column: column}))
			}
		}
	}

	for i := range diagnostics {
		if diagnostics[i].Rule == RuleDocumentTrailingBlankLines &&
			len(inspection.MergeConflicts) == 0 {
			diagnostics[i].Edit = newlineEdit(source)
		}
	}
	indexed.diagnostics = diagnostics
	return indexed, nil
}

// secondH1Line returns the source line of a document's second H1 heading —
// the first surplus one — for the multiple-H1 warning.
func secondH1Line(headings []markdown.Heading) int {
	seen := 0
	for _, heading := range headings {
		if heading.Level != 1 {
			continue
		}
		seen++
		if seen == 2 {
			return heading.Line
		}
	}
	return 1
}

// frontMatterDateEntries returns the key/value pairs of the frontmatter date
// fields m2h recognizes, in source order.
func frontMatterDateEntries(frontMatter *markdown.FrontMatter) []markdown.FrontMatterEntry {
	if frontMatter == nil {
		return nil
	}
	entries := make([]markdown.FrontMatterEntry, 0, len(frontMatter.Entries))
	for _, entry := range frontMatter.Entries {
		if frontMatterDateKeys[entry.Key] {
			entries = append(entries, entry)
		}
	}
	return entries
}
