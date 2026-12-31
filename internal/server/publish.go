package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"unicode/utf8"

	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/store"
	library "github.com/lz-wang/m2h/internal/workspace"
)

// Publish keeps its manifest protocol and uses the same journal as direct writes.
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
	unlock := h.beginMaintenance(w, r, batch.Apply)
	if unlock == nil {
		return
	}
	defer unlock()
	root, found := h.workspace.rootByIdentity(batch.RootID)
	if !found || root.scope.isSingleFile() || scope.Resource.Type != auth.ResourceAllPublished && scope.Resource.RootID != root.identity {
		writeJSONError(w, 403, "directory root required")
		return
	}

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
	op := store.Operation{Root: root.identity, Actor: principalFromRequest(r).ID}
	var total, originals int
	for _, f := range batch.Files {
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
		if change.Action == "create" || change.Action == "update" {
			if !scope.Can(change.Action) || asset && len(scope.Actions) > 0 && !scope.Can("upload") {
				writeJSONError(w, 403, "publication action denied")
				return
			}
		}
		result.Changes = append(result.Changes, change)
		if !batch.Apply && !batch.Validate {
			continue
		}
		if change.Action == "conflict" {
			writeJSONError(w, 409, "document_changed")
			return
		}
		if change.Action != "unchanged" {
			total += len(f.Data)
			originals += len(data)
			if total+originals > 2*publish.Limit || total > publish.Limit || library.Hash(f.Data) != f.Hash {
				writeJSONError(w, 400, "invalid publication data")
				return
			}
			if mode == 0 {
				mode = 0644
			}
			if f.Data == nil {
				f.Data = []byte{}
			}
			op.Changes = append(op.Changes, store.Change{Path: f.Path, Action: change.Action, Before: change.Current, Hash: f.Hash, Original: data, Content: f.Data, Mode: uint32(mode.Perm())})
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
	if batch.Apply || batch.Validate {
		for _, f := range batch.Files {
			if f.Source != "" && !references[f.Source][f.Path] {
				writeJSONError(w, 400, "unreferenced attachment")
				return
			}
		}
		if len(op.Changes) > 0 {
			report, _, err := inspectTree(r.Context(), root, op.Changes, "", nil, nil)
			if err != nil {
				writeJSONError(w, 500, "check publication")
				return
			}
			if reason := checkReason(report, false); reason != "" {
				if scope.Resource.Type == auth.ResourceDocument {
					reason = "publication would break a document"
				}
				writeJSONError(w, 400, reason)
				return
			}
			if batch.Apply {
				if err := h.install(r.Context(), base, &op, "", ""); err != nil {
					reportInstallError(w, err)
					return
				}
				result.Operation = op.ID
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, result)
}
