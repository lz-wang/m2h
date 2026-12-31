package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/kb"
	"github.com/lz-wang/m2h/internal/store"
	library "github.com/lz-wang/m2h/internal/workspace"
)

type kbResponse struct {
	Incoming   []check.Edge      `json:"incoming"`
	PublicPath string            `json:"publicPath"`
	HTML       string            `json:"html"`
	Title      string            `json:"title"`
	Operation  store.Operation   `json:"operation"`
	Plan       string            `json:"plan"`
	Content    string            `json:"content"`
	Replayed   bool              `json:"replayed"`
	Verified   bool              `json:"verified"`
	Operations []store.Operation `json:"operations"`
}

func kbFixture(t *testing.T) (*annotationFixture, string) {
	f := newAnnotationFixture(t)
	f.stack.writers = []string{"alice"}
	f.stack.managers = []string{"alice"}
	f.stack.dataDir = f.dataDir
	return f, issue(t, f, "manage", map[string]any{"type": "all_published"}, 201)
}

func kbCall(t *testing.T, f *annotationFixture, token string, q kb.Request, status int) kbResponse {
	t.Helper()
	body := callAgent(t, f, token, "POST", "/api/kb", q, status)
	var result kbResponse
	if e := json.Unmarshal(body, &result); e != nil {
		t.Fatal(e)
	}
	return result
}

func textPointer(s string) *string { return &s }

func TestKBManagement(t *testing.T) {
	f, mgr := kbFixture(t)
	id := f.document.Ref.RootID
	root := map[string]any{"type": "root", "rootId": id}
	rw := issue(t, f, "write", root, 201)
	read := issue(t, f, "read", root, 201)
	doc := issue(t, f, "read", map[string]any{"type": "document", "rootId": id, "path": "guide.md"}, 201)
	run := func(q kb.Request, status int) kbResponse { t.Helper(); return kbCall(t, f, mgr, q, status) }
	callAgent(t, f, mgr, "GET", "/api/kb", nil, 405)
	callAgent(t, f, mgr, "POST", "/api/kb", map[string]any{"invalid": true}, 400)
	run(kb.Request{Action: "bad"}, 400)
	run(kb.Request{Action: "check", RootID: "other"}, 403)
	run(kb.Request{Action: "check", Path: "no.md"}, 404)
	run(kb.Request{Action: "check", Enable: []string{"not.real"}}, 400)
	run(kb.Request{Action: "check", Path: "guide.md"}, 200)
	run(kb.Request{Action: "rules"}, 404)
	writeTestFile(t, filepath.Join(f.dataDir, "rules", id, "index.md"), "Read me")
	if v := run(kb.Request{Action: "rules"}, 200); v.Content != "Read me" {
		t.Fatal(v)
	}
	run(kb.Request{Action: "inspect", Path: "guide.md"}, 200)
	run(kb.Request{Action: "inspect"}, 400)
	run(kb.Request{Action: "inspect", Path: "missing.md"}, 404)
	writeTestFile(t, filepath.Join(f.docsDir, "invalid.md"), "---\ntitle: [\n---\n")
	run(kb.Request{Action: "inspect", Path: "invalid.md"}, 400)
	writeTestFile(t, filepath.Join(f.docsDir, "invalid.md"), "\xff")
	run(kb.Request{Action: "current", Path: "invalid.md"}, 400)
	writeTestFile(t, filepath.Join(f.docsDir, "invalid.md"), "# valid")
	run(kb.Request{Action: "rules", Path: "missing"}, 404)
	kbCall(t, f, doc, kb.Request{Action: "log"}, 403)
	kbCall(t, f, rw, kb.Request{Action: "trash"}, 403)
	a := "# A\n\n[B](b.md)\n"
	b := "# B\n\n[A](a.md)\n"
	q := kb.Request{Action: "apply", DryRun: true, ID: "test", Changes: []kb.Input{{Action: "create", Path: "a.md", Content: &a}, {Action: "create", Path: "b.md", Content: &b}}}
	kbCall(t, f, read, q, 403)
	preview := kbCall(t, f, rw, q, 200)
	if preview.Verified || len(preview.Operation.Changes) != 2 {
		t.Fatal(preview)
	}
	if _, e := os.Stat(filepath.Join(f.docsDir, "a.md")); !os.IsNotExist(e) {
		t.Fatal("wrote on preview")
	}
	q.DryRun = false
	q.Plan = library.Hash(nil)
	run(q, 409)
	q.Plan = preview.Plan
	q.Strict = true
	run(q, 409)
	q.Strict = false
	created := kbCall(t, f, rw, q, 200)
	if !created.Verified || !kbCall(t, f, rw, q, 200).Replayed {
		t.Fatal(created)
	}
	rev := created.Operation.Changes[0].Revision
	q.Changes[0].Content = textPointer("changed")
	run(q, 409)
	if v := run(kb.Request{Action: "inspect", Path: "a.md"}, 200); v.PublicPath != "a.md" || len(v.Incoming) != 1 || v.Incoming[0].From != "b.md" {
		t.Fatal(v)
	}
	if v := run(kb.Request{Action: "revision", Path: "a.md", Revision: rev}, 200); v.Content != a {
		t.Fatal(v)
	}
	run(kb.Request{Action: "revision", Path: "b.md", Revision: rev}, 404)
	run(kb.Request{Action: "revision", Path: "b.md", Revision: "invalid"}, 404)
	del := kb.Input{Action: "delete", Path: "a.md", Expect: library.Hash([]byte(a))}
	kbCall(t, f, rw, kb.Request{Action: "apply", Changes: []kb.Input{del}}, 403)
	apply := func(status int, c ...kb.Input) kbResponse {
		t.Helper()
		return run(kb.Request{Action: "apply", Changes: c}, status)
	}
	apply(400, del)
	apply(400, del, del)
	apply(403, kb.Input{Action: "create", Path: "dir/n.md", Content: &a})
	apply(409, kb.Input{Action: "update", Path: "a.md", Expect: f.document.Hash, Content: &b})
	apply(409, kb.Input{Action: "move", Path: "a.md", Expect: del.Expect, To: "b.md"})
	moved := apply(200, kb.Input{Action: "move", Path: "a.md", Expect: del.Expect, To: "new.md"})
	if len(moved.Operation.Changes) != 2 {
		t.Fatal(moved)
	}
	if got := string(callAgent(t, f, mgr, "GET", "/raw/b.md", nil, 200)); !strings.Contains(got, "(new.md)") {
		t.Fatal(got)
	}
	del.Path = "new.md"
	deleted := apply(200, del, kb.Input{Action: "delete", Path: "b.md", Expect: moved.Operation.Changes[1].Hash})
	trash := run(kb.Request{Action: "trash"}, 200)
	if len(trash.Operations) != 1 || len(trash.Operations[0].Changes) != 2 {
		t.Fatal(trash)
	}
	restore := []kb.Input{{Action: "restore", Trash: deleted.Operation.Changes[0].Revision}, {Action: "restore", Trash: deleted.Operation.Changes[1].Revision}}
	apply(200, restore...)
	apply(404, restore...)
	apply(200, kb.Input{Action: "restore", Path: "b.md", Revision: restore[1].Trash, Expect: moved.Operation.Changes[1].Hash})
	apply(404, kb.Input{Action: "restore", Path: "b.md", Revision: "missing", Expect: moved.Operation.Changes[1].Hash})
	if len(run(kb.Request{Action: "log", ID: created.Operation.ID}, 200).Operations) != 1 {
		t.Fatal("log")
	}
	f.stack.managers = nil
	kbCall(t, f, mgr, kb.Request{Action: "check"}, 403)
	issue(t, f, "manage", root, 403)
}

