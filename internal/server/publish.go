package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/publish"
	library "github.com/lz-wang/m2h/internal/workspace"
)

// Publish serializes preflight and installation within this service. Files are
// replaced individually. Retry after an interruption to finish the same batch.
func (h *documentHandler) servePublish(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeOfRequestToken(r)
	if !ok || !scope.Allows(auth.PermissionWrite) {
		writeJSONError(w, 403, "write token required")
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		writeJSONError(w, 405, "POST required")
		return
	}
	var batch publish.Batch
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 96<<20))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&batch) != nil || decoder.Decode(&struct{}{}) != io.EOF || len(batch.Files) == 0 || len(batch.Files) > 20000 {
		writeJSONError(w, 400, "invalid publication manifest")
		return
	}
	root, found := h.workspace.rootByIdentity(batch.RootID)
	if !found || root.scope.isSingleFile() || scope.Resource.Type != auth.ResourceAllPublished && scope.Resource.RootID != root.identity {
		writeJSONError(w, 403, "directory root required")
		return
	}
	h.publication.Lock()
	defer h.publication.Unlock()
	base, err := os.OpenRoot(root.scope.root)
	if err != nil {
		writeJSONError(w, 500, "open publication root")
		return
	}
	defer base.Close()
	seen := map[string]bool{}
	// Retain only resolved paths. A large unchanged library should not stay in memory.
	references := map[string]map[string]bool{}
	for _, f := range batch.Files {
		if f.Source != "" {
			references[f.Source] = nil
		}
	}
	var existingReferences map[string]bool
	result := publish.Result{RootID: batch.RootID, DryRun: !batch.Apply}
	modes := make([]os.FileMode, len(batch.Files))
	var total int
	for i, f := range batch.Files {
		if r.Context().Err() != nil {
			return
		}
		if seen[f.Path] || !publish.ValidHash(f.Hash) || f.Base != "" && !publish.ValidHash(f.Base) {
			writeJSONError(w, 400, "invalid publication entry")
			return
		}
		seen[f.Path] = true
		asset := !files.IsMarkdown(f.Path)
		owner := f.Path
		if asset {
			owner = f.Source
		}
		if !files.IsMarkdown(owner) || !scope.CoversDocument(root.identity, owner) || !asset && f.Source != "" {
			writeJSONError(w, 403, "path outside token scope")
			return
		}
		data, mode, err := publish.Read(base, f.Path)
		if err != nil {
			writeJSONError(w, 400, "invalid publication target")
			return
		}
		modes[i] = mode
		var allowed bool
		if asset {
			allowed, err = root.scope.assetAdmittedByPolicy(f.Path)
		} else {
			allowed, err = root.scope.admittedByPolicy(f.Path)
		}
		if err != nil || !allowed {
			writeJSONError(w, 403, "target excluded by publication rules")
			return
		}
		change := publish.Change{Path: f.Path, Hash: f.Hash, Action: "conflict"}
		if data != nil {
			if asset && scope.Resource.Type == auth.ResourceDocument {
				if existingReferences == nil {
					original, _, e := publish.Read(base, owner)
					body, _, parseErr := markdown.ParseFrontMatter(original)
					if e == nil && parseErr == nil {
						existingReferences = referencedPaths(body, owner)
					}
				}
				if !existingReferences[f.Path] {
					writeJSONError(w, 403, "attachment outside document scope")
					return
				}
			}
			change.Current = library.Hash(data)
		}
		switch {
		case change.Current == f.Hash:
			change.Action = "unchanged"
		case change.Current == f.Base:
			change.Action = "update"
			if data == nil {
				change.Action = "create"
			}
		}
		result.Changes = append(result.Changes, change)
		if !batch.Apply {
			continue
		}
		if change.Action == "conflict" {
			writeJSONError(w, 409, "document_changed")
			return
		}
		if change.Action != "unchanged" {
			total += len(f.Data)
			if total > publish.Limit || library.Hash(f.Data) != f.Hash {
				writeJSONError(w, 400, "invalid publication data")
				return
			}
			data = f.Data
		}
		if !asset {
			body, _, e := markdown.ParseFrontMatter(data)
			if e != nil || !utf8.Valid(data) {
				writeJSONError(w, 400, "invalid Markdown")
				return
			}
			if _, needed := references[f.Path]; needed {
				references[f.Path] = referencedPaths(body, f.Path)
			}
		}
	}
	if batch.Apply {
		for _, f := range batch.Files {
			if f.Source != "" && !references[f.Source][f.Path] {
				writeJSONError(w, 400, "unreferenced attachment")
				return
			}
		}
		changed := false
		defer func() {
			if changed {
				h.recent.mu.Lock()
				h.recent.expiresAt = time.Time{}
				h.recent.files = nil
				h.recent.mu.Unlock()
				h.search.invalidate()
			}
		}()
		// Install assets first so updated documents can refer to them immediately.
		for _, asset := range []bool{true, false} {
			for i, f := range batch.Files {
				change := result.Changes[i]
				if (f.Source != "") != asset || change.Action == "unchanged" {
					continue
				}
				if r.Context().Err() != nil {
					return
				}
				path := filepath.FromSlash(f.Path)
				if err := base.MkdirAll(filepath.Dir(path), 0755); err != nil {
					writeJSONError(w, 500, "create publication directory")
					return
				}
				mode := modes[i]
				if change.Current == "" {
					mode = 0644
				}
				err := files.Replace(base, path, f.Data, mode, change.Current != "", func(b []byte) bool { return library.Hash(b) == change.Current })
				if errors.Is(err, files.ErrConflict) {
					writeJSONError(w, 409, "document_changed")
					return
				}
				if err != nil {
					writeJSONError(w, 500, "install publication file")
					return
				}
				changed = true
			}
		}
		// Ensure every target remains visible through the same serving policy.
		for _, f := range batch.Files {
			if f.Source == "" {
				if _, _, _, err := h.resolveVisibleDocument(h.workspace.publicPath(root.id, f.Path)); err != nil {
					writeJSONError(w, 500, "verify publication visibility")
					return
				}
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, result)
}
