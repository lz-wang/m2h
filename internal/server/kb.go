package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/kb"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/store"
	library "github.com/lz-wang/m2h/internal/workspace"
)

// kbRoot resolves a persistent id, never an order-dependent r0/r1 prefix.
func (h *documentHandler) kbRoot(scope auth.TokenScope, id string) (workspaceRoot, bool) {
	var selected workspaceRoot
	for _, root := range h.workspace.roots {
		if root.scope.isSingleFile() || id != "" && root.identity != id || scope.Resource.Type != auth.ResourceAllPublished && scope.Resource.RootID != root.identity {
			continue
		}
		if selected.identity != "" {
			return workspaceRoot{}, false
		}
		selected = root
	}
	return selected, selected.identity != ""
}

func (h *documentHandler) serveKB(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != "POST" || r.URL.RawQuery != "" {
		writeJSONError(w, 405, "POST required")
		return
	}
	var q kb.Request
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 96<<20))
	if err != nil || kb.Decode(raw, &q) != nil {
		writeJSONError(w, 400, "invalid knowledge base request")
		return
	}
	if err = q.Validate(); err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	unlock := h.beginMaintenance(w, r, !q.DryRun && (q.Action == "apply" || q.Action == "purge"))
	if unlock == nil {
		return
	}
	defer unlock()
	who := principalFromRequest(r)
	scope, token := h.scopeOfRequestToken(r)
	if !token {
		scope.Resource.Type = auth.ResourceAllPublished
		scope.Permission = auth.PermissionRead
		if slices.Contains(h.auth.writers, who.Username) {
			scope.Permission = auth.PermissionWrite
		}
		if slices.Contains(h.auth.managers, who.Username) {
			scope.Permission = auth.PermissionManage
		}
	}
	root, ok := h.kbRoot(scope, q.RootID)
	if !ok {
		writeJSONError(w, 403, "select one authorized directory with --root-id")
		return
	}
	if q.Action == "apply" {
		if !scope.Allows(auth.PermissionWrite) {
			writeJSONError(w, 403, "write access required")
			return
		}
		for _, item := range q.Changes {
			action := item.Action
			if action == "edit" {
				action = "update"
			}
			if !scope.CoversDocument(root.identity, item.Path) || !scope.Can(action) {
				writeJSONError(w, 403, "change outside authorization")
				return
			}
		}
		h.applyKB(w, r, q, root, scope, who.ID)
		return
	}
	if scope.Resource.Type == auth.ResourceDocument {
		writeJSONError(w, 403, "root access required")
		return
	}
	ctx := r.Context()
	db := h.auth.dataStore
	switch q.Action {
	case "purge":
		if !scope.Can("purge") {
			writeJSONError(w, 403, "explicit administrative purge grant required")
			return
		}
		h.purgeKB(w, r, root, q, who.ID)
	case "download", "assets":
		serveKBAssets(w, r, root, q)
	case "check":
		if _, err = check.Rules(q.Enable, q.Disable, ""); err != nil {
			writeJSONError(w, 400, err.Error())
			return
		}
		result, _, e := inspectTree(ctx, root, nil, q.Path, q.Enable, q.Disable)
		if e != nil {
			writeJSONError(w, 500, "cannot check documents")
			return
		}
		if result.Files == 0 && q.Path != "" {
			writeJSONError(w, 404, "no matching documents")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = check.WriteReport(w, result, check.FormatJSON)
	case "rules":
		topic := q.Path
		if topic == "" {
			topic = "index"
		}
		if !strings.HasSuffix(topic, ".md") {
			topic += ".md"
		}
		dir, e := os.OpenRoot(h.auth.dataDir)
		if e != nil {
			writeJSONError(w, 404, "rules unavailable")
			return
		}
		defer dir.Close()
		data, _, e := publish.Read(dir, "rules/"+root.identity+"/"+topic)
		if e != nil || data == nil || !utf8.Valid(data) {
			writeJSONError(w, 404, "rule topic not found")
			return
		}
		writeJSON(w, 200, map[string]any{"path": topic, "content": string(data), "hash": library.Hash(data)})
	case "log", "trash":
		if q.Action == "trash" && !scope.Allows(auth.PermissionManage) {
			writeJSONError(w, 403, "management access required")
			return
		}
		ops, e := db.Log(ctx, store.LogQuery{Root: root.identity, ID: q.ID, Actor: q.Actor, Path: q.Path, Trash: q.Action == "trash"})
		if e != nil {
			writeJSONError(w, 500, "read history")
			return
		}
		writeJSON(w, 200, map[string]any{"operations": ops})
	case "revision":
		b, e := revisionData(ctx, db, root, q.Path, q.Revision)
		if e != nil {
			writeJSONError(w, 404, "revision not found")
			return
		}
		writeJSON(w, 200, map[string]any{"path": q.Path, "content": string(b), "revision": q.Revision, "hash": fileHash(b)})
	case "inspect", "current", "preview":
		if q.Action == "preview" && !scope.Can("update") {
			writeJSONError(w, 403, "update access required")
			return
		}
		if !files.IsMarkdown(q.Path) {
			writeJSONError(w, 400, "document required")
			return
		}
		_, _, target, e := h.resolveVisibleDocument(h.workspace.publicPath(root.id, q.Path))
		if e != nil {
			writeJSONError(w, 404, "not found")
			return
		}
		if q.Action == "preview" {
			h.renderDocument(w, r, root, q.Path, []byte(*q.Content))
			return
		}
		data, e := os.ReadFile(target)
		if e != nil {
			writeJSONError(w, 500, "read document")
			return
		}
		if q.Action == "current" {
			if !utf8.Valid(data) {
				writeJSONError(w, 400, "invalid UTF-8")
				return
			}
			writeJSON(w, 200, map[string]any{"content": string(data), "hash": fileHash(data)})
			return
		}
		doc, e := library.Inspect(q.Path, data)
		if e != nil {
			writeJSONError(w, 400, "invalid document")
			return
		}
		ops, e := db.Log(ctx, store.LogQuery{Root: root.identity, Path: q.Path, State: "committed"})
		if e != nil {
			writeJSONError(w, 500, "history unavailable")
			return
		}
		if len(ops) > 0 {
			doc["revision"] = ops[0].Changes[0].Revision
		}
		_, graph, e := inspectTree(ctx, root, nil, "", nil, nil)
		if e != nil {
			writeJSONError(w, 500, "reference analysis unavailable")
			return
		}
		impact := graph.Query(q.Path, "impact")
		doc["incoming"] = impact["incoming"]
		doc["affected"] = impact["affected"]
		doc["rootId"] = root.identity
		doc["publicPath"] = h.workspace.publicPath(root.id, q.Path)
		notes, e := db.ListAnnotations(ctx, root.identity, q.Path)
		if e != nil {
			writeJSONError(w, 500, "annotations unavailable")
			return
		}
		doc["annotations"] = len(notes)
		writeJSON(w, 200, doc)
	}
}