func TestKBPathGrants(t *testing.T) {
	f, mgr := kbFixture(t)
	root := f.document.Ref.RootID
	db := f.stack.dataStore
	ctx := t.Context()
	response := f.createAnnotation(t, f.alice, "carry me")
	response.Body.Close()
	if response.StatusCode != 201 {
		t.Fatal(response.StatusCode)
	}
	_, err := db.CreateShare(ctx, store.Share{ID: "one", RootID: root, OwnerID: "local:alice", OwnerName: "alice", DocumentPath: "guide.md"})
	if err != nil {
		t.Fatal(err)
	}
	grant := issue(t, f, "read", map[string]any{"type": "document", "rootId": root, "path": "guide.md"}, 201)
	change := func(c kb.Input) kbResponse {
		return kbCall(t, f, mgr, kb.Request{Action: "apply", Changes: []kb.Input{c}}, 200)
	}
	change(kb.Input{Action: "move", Path: "guide.md", To: "new.md", Expect: f.document.Hash})
	change(kb.Input{Action: "create", Path: "guide.md", Content: textPointer("Other\n")})
	callAgent(t, f, grant, "GET", "/raw/guide.md", nil, 401)
	if _, err := db.FindShare(ctx, "one", time.Now()); err == nil {
		t.Fatal("share still active")
	}
	notes, e := db.ListAnnotations(ctx, root, "new.md")
	if e != nil || len(notes) != 1 {
		t.Fatal(notes, e)
	}
	deleted := change(kb.Input{Action: "delete", Path: "new.md", Expect: f.document.Hash})
	if got, e := db.Feedback(ctx, root); e != nil || len(got) != 0 {
		t.Fatal(got, e)
	}
	change(kb.Input{Action: "restore", To: "other.md", Trash: deleted.Operation.Changes[0].Revision})
	if got, e := db.ListAnnotations(ctx, root, "other.md"); e != nil || len(got) != 1 || got[0].ID != notes[0].ID {
		t.Fatal(got, e)
	}
}

