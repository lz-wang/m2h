// Package check inspects Markdown documents for integrity problems: invalid
// frontmatter, broken local references and document structure issues. It is
// the engine behind the m2h check subcommand and reports findings exclusively
// through Result diagnostics — a returned error means the check itself could
// not run (bad options, filesystem failure, cancelled context), never that
// documents have problems.
package check

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/lz-wang/m2h/internal/files"
)

// Severity classifies a diagnostic. Errors describe documents that break in
// the browser (missing files, unreachable targets, invalid frontmatter);
// warnings describe quality problems that keep the document working.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Diagnostic is one finding about one Markdown document. Path is the
// user-facing path of the document (prefixed with the input as written), and
// Line/Column locate the offending reference — 1-based, with column 1 meaning
// "line only" when the exact column cannot be recovered from the AST.
type Diagnostic struct {
	Path           string
	Line           int
	Column         int
	Severity       Severity
	Rule           string
	Message        string
	Target         string
	DefinitionLine int
	Suggestion     string
	Edit           *Edit
}

// Options configures one check run.
type Options struct {
	// Overlay holds policy-checked root-relative paths for a prospective tree.
	// A nil value removes a file. An empty non-nil slice creates an empty file.
	Overlay map[string][]byte
	Graph   *Graph
	Changed bool
	Since   string
	Fix     bool
	DryRun  bool

	// Input is the Markdown file or directory to check.
	Input string
	// Pattern filters Markdown paths with a doublestar glob, exactly like the
	// serve command's --glob, so both see the same document scope.
	Pattern string
	// Depth bounds directory recursion, exactly like the serve command's
	// --depth. Zero admits only files directly inside the root.
	Depth int
	// EnableRules names rules to run in addition to the defaults; the special
	// name "all" addresses every known rule.
	EnableRules []string
	// DisableRules names rules to skip, always winning over EnableRules.
	DisableRules []string
	// Gitignore makes a directory input respect the .gitignore files inside
	// it, mirroring the serve command's default: ignored documents leave the
	// scope, and references pointing at them are reported unreachable.
	// Single-file inputs stay checked whatever their rules say.
	Gitignore bool
	// Hidden admits dot-prefixed Markdown documents and assets into the
	// scope, mirroring the serve command's --hidden: by default hidden paths
	// stay unchecked and references pointing at them report not-served.
	// Protected paths (.git, .ssh, .env) stay excluded whatever this says.
	Hidden bool
}

// Result summarizes one completed check run. Files counts every Markdown
// document in the scope, including documents whose frontmatter failed to
// parse; Errors and Warnings count diagnostics by severity.
type Result struct {
	Edits       []Edit
	Files       int
	Errors      int
	Warnings    int
	Diagnostics []Diagnostic
}