func revisionData(ctx context.Context, db *store.Store, root workspaceRoot, name, rev string) ([]byte, error) {
	c, err := db.LoadChange(ctx, root.identity, rev, "committed")
	if err != nil {
		return nil, err
	}
	p, data, hash := c.Path, c.Content, c.Hash
	if strings.HasSuffix(rev, "~") || hash == "" {
		data, hash = c.Original, c.Before
	} else if c.To != "" {
		p = c.To
	}
	allowed, e := root.scope.admittedByPolicy(p)
	if e != nil || !allowed || p != name || hash == "" || library.Hash(data) != hash || !utf8.Valid(data) {
		return nil, os.ErrNotExist
	}
	if data == nil {
		data = []byte{}
	}
	return data, nil
}

// Pin the authorized root and operation as well as each old/new file hash.
func changePlan(root, action string, strict bool, changes []store.Change) string {
	encoded, _ := json.Marshal(struct {
		Root, Action string
		Strict       bool
		Changes      []store.Change
	}{root, action, strict, changes})
	return library.Hash(encoded)
}

func (h *documentHandler) applyKB(w http.ResponseWriter, r *http.Request, q kb.Request, root workspaceRoot, scope auth.TokenScope, actor string) {
	db := h.auth.dataStore
	ctx := r.Context()
	buf, _ := json.Marshal(q)
	digest := library.Hash(buf)
	if q.ID != "" && !q.DryRun {
		prior, e := db.Replay(ctx, root.identity, actor, q.ID, digest)
		if e != nil {
			writeJSONError(w, 409, e.Error())
			return
		}
		if prior != nil {
			writeJSON(w, 200, map[string]any{"operation": prior, "verified": true, "replayed": true})
			return
		}
	}
	base, err := os.OpenRoot(root.scope.root)
	if err != nil {
		writeJSONError(w, 500, "open document root")
		return
	}
	defer base.Close()
	changes, err := h.planKB(ctx, root, base, q)
	if err != nil {
		status := 400
		if errors.Is(err, files.ErrConflict) {
			status = 409
		}
		if errors.Is(err, os.ErrPermission) {
			status = 403
		}
		if errors.Is(err, os.ErrNotExist) {
			status = 404
		}
		writeJSONError(w, status, err.Error())
		return
	}
	for _, change := range changes {
		if change.Action == "rewrite" && !scope.Can("update") {
			writeJSONError(w, 403, "rewriting incoming references requires update")
			return
		}
	}
	plan := changePlan(root.identity, q.Action, q.Strict, changes)
	if q.Plan != "" && q.Plan != plan {
		writeJSONError(w, 409, "preview changed, review again")
		return
	}
	report, _, err := inspectTree(ctx, root, changes, "", nil, nil)
	if err != nil {
		writeJSONError(w, 500, "check proposed changes")
		return
	}
	if reason := checkReason(report, q.Strict); reason != "" {
		if scope.Resource.Type == auth.ResourceDocument {
			reason = "change would break a document"
		}
		writeJSONError(w, 400, reason)
		return
	}
	op := store.Operation{Root: root.identity, Actor: actor, State: "preview", Changes: changes}
	if !q.DryRun {
		if err = h.install(ctx, base, &op, q.ID, digest); err != nil {
			reportInstallError(w, err)
			return
		}
		var paths []string
		for _, c := range changes {
			paths = append(paths, c.Path)
		}
		cleanEmptyFolders(base, q, paths)
	}
	writeJSON(w, 200, map[string]any{"dryRun": q.DryRun, "plan": plan, "operation": op, "verified": !q.DryRun, "warnings": report.Warnings})
}

