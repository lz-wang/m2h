package server

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/store"
)

func TestInterruptedBatchRecovery(t *testing.T) {
	f := newAnnotationFixture(t)
	ctx := t.Context()
	db := f.stack.dataStore
	input, err := files.Resolve(f.docsDir)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := newWorkspace([]files.Input{input}, files.DiscoverOptions{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = ws.assignIdentities(ctx, db.EnsureDocumentRoot); err != nil {
		t.Fatal(err)
	}
	base, err := os.OpenRoot(f.docsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	change := func(path, to, original, content string) store.Change {
		c := store.Change{Path: path, To: to, Mode: 0600}
		if original != "" {
			c.Original = []byte(original)
			writeTestFile(t, filepath.Join(f.docsDir, path), original)
		}
		if content != "" {
			c.Content = []byte(content)
		}
		c.Before = fileHash(c.Original)
		c.Hash = fileHash(c.Content)
		return c
	}
	op := store.Operation{Root: f.document.Ref.RootID, Actor: "test", Changes: []store.Change{change("old.md", "new.md", "one", "one"), change("two.md", "", "two", "three"), change("created.md", "", "", "four"), change("remove.md", "", "gone", "")}}
	if err = db.Prepare(ctx, &op, "", ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range op.Changes {
		if err = installFile(base, c); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(f.docsDir, "two.md"), "external")
	if err = recoverChanges(ctx, ws, db); err == nil {
		t.Fatal("overwrote external edit")
	}
	if b, _ := base.ReadFile("two.md"); string(b) != "external" {
		t.Fatal(string(b))
	}
	writeTestFile(t, filepath.Join(f.docsDir, "two.md"), "three")
	if err = recoverChanges(ctx, ws, db); err != nil {
		t.Fatal(err)
	}
	for _, c := range op.Changes {
		b, _ := base.ReadFile(c.Path)
		if fileHash(b) != c.Before {
			t.Fatalf("%s: %q", c.Path, b)
		}
	}
	if _, err = base.Stat("new.md"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err = recoverChanges(ctx, ws, db); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRollsBackAfterPartialWrite(t *testing.T) {
	f := newAnnotationFixture(t)
	root, err := os.OpenRoot(f.docsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	h := &documentHandler{auth: f.stack}
	h.search = newSearchIndex(h, nil)
	data := []byte("new")
	op := store.Operation{Root: f.document.Ref.RootID, Actor: "test", Changes: []store.Change{
		{Action: "create", Path: "created.md", Mode: 0600, Hash: fileHash(data), Content: data},
		{Action: "create", Path: "bad.md", Mode: 0600, Hash: fileHash(data), Content: []byte("mismatch")},
	}}
	if err = h.install(t.Context(), root, &op, "", ""); err == nil || op.State != "rolled_back" || h.needsRecovery.Load() {
		t.Fatal(err, op)
	}
	if _, err = root.Stat("created.md"); !os.IsNotExist(err) {
		t.Fatal("partial batch on disk", err)
	}
	if err = replaceChecked(root, "../outside.md", "", "", nil, 0); err == nil {
		t.Fatal("outside root")
	}
}

func TestMaintenanceAfterFailedRollback(t *testing.T) {
	f := newAnnotationFixture(t)
	base, err := os.OpenRoot(f.docsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	h := &documentHandler{auth: f.stack}
	h.search = newSearchIndex(h, nil)
	data := []byte("# Draft")
	op := store.Operation{Root: f.document.Ref.RootID, Actor: "session", Changes: []store.Change{
		{Action: "create", Path: "guide.md", Mode: 0600, Content: data, Hash: fileHash(data)},
	}}
	if h.install(t.Context(), base, &op, "", "") == nil || !h.needsRecovery.Load() {
		t.Fatal("did not stop on external change")
	}
	if b, _ := base.ReadFile("guide.md"); fileHash(b) != f.document.Hash {
		t.Fatal("overwrote unexpected file")
	}
	req := httptest.NewRequest("POST", "/api/kb", nil)
	for _, write := range []bool{false, true} {
		w := httptest.NewRecorder()
		if h.beginMaintenance(w, req, write) != nil || w.Code != 503 {
			t.Fatal("recovery gate", w.Code)
		}
	}
	h.needsRecovery.Store(false)
	ctx, cancel := context.WithCancel(context.WithValue(req.Context(), tokenRecordContextKey{}, store.TokenRecord{ID: "token"}))
	cancel()
	w := httptest.NewRecorder()
	if h.beginMaintenance(w, req.WithContext(ctx), true) != nil || w.Code != 500 {
		t.Fatal(w.Code)
	}
	if h.install(ctx, base, &op, "", "") == nil {
		t.Fatal("accepted cancelled write")
	}
	if _, err := base.Stat("guide.md"); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenanceAccountOptions(t *testing.T) {
	opts := authenticatedOptions(t, localAuthConfig())
	opts.Purgers = []string{"alice"}
	if _, err := normalizeOptions(opts); err == nil {
		t.Fatal("unrestricted purge")
	}
	opts.Managers = []string{"alice"}
	if _, err := normalizeOptions(opts); err != nil {
		t.Fatal(err)
	}
	opts.Writers = []string{" "}
	if _, err := normalizeOptions(opts); err == nil {
		t.Fatal("blank name")
	}
	if _, err := normalizeOptions(Options{Inputs: opts.Inputs, Managers: opts.Managers}); err == nil {
		t.Fatal("anonymous manager")
	}
}
