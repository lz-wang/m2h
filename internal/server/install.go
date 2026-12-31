package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/store"
	library "github.com/lz-wang/m2h/internal/workspace"
)

// A path grant may have expired or been revoked during upload, including
// when the original document moved and its path was reused.
func (h *documentHandler) beginMaintenance(w http.ResponseWriter, r *http.Request, write bool) func() {
	var lock sync.Locker = &h.publication
	if !write {
		lock = h.publication.RLocker()
	}
	lock.Lock()
	if h.needsRecovery.Load() {
		lock.Unlock()
		writeJSONError(w, 503, "knowledge base requires recovery")
		return nil
	}
	if record, ok := r.Context().Value(tokenRecordContextKey{}).(store.TokenRecord); ok {
		current, err := h.auth.dataStore.FindTokenByHash(r.Context(), record.SecretHash)
		if err != nil || current.ID != record.ID {
			lock.Unlock()
			if err != nil && !errors.Is(err, store.ErrTokenNotFound) {
				writeJSONError(w, 500, "validate credential")
			} else {
				writeUnauthorized(w, r.URL.Path)
			}
			return nil
		}
	}
	return lock.Unlock
}

func fileHash(data []byte) string {
	if data == nil {
		return ""
	}
	return library.Hash(data)
}

// replaceChecked only accepts the preimage that was journaled. A missing
// file and an empty file are distinct, even for zero-byte attachments.
func replaceChecked(root *os.Root, name, before, after string, data []byte, mode uint32) error {
	current, _, err := publish.Read(root, name)
	if err != nil {
		return err
	}
	if fileHash(current) != before {
		return files.ErrConflict
	}
	p := filepath.FromSlash(name)
	if after == "" {
		return root.Remove(p)
	}
	if library.Hash(data) != after {
		return errors.New("invalid journal content")
	}
	if err := root.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}
	return files.Replace(root, p, data, os.FileMode(mode), before != "", func(b []byte) bool { return library.Hash(b) == before })
}

func installFile(root *os.Root, c store.Change) error {
	if c.To != "" {
		if err := replaceChecked(root, c.To, "", c.Hash, c.Content, c.Mode); err != nil {
			return err
		}
		return replaceChecked(root, c.Path, c.Before, "", nil, c.Mode)
	}
	return replaceChecked(root, c.Path, c.Before, c.Hash, c.Content, c.Mode)
}

func undoFile(root *os.Root, c store.Change) error {
	restore := func(name, before, after string, data []byte) error {
		b, _, err := publish.Read(root, name)
		if err != nil {
			return err
		}
		if fileHash(b) == before {
			return nil
		}
		return replaceChecked(root, name, after, before, data, c.Mode)
	}
	if c.To != "" {
		if err := restore(c.Path, c.Before, "", c.Original); err != nil {
			return err
		}
		return restore(c.To, "", c.Hash, nil)
	}
	return restore(c.Path, c.Before, c.Hash, c.Original)
}

func rollback(root *os.Root, db *store.Store, op *store.Operation) error {
	for i := len(op.Changes) - 1; i >= 0; i-- {
		if err := undoFile(root, op.Changes[i]); err != nil {
			return fmt.Errorf("undo %s (%s): %w", op.ID, op.Changes[i].Path, err)
		}
	}
	return db.Finish(context.Background(), op, false)
}

// Resolve interrupted installs before admitting readers. A conflicting
// external edit requires intervention and must never be overwritten.
func recoverChanges(ctx context.Context, ws workspace, db *store.Store) error {
	for _, r := range ws.roots {
		ops, err := db.Log(ctx, store.LogQuery{Root: r.identity, State: "pending"})
		if err != nil {
			return err
		}
		for _, op := range ops {
			for i, c := range op.Changes {
				op.Changes[i], err = db.LoadChange(ctx, r.identity, c.Revision, "pending")
				if err != nil {
					return err
				}
			}
			root, e := os.OpenRoot(r.scope.root)
			if e != nil {
				return e
			}
			err = rollback(root, db, &op)
			root.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *documentHandler) invalidateDocuments() {
	h.recent.mu.Lock()
	h.recent.expiresAt = time.Time{}
	h.recent.files = nil
	h.recent.mu.Unlock()
	h.search.invalidate()
}

func (h *documentHandler) install(ctx context.Context, root *os.Root, op *store.Operation, key, digest string) error {
	db := h.auth.dataStore
	if err := db.Prepare(ctx, op, key, digest); err != nil {
		return err
	}
	defer h.invalidateDocuments()
	fail := func(cause error) error {
		if err := rollback(root, db, op); err != nil {
			h.needsRecovery.Store(true)
			return errors.Join(cause, err)
		}
		return cause
	}
	for _, c := range op.Changes {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if err := installFile(root, c); err != nil {
			return fail(err)
		}
	}
	for _, c := range op.Changes {
		name := c.Path
		if c.To != "" {
			if b, _, e := publish.Read(root, name); e != nil || b != nil {
				return fail(files.ErrConflict)
			}
			name = c.To
		}
		b, _, e := publish.Read(root, name)
		if e != nil || fileHash(b) != c.Hash {
			return fail(files.ErrConflict)
		}
		if b != nil && files.IsMarkdown(name) {
			r, _ := h.workspace.rootByIdentity(op.Root)
			if _, _, _, e = h.resolveVisibleDocument(h.workspace.publicPath(r.id, name)); e != nil {
				return fail(e)
			}
		}
	}
	if err := db.Finish(context.Background(), op, true); err != nil {
		return fail(err)
	}
	return nil
}
