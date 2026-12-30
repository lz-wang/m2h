package server

import (
	"net/http"

	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/check"
)

// Analyze only complete authorized roots. A single document grant cannot see
// the incoming links in other documents.
func (h *documentHandler) serveRefs(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeJSONError(w, 400, "unexpected query")
		return
	}
	scope, scoped := h.scopeOfRequestToken(r)
	if scoped && scope.Resource.Type == auth.ResourceDocument {
		writeJSONError(w, 403, "references require root access")
		return
	}
	graph := check.Graph{Documents: []string{}, Edges: []check.Edge{}}
	for _, root := range h.workspace.roots {
		if scoped && scope.Resource.Type == auth.ResourceRoot && scope.Resource.RootID != root.identity {
			continue
		}
		var local check.Graph
		s := root.scope
		_, err := check.Run(r.Context(), check.Options{Input: root.input.Path, Depth: s.discovery.Depth, Pattern: s.discovery.Pattern, Hidden: !s.discovery.SkipHidden, Gitignore: s.ignore, Graph: &local})
		if err != nil {
			writeJSONError(w, 500, "analyze references")
			return
		}
		for _, p := range local.Documents {
			graph.Documents = append(graph.Documents, h.workspace.publicPath(root.id, p))
		}
		for _, e := range local.Edges {
			e.From = h.workspace.publicPath(root.id, e.From)
			e.To = h.workspace.publicPath(root.id, e.To)
			graph.Edges = append(graph.Edges, e)
		}
	}
	writeJSON(w, 200, graph)
}
