package publish

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/remote"
	"github.com/lz-wang/m2h/internal/workspace"
)

func TestPublishClient(t *testing.T) {
	dir := t.TempDir()
	cfg := t.TempDir()
	t.Setenv("M2H_CONFIG_DIR", cfg)
	write := func(p, data string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(dir, p), []byte(data), 0644); e != nil {
			t.Fatal(e)
		}
	}
	write("a.md", "# Guide\n\n![logo](logo.png)\n")
	write("logo.png", "picture")
	write("other.md", "# Other\n")
	store := map[string]string{}
	scenario := ""
	uploads := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/files" {
			if scenario == "offline" {
				w.WriteHeader(503)
				return
			}
			_, _ = w.Write([]byte(`{"kind":"workspace","roots":[{"rootId":"uuid","id":"r1"},{"rootId":"second","id":"r2"}]}`))
			return
		}
		if r.URL.Path != "/api/publish" || r.Method != "POST" {
			t.Errorf("unexpected %s", r.URL)
			return
		}
		var req Batch
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		result := Result{RootID: req.RootID}
		if scenario == "reject" || req.Apply && scenario == "failed" {
			w.WriteHeader(409)
			return
		}
		for _, f := range req.Files {
			ch := Change{Path: f.Path, Hash: f.Hash, Current: store[f.Path], Action: "update"}
			if ch.Hash == ch.Current {
				ch.Action = "unchanged"
				if len(f.Data) > 0 {
					t.Error("resent unchanged file")
				}
			} else if ch.Current != f.Base {
				ch.Action = "conflict"
			}
			if scenario == "mismatch" {
				ch.Path = "other"
			}
			if req.Apply && ch.Action != "unchanged" {
				if workspace.Hash(f.Data) != f.Hash {
					t.Error("bad hash")
				}
				uploads++
				if scenario != "lost" {
					store[f.Path] = f.Hash
				}
			}
			result.Changes = append(result.Changes, ch)
		}
		if scenario == "truncated" {
			result.Changes = nil
		}
		if scenario == "race" {
			write("a.md", "# Concurrent change\n")
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer s.Close()
	if err := remote.Save("remotes.json", remote.Profiles{"test": {URL: s.URL}}); err != nil {
		t.Fatal(err)
	}
	c, e := remote.Open("test")
	if e != nil {
		t.Fatal(e)
	}
	o := Options{Check: check.Options{Input: dir, Depth: 4}, Target: "a.md", DryRun: true}
	run := func(want bool) Result {
		t.Helper()
		r, err := Run(t.Context(), c, o)
		if (err == nil) != want {
			t.Fatalf("case %s: %+v %v", scenario, r, err)
		}
		return r
	}
	run(false)
	o.RootID = "uuid"
	o.Expect = "not a hash"
	run(false)
	o.Expect = ""
	o.Target = "absent.md"
	run(false)
	o.Target = "a.md"
	for _, v := range []string{"offline", "reject", "mismatch", "truncated"} {
		scenario = v
		run(false)
	}
	scenario = ""
	r := run(true)
	if len(r.Changes) != 2 || uploads != 0 || !strings.HasSuffix(r.Changes[1].URL, "/doc/r1/a.md") {
		t.Fatal(r)
	}
	o.DryRun = false
	scenario = "failed"
	run(false)
	scenario = "lost"
	run(false)
	uploads = 0
	scenario = ""
	r = run(true)
	if !r.Verified || uploads != 2 {
		t.Fatal(r)
	}
	run(true)
	if uploads != 2 {
		t.Fatal(uploads)
	}
	store["a.md"] = workspace.Hash([]byte("remote"))
	if _, e := Run(t.Context(), c, o); !errors.Is(e, files.ErrConflict) {
		t.Fatal(e)
	}
	o.Expect = store["a.md"]
	run(true)
	o.Expect = ""
	write("a.md", "# Changed\n")
	scenario = "race"
	run(false)
	scenario = ""
	write("a.md", "# A\n\n[broken](missing.md)\n")
	run(false)
	write("a.md", "# A\n")
	input, _ := files.Resolve(dir)
	name := stateName(input.Path, c.URL, o.RootID)
	if err := os.WriteFile(filepath.Join(cfg, name), []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	run(false)
	o.Check.Input = filepath.Join(dir, "a.md")
	run(false)
	o.Check.Input = dir + "/missing"
	run(false)
}

func TestPublishBoundary(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e := root.Mkdir("nested", 0755); e != nil {
		t.Fatal(e)
	}
	if e := root.WriteFile("nested/sample.md", []byte("abc"), 0644); e != nil {
		t.Fatal(e)
	}
	if b, _, e := Read(root, "nested/sample.md"); e != nil || string(b) != "abc" {
		t.Fatal(e)
	}
	if b, _, e := Read(root, "absent/a.md"); e != nil || b != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"../bad", "nested", "nested/sample.md/notdir", ".gitignore", ".env", "drive:file"} {
		if _, _, e := Read(root, p); e == nil {
			t.Fatal(p)
		}
	}
	if e := os.Symlink("nested", dir+"/alias"); e == nil {
		if _, _, e := Read(root, "alias/sample.md"); e == nil {
			t.Fatal("followed alias")
		}
	}
}
