package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/store"
)

// Inspect the final tree with the server's own visibility policy. Only
// affected diagnostics can block a write. Unrelated legacy issues remain
// discoverable through a full remote check.
func inspectTree(ctx context.Context, root workspaceRoot, changes []store.Change, filter string, enable, disable []string) (check.Result, check.Graph, error) {
	s := root.scope
	overlay := map[string][]byte{}
	changed := map[string]bool{}
	for _, c := range changes {
		if c.To != "" {
			overlay[c.To] = c.Content
			changed[c.To] = true
			overlay[c.Path] = nil
		} else {
			overlay[c.Path] = c.Content
		}
		changed[c.Path] = true
	}
	var g check.Graph
	report, err := check.Run(ctx, check.Options{Input: root.input.Path, Depth: s.discovery.Depth, Pattern: s.discovery.Pattern, Hidden: !s.discovery.SkipHidden, Gitignore: s.ignore, Graph: &g, Overlay: overlay, EnableRules: enable, DisableRules: disable})
	if err != nil {
		return check.Result{}, g, err
	}
	affected := g.Affected(changed)
	keep := func(p string) bool {
		return (len(changes) == 0 || affected[p]) && (filter == "" || p == filter || strings.HasPrefix(p, filter+"/"))
	}
	result := check.Result{Diagnostics: []check.Diagnostic{}}
	for _, p := range g.Documents {
		if keep(p) {
			result.Files++
		}
	}
	for _, d := range report.Diagnostics {
		rel, e := filepath.Rel(root.input.Path, d.Path)
		if e != nil {
			return check.Result{}, g, e
		}
		d.Path = filepath.ToSlash(rel)
		if !keep(d.Path) {
			continue
		}
		if d.Severity == check.SeverityError {
			result.Errors++
		} else {
			result.Warnings++
		}
		result.Diagnostics = append(result.Diagnostics, d)
	}
	return result, g, nil
}

func reportInstallError(w http.ResponseWriter, err error) {
	if errors.Is(err, files.ErrConflict) {
		writeJSONError(w, 409, "document_changed")
		return
	}
	writeJSONError(w, 500, "install failed, check operation log before retrying")
}

func checkReason(result check.Result, strict bool) string {
	for _, d := range result.Diagnostics {
		if d.Severity == check.SeverityError || strict {
			return fmt.Sprintf("%s:%d [%s] %s", d.Path, d.Line, d.Rule, d.Message)
		}
	}
	return ""
}