func (h *documentHandler) planKB(ctx context.Context, root workspaceRoot, base *os.Root, q kb.Request) ([]store.Change, error) {
	changes := make([]store.Change, 0, len(q.Changes))
	db := h.auth.dataStore
	seen := map[string]bool{}
	moves := map[string]string{}
	var total int
	items, err := expandDirectories(ctx, base, root, q)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		c := store.Change{Path: item.Path, Action: item.Action, To: item.To, Mode: 0644}
		if item.Trash != "" {
			deleted, e := db.LoadChange(ctx, root.identity, item.Trash, "committed")
			if e != nil || !deleted.Trash || library.Hash(deleted.Original) != deleted.Before {
				return nil, os.ErrNotExist
			}
			if !admittedFile(root, deleted.Path) {
				return nil, os.ErrPermission
			}
			c.Path, c.Content, c.From, c.Mode = deleted.Path, deleted.Original, item.Trash, deleted.Mode
			if c.To != "" {
				if files.IsMarkdown(c.To) != files.IsMarkdown(c.Path) {
					return nil, errors.New("restore requires the original file type")
				}
				c.Path, c.To = c.To, ""
			}
			if c.Content == nil {
				c.Content = []byte{}
			}
		}
		for _, name := range []string{c.Path, c.To} {
			if name == "" {
				continue
			}
			if seen[name] {
				return nil, fmt.Errorf("duplicate path %q", name)
			}
			seen[name] = true
			if !admittedFile(root, name) {
				return nil, os.ErrPermission
			}
		}
		old, mode, e := publish.Read(base, c.Path)
		if e != nil {
			return nil, fmt.Errorf("invalid target %q", c.Path)
		}
		c.Original = old
		c.Before = fileHash(old)
		if c.Before != item.Expect {
			return nil, fmt.Errorf("%s: %w (current %s)", c.Path, files.ErrConflict, c.Before)
		}
		if old != nil {
			c.Mode = uint32(mode.Perm())
		}
		switch item.Action {
		case "upload":
			c.Content = *item.Data
			if c.Content == nil {
				c.Content = []byte{}
			}
		case "edit":
			c.Content, e = kb.Edit(old, item)
			if e != nil {
				return nil, e
			}
		case "create", "update":
			c.Content = []byte(*item.Content)
		case "restore":
			if item.Trash == "" {
				c.Content, e = revisionData(ctx, db, root, c.Path, item.Revision)
				if e != nil {
					return nil, os.ErrNotExist
				}
			}
		case "move":
			if dst, _, e := publish.Read(base, c.To); e != nil || dst != nil {
				return nil, fmt.Errorf("%s: %w", c.To, files.ErrConflict)
			}
			c.Content = old
			moves[c.Path] = c.To
		}
		if len(c.Content) > publish.Limit {
			return nil, errors.New("file exceeds 64 MiB")
		}
		c.Hash = fileHash(c.Content)
		total += len(c.Content) + len(c.Original)
		if total > 2*publish.Limit {
			return nil, errors.New("batch including originals exceeds 128 MiB")
		}
		changes = append(changes, c)
	}
	if len(moves) > 0 {
		changes, err = rewriteMoves(ctx, root, base, changes, moves)
		if err != nil {
			return nil, err
		}
		total = 0
		for _, c := range changes {
			total += len(c.Content) + len(c.Original)
			if total > 2*publish.Limit || len(c.Content) > publish.Limit {
				return nil, errors.New("rewrite exceeds batch limit")
			}
		}
	}
	return changes, nil
}

