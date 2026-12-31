package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/kb"
	"github.com/lz-wang/m2h/internal/publish"
	library "github.com/lz-wang/m2h/internal/workspace"
)

func TestKBFiles(t *testing.T) {
	f, token := kbFixture(t)
	input, e := files.Resolve(f.docsDir)
	if e != nil {
		t.Fatal(e)
	}
	ws, e := newWorkspace([]files.Input{input}, files.DiscoverOptions{Depth: 6, SkipHidden: true}, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = ws.assignIdentities(t.Context(), f.stack.dataStore.EnsureDocumentRoot); e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewServer(newDocumentHandlerWithAuth(t.Context(), ws, nil, fstest.MapFS{}, "test", false, "", f.stack))
	defer srv.Close()
	f.server = srv
	run := func(q kb.Request, status int) kbResponse { t.Helper(); return kbCall(t, f, token, q, status) }
	apply := func(status int, changes ...kb.Input) kbResponse {
		t.Helper()
		return run(kb.Request{Action: "apply", Changes: changes}, status)
	}
	path := "old/img.png"
	pic := []byte{0, 1, 2, 255}
	upload := kb.Input{Action: "upload", Path: path, Asset: true, Data: &pic}
	apply(200, upload)
	apply(409, upload)
	var down struct {
		Data []byte
		Hash string
	}
	if e = json.Unmarshal(callAgent(t, f, token, "POST", "/api/kb", kb.Request{Action: "download", Path: path}, 200), &down); e != nil || fileHash(down.Data) != fileHash(pic) || down.Hash != fileHash(pic) {
		t.Fatal(down, e)
	}
	run(kb.Request{Action: "download", Path: "bad.png"}, 404)
	list := func(unused bool) string {
		return string(callAgent(t, f, token, "POST", "/api/kb", kb.Request{Action: "assets", Unused: unused}, 200))
	}
	if !strings.Contains(list(true), path) {
		t.Fatal("missing unused asset")
	}
	a := "# A\n\n![p](img.png)\n\n[G](../guide.md)\n"
	b := "# Index\n\n[A](old/a.md)\n"
	apply(200, kb.Input{Action: "create", Path: "old/a.md", Content: &a}, kb.Input{Action: "create", Path: "index.md", Content: &b})
	if strings.Contains(list(true), path) || !strings.Contains(list(false), path) {
		t.Fatal("bad asset filter")
	}
	apply(400, kb.Input{Action: "delete", Asset: true, Path: path, Expect: down.Hash})
	q := kb.Request{Action: "apply", Changes: []kb.Input{{Action: "move", Path: "old", To: "dest/sub", Recursive: true}}}
	run(q, 400)
	q.DryRun = true
	q.Plan = run(q, 200).Plan
	q.DryRun = false
	writeTestFile(t, filepath.Join(f.docsDir, "old", "another.md"), "more")
	run(q, 409)
	q.Plan = ""
	q.DryRun = true
	q.Plan = run(q, 200).Plan
	q.DryRun = false
	run(q, 200)
	if _, e = os.Stat(filepath.Join(f.docsDir, "old")); !os.IsNotExist(e) {
		t.Fatal("old directory exists")
	}
	data := run(kb.Request{Action: "current", Path: "dest/sub/a.md"}, 200).Content
	if !strings.Contains(data, "(../../guide.md)") || !strings.Contains(data, "(img.png)") {
		t.Fatal(data)
	}
	if got := run(kb.Request{Action: "current", Path: "index.md"}, 200).Content; !strings.Contains(got, "dest/sub/a.md") {
		t.Fatal(got)
	}
	change := kb.Input{Action: "edit", Path: "dest/sub/a.md", Mode: "replace", Target: "none", Content: textPointer("new"), Expect: library.Hash([]byte(data))}
	apply(400, change)
	change.Target = "# A"
	change.Content = textPointer("# title")
	apply(200, change)
	q.Changes = []kb.Input{{Action: "delete", Path: "dest", Recursive: true}}
	q.Plan = ""
	q.DryRun = true
	run(q, 400)
	ix := run(kb.Request{Action: "current", Path: "index.md"}, 200).Content
	q.Changes = append(q.Changes, kb.Input{Action: "delete", Path: "index.md", Expect: library.Hash([]byte(ix))})
	q.Plan = run(q, 200).Plan
	q.DryRun = false
	deleted := run(q, 200)
	for _, c := range deleted.Operation.Changes {
		if c.Path == "dest/sub/img.png" {
			apply(400, kb.Input{Action: "restore", Trash: c.Revision, To: "attack.md"})
			apply(200, kb.Input{Action: "restore", Trash: c.Revision, To: "image.png"})
		}
	}
	if !strings.Contains(list(false), "image.png") {
		t.Fatal("not restored")
	}
	if err := os.Symlink(f.docsDir, filepath.Join(f.docsDir, "link")); err != nil {
		t.Fatal(err)
	}
	run(kb.Request{Action: "apply", DryRun: true, Changes: []kb.Input{{Action: "delete", Path: "link", Recursive: true}}}, 400)
	run(kb.Request{Action: "apply", DryRun: true, Changes: []kb.Input{{Action: "move", Path: "dest", To: "guide.md", Recursive: true}}}, 409)
}

func TestKBRestrictedActionsAndPurge(t *testing.T) {
	f, token := kbFixture(t)
	grant := func(action string, want int) string {
		t.Helper()
		status, tok := (&tokenFixture{f.authedTestServer}).createTokenViaSession(t, f.alice, map[string]any{"kind": "persistent", "name": "restricted", "scope": map[string]any{"permission": "manage", "actions": []string{action}, "resource": map[string]string{"type": "all_published"}}})
		if status != want {
			t.Fatalf("grant %s: %d", action, status)
		}
		return tok.Secret
	}
	grant("invalid", 400)
	grant("purge", 403)
	f.stack.purgers = []string{"alice"}
	purge := grant("purge", 201)
	create := grant("create", 201)
	for _, tc := range []struct{ token, want, deny string }{{purge, "purge", "write"}, {create, "write", "delete"}, {grant("move", 201), "move", "edit"}} {
		var caps struct {
			Features []string `json:"features"`
		}
		if json.Unmarshal(callAgent(t, f, tc.token, "GET", "/api/capabilities", nil, 200), &caps) != nil || !slices.Contains(caps.Features, tc.want) || slices.Contains(caps.Features, tc.deny) {
			t.Fatal(caps)
		}
	}
	createQ := kb.Request{Action: "apply", Changes: []kb.Input{{Action: "create", Path: "a.md", Content: textPointer("body")}}}
	rev := kbCall(t, f, create, createQ, 200).Operation.Changes[0].Revision
	del := kb.Request{Action: "apply", Changes: []kb.Input{{Action: "delete", Path: "a.md", Expect: library.Hash([]byte("body"))}}}
	kbCall(t, f, create, del, 403)
	callAgent(t, f, grant("delete", 201), "POST", "/api/publish", publish.Batch{RootID: f.document.Ref.RootID, Files: []publish.File{{Path: "new.md", Hash: library.Hash([]byte("new"))}}}, 403)
	deleted := kbCall(t, f, token, del, 200).Operation.Changes[0]
	q := kb.Request{Action: "purge", Revision: rev, DryRun: true}
	kbCall(t, f, token, q, 403)
	q.Plan = kbCall(t, f, purge, q, 200).Plan
	q.DryRun = false
	q.TrashOnly = true
	kbCall(t, f, purge, q, 409)
	q.TrashOnly = false
	kbCall(t, f, purge, q, 200)
	kbCall(t, f, token, kb.Request{Action: "revision", Path: "a.md", Revision: rev}, 404)
	q = kb.Request{Action: "purge", TrashOnly: true, KeepBytes: new(int64), DryRun: true}
	q.Plan = kbCall(t, f, purge, q, 200).Plan
	q.DryRun = false
	kbCall(t, f, purge, q, 200)
	kbCall(t, f, token, kb.Request{Action: "apply", Changes: []kb.Input{{Action: "restore", Trash: deleted.Revision}}}, 404)
	f.stack.purgers = nil
	kbCall(t, f, purge, q, 403)
}

func TestKBBindsPlanToRoot(t *testing.T) {
	f, manager := kbFixture(t)
	other := t.TempDir()
	ws, err := newWorkspace([]files.Input{resolveTestInput(t, f.docsDir), resolveTestInput(t, other)}, files.DiscoverOptions{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = ws.assignIdentities(t.Context(), f.stack.dataStore.EnsureDocumentRoot); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newDocumentHandlerWithAuth(t.Context(), ws, nil, fstest.MapFS{}, "test", false, "", f.stack))
	defer srv.Close()
	f.server = srv
	q := kb.Request{Action: "apply", DryRun: true, Changes: []kb.Input{{Action: "create", Path: "hello.md", Content: textPointer("Hi")}}}
	kbCall(t, f, manager, q, 403)
	q.RootID = ws.roots[0].identity
	q.Plan = kbCall(t, f, manager, q, 200).Plan
	q.DryRun = false
	q.RootID = ws.roots[1].identity
	kbCall(t, f, manager, q, 409)
	if _, err = os.Stat(filepath.Join(other, "hello.md")); !os.IsNotExist(err) {
		t.Fatal("reused plan in other root")
	}
	q.Plan = ""
	kbCall(t, f, manager, q, 200)
	inspect := kb.Request{Action: "inspect", Path: "hello.md", RootID: q.RootID}
	if result := kbCall(t, f, manager, inspect, 200); result.PublicPath != "r1/hello.md" {
		t.Fatal(result.PublicPath)
	}
	first := issue(t, f, "read", map[string]any{"type": "root", "rootId": ws.roots[0].identity}, 201)
	kbCall(t, f, first, inspect, 403)
	kbCall(t, f, first, kb.Request{Action: "log", RootID: q.RootID}, 403)
}
