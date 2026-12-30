package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/lz-wang/m2h/internal/annotation"
	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
)

// A document grant covers only assets directly referenced by that document.
// The asset handler independently checks both the requested and resolved names.
func (h *documentHandler) authorizedAsset(r *http.Request, scope auth.TokenScope) bool {
	p, err := assetPath(r.URL)
	if err != nil {
		return false
	}
	root, name, err := h.workspace.locate(p)
	if err != nil {
		return false
	}
	if scope.Resource.Type != auth.ResourceDocument {
		return scope.CoversDocument(root.identity, name)
	}
	if scope.Resource.RootID != root.identity {
		return false
	}
	_, _, target, err := h.resolveVisibleDocument(h.workspace.publicPath(root.id, scope.Resource.Path))
	if err != nil {
		return false
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return false
	}
	body, _, err := markdown.ParseFrontMatter(data)
	return err == nil && referencedPaths(body, scope.Resource.Path)[name]
}

func referencedPaths(body []byte, source string) map[string]bool {
	paths := map[string]bool{}
	for _, ref := range markdown.Inspect(body).References {
		local, ok := markdown.ParseLocalDestination(ref.Destination)
		if !ok {
			continue
		}
		raw, ok := markdown.ResolveLocalDestination(source, "", local)
		if !ok {
			continue
		}
		if decoded, e := files.DecodeRelativePath(raw); e == nil {
			paths[decoded] = true
		}
	}
	return paths
}

type feedbackItem struct {
	annotationResponse
	Path   string `json:"path"`
	Status string `json:"status"`
}

func (h *documentHandler) feedbackItem(scope auth.TokenScope, a annotation.Annotation) (feedbackItem, bool) {
	if !scope.CoversDocument(a.RootID, a.DocumentPath) {
		return feedbackItem{}, false
	}
	root, _, err := h.resolveAnnotationDocument(documentRefRequest{RootID: a.RootID, Path: a.DocumentPath})
	if err != nil {
		return feedbackItem{}, false
	}
	status := "open"
	if a.Resolved {
		status = "resolved"
	}
	return feedbackItem{annotationResponseFrom(a, ""), h.workspace.publicPath(root.id, a.DocumentPath), status}, true
}

func (h *documentHandler) serveFeedback(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeOfRequestToken(r)
	if !ok || !scope.Allows(auth.PermissionRead) {
		writeJSONError(w, 403, "read token required")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	query := r.URL.Query()
	id := strings.TrimPrefix(r.URL.Path, "/api/feedback")
	store := h.auth.dataStore
	if id == "" && r.Method == "GET" {
		status, p := query.Get("status"), query.Get("path")
		for k, v := range query {
			if k != "status" && k != "path" || len(v) != 1 {
				writeJSONError(w, 400, "invalid query")
				return
			}
		}
		if status != "" && status != "open" && status != "resolved" {
			writeJSONError(w, 400, "invalid status")
			return
		}
		items := []feedbackItem{}
		for _, root := range h.workspace.roots {
			if scope.Resource.Type != auth.ResourceAllPublished && scope.Resource.RootID != root.identity {
				continue
			}
			entries, err := store.Feedback(r.Context(), root.identity)
			if err != nil {
				writeJSONError(w, 500, "read feedback")
				return
			}
			for _, a := range entries {
				if p != "" && p != h.workspace.publicPath(root.id, a.DocumentPath) {
					continue
				}
				if item, ok := h.feedbackItem(scope, a); ok && (status == "" || status == item.Status) {
					items = append(items, item)
				}
			}
		}
		writeJSON(w, 200, map[string]any{"annotations": items})
		return
	}
	if id == "" || r.URL.RawQuery != "" || r.Method != "PATCH" && r.Method != "GET" {
		writeJSONError(w, 405, "invalid feedback operation")
		return
	}
	a, err := store.GetAnnotation(r.Context(), strings.TrimPrefix(id, "/"))
	item, ok := h.feedbackItem(scope, a)
	if err != nil || !ok {
		writeJSONError(w, 404, "annotation not found")
		return
	}
	if r.Method == "GET" {
		writeJSON(w, 200, item)
		return
	}
	if !scope.Allows(auth.PermissionWrite) {
		writeJSONError(w, 403, "write token required")
		return
	}
	var req struct {
		Status    string `json:"status"`
		UpdatedAt int64  `json:"updatedAt"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req) != nil || req.Status != "open" && req.Status != "resolved" {
		writeJSONError(w, 400, "invalid feedback change")
		return
	}
	if item.Status != req.Status {
		changed, err := store.SetResolved(r.Context(), a.ID, req.Status == "resolved", req.UpdatedAt)
		if err != nil {
			writeJSONError(w, 500, "update feedback")
			return
		}
		if !changed {
			writeJSONError(w, 409, "feedback changed")
			return
		}
	}
	writeJSON(w, 200, map[string]string{"id": a.ID, "status": req.Status})
}
