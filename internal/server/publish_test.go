package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/remote"
	library "github.com/lz-wang/m2h/internal/workspace"
)

func TestPublication(t *testing.T) {
	f := newAnnotationFixture(t)
	f.stack.writers = []string{"alice"}
	all := map[string]any{"type": "all_published"}
	writer := issue(t, f, "write", all, 201)
	reader := issue(t, f, "read", all, 201)
	one := issue(t, f, "write", map[string]any{"type": "document", "rootId": f.document.Ref.RootID, "path": "guide.md"}, 201)
	id := f.document.Ref.RootID
	t.Setenv("M2H_CONFIG_DIR", t.TempDir())
	t.Setenv("M2H_TEST", writer)
	if err := remote.Save("remotes.json", remote.Profiles{"test": {URL: f.server.URL, TokenEnv: "M2H_TEST"}}); err != nil {
		t.Fatal(err)
	}
	c, err := remote.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) { writeTestFile(t, filepath.Join(dir, name), content) }
	write("a.md", "# Hello\n\n![A](a.png)\n")
	write("a.png", "picture")
	opt := publish.Options{Check: check.Options{Input: dir, Depth: 4}, DryRun: true}
	run := func() publish.Result {
		t.Helper()
		r, err := publish.Run(context.Background(), c, opt)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	caps := string(callAgent(t, f, writer, "GET", "/api/capabilities", nil, 200))
	if !strings.Contains(caps, id) || !strings.Contains(caps, "publish") || !strings.Contains(caps, "syntax") {
		t.Fatal(caps)
	}
	for _, path := range []string{"/api/search?q=Hello", "/api/recent"} {
		callAgent(t, f, reader, "GET", path, nil, 200)
	}
	first := run()
	if len(first.Changes) != 2 || first.Verified {
		t.Fatal(first)
	}
	if _, e := os.Stat(filepath.Join(f.docsDir, "a.png")); !os.IsNotExist(e) {
		t.Fatal("dry run wrote attachment")
	}
	opt.DryRun = false
	if r := run(); !r.Verified || r.Changes[1].URL != f.server.URL+"/doc/a.md" {
		t.Fatal(r)
	}
	for _, path := range []string{"/api/search?q=Hello", "/api/recent"} {
		if data := string(callAgent(t, f, reader, "GET", path, nil, 200)); !strings.Contains(data, "a.md") {
			t.Fatal(path, data)
		}
	}
	if r := run(); r.Changes[0].Action != "unchanged" {
		t.Fatal(r)
	}
	write("a.png", "new")
	if r := run(); r.Changes[0].Action != "update" {
		t.Fatal(r)
	}
	if got := callAgent(t, f, reader, "GET", "/assets/a.png", nil, 200); string(got) != "new" {
		t.Fatal(string(got))
	}
	writeTestFile(t, filepath.Join(f.docsDir, "a.md"), "# Other\n")
	if _, err := publish.Run(t.Context(), c, opt); !errors.Is(err, files.ErrConflict) {
		t.Fatalf("%v", err)
	}
	opt.Target = "a.md"
	opt.Expect = library.Hash([]byte("# Other\n"))
	run()
	if _, e := c.Raw(t.Context(), "a.md"); e != nil {
		t.Fatal(e)
	}
	data := []byte("# Test\n")
	item := publish.File{Path: "test.md", Data: data, Hash: library.Hash(data)}
	post := func(token string, item publish.File, code int) {
		t.Helper()
		callAgent(t, f, token, "POST", "/api/publish", publish.Batch{RootID: id, Files: []publish.File{item}, Apply: true}, code)
	}
	callAgent(t, f, writer, "POST", "/api/publish", publish.Batch{RootID: "unknown", Files: []publish.File{item}}, 403)
	callAgent(t, f, writer, "POST", "/api/publish", publish.Batch{RootID: id, Files: []publish.File{item, item}}, 400)
	for _, payload := range []string{"---\ntitle: [\n---\n", "# bad\xff"} {
		data := []byte(payload)
		post(writer, publish.File{Path: "broken.md", Data: data, Hash: library.Hash(data)}, 400)
	}
	post(reader, item, 403)
	post(one, item, 403)
	post(writer, item, 200)
	post(writer, item, 200)
	item.Path = "guide.md"
	post(writer, item, 409)
	item.Base = f.document.Hash
	post(one, item, 200)
	doc := []byte("# Guide\n\n![example](pic.png)\n")
	pair := publish.Batch{RootID: id, Apply: true, Files: []publish.File{
		{Path: "guide.md", Base: item.Hash, Hash: library.Hash(doc), Data: doc},
		{Path: "pic.png", Source: "guide.md", Hash: library.Hash(data), Data: data}}}
	callAgent(t, f, one, "POST", "/api/publish", pair, 200)
	callAgent(t, f, one, "POST", "/api/publish", pair, 200)
	pair.Files[1].Path = "asset.txt"
	callAgent(t, f, one, "POST", "/api/publish", pair, 403)
	item.Data = []byte("stale")
	item.Path = "stale.md"
	item.Base = ""
	post(writer, item, 400)
	for _, bad := range []string{"../outside.md", ".env/secret.md", ".hidden.md", "a\\b.md", "./bad.md"} {
		item.Path = bad
		post(writer, item, 400)
	}
	item.Path = "nested/subdir/new.md"
	item.Data = data
	post(writer, item, 403) // the fixture has depth zero
	item.Path = "page.js"
	item.Source = "guide.md"
	post(writer, item, 403)
	item.Path = "a.txt"
	post(writer, item, 400)
	callAgent(t, f, writer, "POST", "/api/publish", map[string]any{"unknown": true}, 400)
	callAgent(t, f, writer, "GET", "/api/publish", nil, 405)
}