func rewriteMoves(ctx context.Context, root workspaceRoot, base *os.Root, changes []store.Change, moves map[string]string) ([]store.Change, error) {
	_, graph, err := inspectTree(ctx, root, nil, "", nil, nil)
	if err != nil {
		return nil, errors.New("analyze references")
	}
	entries := map[string]string{}
	sources := map[string]bool{}
	for _, e := range graph.Edges {
		if e.Directory != "" {
			entries[e.Directory] = e.To
		}
		if moves[e.To] != "" || moves[e.From] != "" {
			sources[e.From] = true
		}
	}
	index := map[string]int{}
	for i, c := range changes {
		index[c.Path] = i
		if c.To != "" && files.IsMarkdown(c.Path) {
			sources[c.Path] = true
		}
	}
	for _, p := range graph.Documents {
		if !sources[p] {
			continue
		}
		i, found := index[p]
		if !found {
			data, mode, e := publish.Read(base, p)
			if e != nil || data == nil || fileHash(data) != graph.Hashes[p] {
				return nil, fmt.Errorf("%s: %w", p, files.ErrConflict)
			}
			i = len(changes)
			changes = append(changes, store.Change{Action: "rewrite", Path: p, Before: fileHash(data), Content: data, Original: data, Mode: uint32(mode.Perm())})
		}
		c := &changes[i]
		if c.Action == "delete" {
			continue
		}
		to := c.To
		if to == "" {
			to = p
		}
		updated, e := kb.Rewrite(c.Content, p, to, moves, entries)
		if e != nil {
			return nil, e
		}
		c.Content, c.Hash = updated, fileHash(updated)
		if !found && c.Before == c.Hash {
			changes = changes[:i]
		}
	}
	return changes, nil
}
