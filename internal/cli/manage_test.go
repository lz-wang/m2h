package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/lz-wang/m2h/internal/kb"
	"github.com/lz-wang/m2h/internal/remote"
	"github.com/lz-wang/m2h/internal/workspace"
)

func TestManagementCommands(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("M2H_CONFIG_DIR", dir)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var q kb.Request
		if r.Method != "POST" || r.URL.Path != "/api/kb" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Validate() != nil {
			t.Errorf("bad request %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		switch q.Action {
		case "check":
			_, _ = w.Write([]byte(`{"files":1,"diagnostics":[],"warnings":1}`))
		case "download":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []byte("test"), "hash": workspace.Hash([]byte("test"))})
		case "revision", "rules", "current":
			_, _ = w.Write([]byte(`{"content":"text"}`))
		case "apply":
			_ = json.NewEncoder(w).Encode(map[string]any{"verified": !q.DryRun, "dryRun": q.DryRun, "operation": q.Changes})
		default:
			_ = json.NewEncoder(w).Encode(q)
		}
	}))
	defer srv.Close()
	if e := remote.Save("remotes.json", remote.Profiles{"example": {URL: srv.URL}}); e != nil {
		t.Fatal(e)
	}
	for path, s := range map[string]string{"a.md": "# Alpha", "manifest.json": `{"changes":[{"action":"create","path":"x.md","content":"Hi"}]}`, "bad.json": "{}", "raw": "\xff"} {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := workspace.Hash([]byte("test"))
	run := func(s string) (string, error) {
		t.Helper()
		out, _, err := runCommand(t, strings.Fields(s+" --remote example")...)
		return out, err
	}
	for s, want := range map[string]string{
		"kb log a.md --actor alice": "alice", "kb log --id op": "op", "kb list --trash": "trash", "kb rules": "text", "kb rules writing --format json": "content",
		"kb read a.md --revision abc": "text", "kb inspect a.md --related": "inspect",
		"kb write a.md --create --file a.md --dry-run": "# Alpha", "kb write a.md --file a.md --expect " + h: "update", "kb apply manifest.json": "create",
		"kb restore a.md --revision x --expect " + h: "restore", "kb restore --trash id --to b.md": "b.md",
		"kb delete a.md --expect " + h: "delete", "kb move a.md b.md --expect " + h: "move",
		"kb edit a.md --file a.md --replace foo --expect " + h: "replace", "kb edit a.md --set title=test --expect " + h: "title",
		"kb edit a.md --file a.md --section x --expect " + h: "section", "kb edit a.md --file a.md --append --expect " + h: "append",
		"kb diff a.md --from v1 --format json": "diff", "kb diff a.md --from v1 --to v2 --format json": "diff",
		"kb assets upload img.png --file a.md --create": "upload", "kb assets download img.png --output copy.png": "copy.png",
		"kb list --assets --unused": "unused", "kb move old new --recursive --dry-run": "recursive",
		"kb purge --keep-bytes 42 --dry-run": "42", "kb purge --older-than 720h --trash-only --dry-run": "720h",
		"check a.md --format json": "warnings", "check": "Checked",
	} {
		if out, err := run(s); err != nil || !strings.Contains(out, want) {
			t.Error(s, err, out)
		}
	}
	if _, err := run("check --strict"); !IsCheckFailure(err) {
		t.Fatal(err)
	}
	if _, err := run("kb assets download img.png --output copy.png"); err == nil {
		t.Fatal("overwrote existing file")
	}
	before := requests
	for _, s := range []string{"kb diff a.md", "kb diff ../a.md --from id", "kb assets download img.png", "kb assets upload img.png --file a.md", "kb assets upload a.md --create --file missing", "kb edit a.md --append --section x --file a.md", "kb edit a.md --set x", "kb edit a.md --replace= --stdin", "kb purge --keep-bytes -1", "kb purge path", "kb list --assets --trash", "kb rules a b", "kb list --tree --trash", "kb list --trash --recent created", "kb read a.md --revision abc --section abc", "kb read a.md --root-id bad", "kb inspect a.md --related --fields links", "kb apply bad.json", "kb apply raw", "kb apply missing", "kb move a.md", "kb delete", "kb restore", "kb restore a.md --trash id", "kb write a.md --create", "kb write a.md --create --stdin --file a.md", "kb write a.md --create --file raw", "kb write a.md --file a.md", "kb write ../a.md --create --file a.md", "check --since HEAD", "check --glob test", "check --enable invalid", "kb log --id="} {
		if _, err := run(s); err == nil {
			t.Error("accepted", s)
		}
	}
	if requests != before {
		t.Fatal("sent invalid request")
	}
}

func TestManagementRefusesIncompleteResponse(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("M2H_CONFIG_DIR", dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q kb.Request
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("invalid request")
		}
		if q.Action == "revision" && q.Revision == "valid" {
			_, _ = w.Write([]byte(`{"content":"before"}`))
			return
		}
		if q.Path == "fail.md" {
			http.Error(w, "unavailable", 503)
			return
		}
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	if e := remote.Save("remotes.json", remote.Profiles{"x": {URL: srv.URL}}); e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"kb log fail.md --remote x", "kb log --remote nonexistent", "kb log", "check --remote x", "check fail.md --remote x", "kb rules --remote x", "kb diff a.md --from valid --remote x", "kb assets download a.png --output a.png --remote x", "kb delete a.md --expect " + workspace.Hash([]byte("test")) + " --remote x", "kb edit a.md --append=false --file absent --remote x", "kb write a.md --create --file missing --remote x", "kb assets upload a.png --create --file missing --remote x", "kb move a.md b.md --recursive --expect x --remote x"} {
		if _, _, e := runCommand(t, strings.Fields(s)...); e == nil {
			t.Error("accepted", s)
		}
	}
	if _, e := os.Stat("a.png"); !os.IsNotExist(e) {
		t.Fatal("left corrupt attachment")
	}
}