// Run resolves the input scope, walks its Markdown documents and returns the
// collected diagnostics in deterministic order (path, then line, column and
// rule). File and directory inputs mirror the serve command's scope rules: a
// single file is a workspace of one document rooted at its parent directory,
// while a directory admits every Markdown file the depth and glob rules match.
//
// The check itself runs in two phases: every document is first read and
// inspected once into a shared index (frontmatter, anchors, references), and
// only then are references resolved against that index and the filesystem,
// so a target document linked a hundred times is parsed exactly once.
func Run(ctx context.Context, options Options) (Result, error) {
	rules, err := validateOptions(options)
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("check: %w", err)
	}

	input, err := files.Resolve(options.Input)
	if err != nil {
		return Result{}, err
	}

	var scope documentScope
	if input.Kind == files.KindFile {
		if !files.IsMarkdown(input.Path) {
			return Result{}, fmt.Errorf("check requires a Markdown file or directory: %q", options.Input)
		}
		scope = newSingleFileScope(options.Input, input.Path)
	} else {
		// The ignore snapshot is built once per run: check reads the tree a
		// single time, so its scope and every reference verdict share one
		// consistent view of the rules — the same contract the server's
		// per-request snapshot gives one request.
		discovery := files.DiscoverOptions{
			Depth:      options.Depth,
			Pattern:    options.Pattern,
			SkipHidden: !options.Hidden,
		}
		if options.Gitignore {
			matcher, err := files.NewGitIgnore(input.Path)
			if err != nil {
				return Result{}, err
			}
			discovery.Ignore = matcher
		}
		scope, err = newDirectoryScope(ctx, options.Input, input.Path, discovery)
	}
	if err != nil {
		return Result{}, err
	}

	if len(options.Overlay) > 0 {
		if scope.single || options.Fix || options.Changed || options.Since != "" {
			return Result{}, fmt.Errorf("overlay requires a read-only directory check")
		}
		scope.documents = slices.DeleteFunc(scope.documents, func(d document) bool { _, ok := options.Overlay[d.relative]; return ok })
		for name, data := range options.Overlay {
			if data != nil && files.IsMarkdown(name) {
				scope.documents = append(scope.documents, newDocument(scope.root, options.Input, name))
			}
		}
		slices.SortFunc(scope.documents, func(a, b document) int { return strings.Compare(a.relative, b.relative) })
	}
	graph := options.Graph
	var changed map[string]bool
	if options.Changed || options.Since != "" {
		if scope.single {
			return Result{}, fmt.Errorf("incremental checks require a directory")
		}
		changed, err = changedFiles(ctx, scope.root, options.Since)
		if err != nil {
			return Result{}, err
		}
		if graph == nil {
			graph = &Graph{}
		}
	}
	if graph != nil {
		*graph = Graph{Documents: []string{}, Edges: []Edge{}, Hashes: map[string]string{}}
	}
	result := Result{Diagnostics: make([]Diagnostic, 0)}

	// Phase A: build the document index.
	index := make(map[string]*indexedDocument, len(scope.documents))
	for _, current := range scope.documents {
		if err := ctx.Err(); err != nil {
			return Result{}, fmt.Errorf("check: %w", err)
		}
		indexed, err := indexSource(current, rules, options.Overlay[current.relative])
		if err != nil {
			return Result{}, err
		}
		if indexed == nil {
			// The file vanished between discovery and reading; the server's
			// file listing skips it the same way.
			continue
		}
		index[indexed.relative] = indexed
		if graph != nil {
			graph.Documents = append(graph.Documents, current.relative)
			graph.Hashes[current.relative] = indexed.hash
		}
		result.Files++
		result.Diagnostics = append(result.Diagnostics, indexed.diagnostics...)
	}

	// Phase B: walk references only when a rule needs them. Cheap syntax and
	// accessibility warnings share the walk, but the filesystem resolver is
	// constructed only for target/anchor rules.
	if rules.NeedsReferenceWalk() || graph != nil {
		var resolver *targetResolver
		if rules.NeedsTargetResolution() || graph != nil {
			resolver = newTargetResolver(scope.root)
			resolver.graph = graph
			resolver.overlay = options.Overlay
		}
		for _, current := range scope.documents {
			if err := ctx.Err(); err != nil {
				return Result{}, fmt.Errorf("check: %w", err)
			}
			indexed, ok := index[current.relative]
			if !ok || !indexed.inspectable {
				continue
			}
			found, err := checkDocumentReferences(scope, index, resolver, indexed, rules)
			if err != nil {
				return Result{}, err
			}
			result.Diagnostics = append(result.Diagnostics, found...)
		}
	}

	if changed != nil {
		graph.filter(&result, scope, changed)
	}
	sortDiagnostics(result.Diagnostics)
	for i := range result.Diagnostics {
		d := &result.Diagnostics[i]
		definition, _ := ruleDefinition(d.Rule)
		d.Suggestion = definition.Suggestion
	}
	if options.Fix {
		if err := apply(ctx, scope, &result, options); err != nil {
			return Result{}, err
		}
		if !options.DryRun && len(result.Edits) > 0 {
			options.Fix = false
			verified, err := Run(ctx, options)
			verified.Edits = result.Edits
			return verified, err
		}
	}
	for _, diagnostic := range result.Diagnostics {
		switch diagnostic.Severity {
		case SeverityError:
			result.Errors++
		case SeverityWarning:
			result.Warnings++
		}
	}
	return result, nil
}

// validateOptions checks every option before the run touches the filesystem
// and resolves the rule selection. Unknown rule names fail with their own
// message — the rule name is the actionable part — instead of the shared
// "validate check options" prefix.
func validateOptions(options Options) (RuleSet, error) {
	if strings.TrimSpace(options.Input) == "" {
		return RuleSet{}, fmt.Errorf("input path is required")
	}
	if err := files.ValidateDiscoverOptions(files.DiscoverOptions{
		Depth:   options.Depth,
		Pattern: options.Pattern,
	}); err != nil {
		return RuleSet{}, fmt.Errorf("validate check options: %w", err)
	}
	return NewRuleSet(options.EnableRules, options.DisableRules)
}

// sortDiagnostics orders diagnostics by path, line, column and rule so both
// the text and JSON reports stay deterministic regardless of discovery order.
func sortDiagnostics(diagnostics []Diagnostic) {
	slices.SortStableFunc(diagnostics, func(left, right Diagnostic) int {
		if order := strings.Compare(left.Path, right.Path); order != 0 {
			return order
		}
		if left.Line != right.Line {
			return left.Line - right.Line
		}
		if left.Column != right.Column {
			return left.Column - right.Column
		}
		return strings.Compare(left.Rule, right.Rule)
	})
}
