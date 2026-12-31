package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/kb"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/store"
)

func admittedFile(root workspaceRoot, p string) bool {
	if !kb.ValidPath(p) {
		return false
	}
	if files.IsMarkdown(p) {
		ok, e := root.scope.admittedByPolicy(p)
		return ok && e == nil
	}
	ok, e := root.scope.assetAdmittedByPolicy(p)
	return ok && e == nil
}

// A recursive change binds every member's version through the plan hash.
// Refuse mixed trees instead of silently moving only a visible subset.
func expandDirectories(ctx context.Context, base *os.Root, root workspaceRoot, q kb.Request) ([]kb.Input, error) {
	var items []kb.Input
	for _, item := range q.Changes {
		if !item.Recursive {
			items = append(items, item)
			continue
		}
		if !q.DryRun && q.Plan == "" {
			return nil, errors.New("recursive change requires --plan from --dry-run")
		}
		if _, _, err := publish.Read(base, item.Path+"/probe"); err != nil {
			return nil, errors.New("invalid source directory")
		}
		if item.To != "" {
			if _, e := base.Lstat(filepath.FromSlash(item.To)); !os.IsNotExist(e) {
				return nil, files.ErrConflict
			}
		}
		start := len(items)
		err := fs.WalkDir(base.FS(), item.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !kb.ValidPath(p) || d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("unsafe directory member %q", p)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() {
				return nil
			}
			if len(items) >= 20000 || !d.Type().IsRegular() || !admittedFile(root, p) {
				return fmt.Errorf("unmanageable directory member %q", p)
			}
			b, _, e := publish.Read(base, p)
			if e != nil || b == nil {
				return files.ErrConflict
			}
			next := kb.Input{Action: item.Action, Path: p, Expect: fileHash(b), Asset: !files.IsMarkdown(p)}
			if item.To != "" {
				next.To = item.To + strings.TrimPrefix(p, item.Path)
			}
			items = append(items, next)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(items) == start {
			return nil, errors.New("empty directory")
		}
	}
	return items, nil
}

func cleanEmptyFolders(base *os.Root, q kb.Request, paths []string) {
	for _, c := range q.Changes {
		if !c.Recursive {
			continue
		}
		for _, p := range paths {
			for dir := path.Dir(p); dir == c.Path || strings.HasPrefix(dir, c.Path+"/"); dir = path.Dir(dir) {
				// Remove only empty directories. Unrelated files always survive.
				info, e := base.Lstat(filepath.FromSlash(dir))
				if e != nil || !info.IsDir() || base.Remove(filepath.FromSlash(dir)) != nil {
					break
				}
			}
		}
	}
}

func serveKBAssets(w http.ResponseWriter, r *http.Request, root workspaceRoot, q kb.Request) {
	base, e := os.OpenRoot(root.scope.root)
	if e != nil {
		writeJSONError(w, 500, "open root")
		return
	}
	defer base.Close()
	if q.Action == "download" {
		if !admittedFile(root, q.Path) {
			writeJSONError(w, 403, "attachment excluded")
			return
		}
		b, _, e := publish.Read(base, q.Path)
		if e != nil || b == nil {
			writeJSONError(w, 404, "attachment unavailable")
			return
		}
		writeJSON(w, 200, map[string]any{"data": b, "hash": fileHash(b), "bytes": len(b), "path": q.Path})
		return
	}
	_, g, e := inspectTree(r.Context(), root, nil, "", nil, nil)
	if e != nil {
		writeJSONError(w, 500, "check references")
		return
	}
	used := map[string]bool{}
	for _, edge := range g.Edges {
		used[edge.To] = true
		used[edge.Canonical] = true
	}
	result := []map[string]any{}
	e = fs.WalkDir(base.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if r.Context().Err() != nil {
			return r.Context().Err()
		}
		if d.IsDir() {
			if p != "." && !kb.ValidPath(p) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || files.IsMarkdown(p) || q.Unused && used[p] || !admittedFile(root, p) {
			return nil
		}
		b, _, err := publish.Read(base, p)
		if err != nil || b == nil {
			return errors.New("cannot inspect attachment")
		}
		result = append(result, map[string]any{"path": p, "bytes": len(b), "hash": fileHash(b), "referenced": used[p]})
		return nil
	})
	if e != nil {
		writeJSONError(w, 500, "list attachments")
		return
	}
	writeJSON(w, 200, map[string]any{"assets": result})
}

func (h *documentHandler) purgeKB(w http.ResponseWriter, r *http.Request, root workspaceRoot, q kb.Request, actor string) {
	db := h.auth.dataStore
	ops, err := db.Log(r.Context(), store.LogQuery{Root: root.identity, State: "committed"})
	if err != nil {
		writeJSONError(w, 500, "read retention candidates")
		return
	}
	var bytes, kept int64
	selected := []store.Change{}
	age, _ := time.ParseDuration(q.OlderThan)
	for _, op := range ops {
		for _, c := range op.Changes {
			if c.Purged || c.Trash != q.TrashOnly || q.Revision != "" && q.Revision != c.Revision || age > 0 && time.Since(time.UnixMilli(op.Created)) < age {
				continue
			}
			kept += c.Bytes
			if q.KeepBytes != nil && kept <= *q.KeepBytes {
				continue
			}
			bytes += c.Bytes
			selected = append(selected, c)
		}
	}
	encoded, _ := json.Marshal(selected)
	plan := fileHash(encoded)
	if q.Plan != "" && q.Plan != plan {
		writeJSONError(w, 409, "purge selection changed")
		return
	}
	result := map[string]any{"changes": selected, "bytes": bytes, "plan": plan, "dryRun": q.DryRun}
	if !q.DryRun && len(selected) > 0 {
		id, e := db.Purge(r.Context(), root.identity, actor, selected)
		if e != nil {
			writeJSONError(w, 500, "purge failed")
			return
		}
		result["id"] = id
		result["verified"] = true
	}
	writeJSON(w, 200, result)
}