func TestKBSessionAndInvalidRequests(t *testing.T) {
	f, _ := kbFixture(t)
	for _, tc := range []struct {
		user   *http.Cookie
		status int
	}{{f.bob, 403}, {f.alice, 200}} {
		req, _ := http.NewRequest("POST", f.server.URL+"/api/kb", strings.NewReader(`{"action":"apply","changes":[{"action":"create","path":"page.md","content":"ok"}]}`))
		req.Header.Set("Origin", f.server.URL)
		req.AddCookie(tc.user)
		res := f.do(req)
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Fatal(res.StatusCode)
		}
	}
	for _, tc := range []struct {
		cause  error
		status int
	}{{files.ErrConflict, 409}, {os.ErrInvalid, 500}} {
		w := httptest.NewRecorder()
		reportInstallError(w, tc.cause)
		if w.Code != tc.status {
			t.Fatal(w.Code)
		}
	}
}

func TestKBDraft(t *testing.T) {
	f, mgr := kbFixture(t)
	read := issue(t, f, "read", map[string]any{"type": "all_published"}, 201)
	q := kb.Request{Action: "preview", Path: "guide.md", Content: textPointer("---\ntitle: Draft\n---\n# Preview\n\n[link](a.md)\n")}
	kbCall(t, f, read, q, 403)
	result := kbCall(t, f, mgr, q, 200)
	if result.Title != "Draft" || !strings.Contains(result.HTML, `href="/doc/a.md"`) {
		t.Fatal(result)
	}
	if bytes, err := os.ReadFile(filepath.Join(f.docsDir, q.Path)); err != nil || library.Hash(bytes) != f.document.Hash {
		t.Fatal("wrote preview", err)
	}
	if len(kbCall(t, f, mgr, kb.Request{Action: "log"}, 200).Operations) > 0 {
		t.Fatal("journaled preview")
	}
	q.Path = "missing.md"
	kbCall(t, f, mgr, q, 404)
	q.Path = "asset.txt"
	kbCall(t, f, mgr, q, 400)
	q.Path = "guide.md"
	q.Content = textPointer("---\ntitle: [broken\n---\n")
	kbCall(t, f, mgr, q, 422)
	q.Content = nil
	kbCall(t, f, mgr, q, 400)
}

func TestKBRechecksGrantAfterUpload(t *testing.T) {
	f, manager := kbFixture(t)
	token := issue(t, f, "write", map[string]any{"type": "document", "rootId": f.document.Ref.RootID, "path": "guide.md"}, 201)
	data, e := os.ReadFile(filepath.Join(f.docsDir, "guide.md"))
	if e != nil {
		t.Fatal(e)
	}
	reader, pipe := io.Pipe()
	defer pipe.Close()
	req := httptest.NewRequest("POST", "/api/kb", reader)
	req.Header.Set("Authorization", "Bearer "+token)
	done := make(chan int, 1)
	go func() {
		defer reader.Close()
		w := httptest.NewRecorder()
		f.server.Config.Handler.ServeHTTP(w, req)
		done <- w.Code
	}()
	body, _ := json.Marshal(kb.Request{Action: "apply", Changes: []kb.Input{{Action: "update", Path: "guide.md", Content: textPointer("stale"), Expect: f.document.Hash}}})
	if _, err := pipe.Write(body[:1]); err != nil {
		t.Fatal(err)
	}
	// Start a real move while the upload is still incomplete.
	move, _ := json.Marshal(kb.Request{Action: "apply", Changes: []kb.Input{{Action: "move", Path: "guide.md", To: "moved.md", Expect: f.document.Hash}}})
	completed := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("POST", "/api/kb", strings.NewReader(string(move)))
		r.Header.Set("Authorization", "Bearer "+manager)
		w := httptest.NewRecorder()
		f.server.Config.Handler.ServeHTTP(w, r)
		completed <- w.Code
	}()
	select {
	case status := <-completed:
		if status != 200 {
			t.Fatal(status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("slow upload blocked other requests")
	}
	kbCall(t, f, manager, kb.Request{Action: "apply", Changes: []kb.Input{{Action: "create", Path: "guide.md", Content: textPointer(string(data))}}}, 200)
	if _, err := pipe.Write(body[1:]); err != nil {
		t.Fatal(err)
	}
	pipe.Close()
	if status := <-done; status != 401 {
		t.Fatal("reused stale path grant", status)
	}
	if got, err := os.ReadFile(filepath.Join(f.docsDir, "guide.md")); err != nil || fileHash(got) != f.document.Hash {
		t.Fatal("changed replacement document", err)
	}
}
