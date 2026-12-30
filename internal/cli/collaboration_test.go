package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/remote"
)

func TestCollaborationCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("M2H_CONFIG_DIR", dir)
	t.Chdir(dir)
	if err := os.WriteFile("doc.md", []byte("# Test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/files":
			_, _ = w.Write([]byte(`{"kind":"directory","roots":[{"rootId":"uuid","id":"r0"}]}`))
		case "/api/publish":
			var b publish.Batch
			if e := json.NewDecoder(r.Body).Decode(&b); e != nil {
				t.Error(e)
				return
			}
			if b.Apply {
				t.Error("applied dry run")
			}
			_ = json.NewEncoder(w).Encode(publish.Result{RootID: "uuid", Changes: []publish.Change{{Path: "doc.md", Hash: b.Files[0].Hash, Action: "create"}}})
		case "/api/feedback":
			_, _ = w.Write([]byte(`{"annotations":[]}`))
		case "/api/feedback/item":
			if r.Method == "PATCH" {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				_ = json.NewEncoder(w).Encode(body)
				return
			}
			_, _ = w.Write([]byte(`{"status":"open","updatedAt":1}`))
		case "/api/refs":
			_, _ = w.Write([]byte(`{"documents":["doc.md"],"edges":[]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	if err := remote.Save("remotes.json", remote.Profiles{"wiki": {URL: s.URL}}); err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]string{
		"publish --root . --remote wiki --dry-run":                           "create",
		"kb refs --remote wiki --orphans":                                    "doc.md",
		"kb annotations":                                                     "reopen",
		"kb annotations list --remote wiki":                                  "annotations",
		"kb annotations list doc.md --remote wiki --status open":             "annotations",
		"kb annotations resolve item --updated-at 1 --dry-run --remote wiki": "previous",
		"kb annotations resolve item --remote wiki":                          "resolved",
		"kb annotations reopen item --remote wiki":                           "open",
	} {
		out, _, e := runCommand(t, strings.Fields(cmd)...)
		if e != nil || !strings.Contains(out, want) {
			t.Fatal(cmd, out, e)
		}
	}
	for _, cmd := range []string{"publish", "publish --root . --remote wiki ../x", "publish --root . --remote wiki --glob [", "publish --root . --remote wiki missing.md", "publish --root . --remote missing", "kb annotations resolve item --remote wiki --updated-at 2", "kb annotations reopen item --remote wiki --updated-at 0", "kb annotations list", "kb annotations list --remote wiki --status bad", "kb annotations list a.txt --remote wiki", "kb annotations resolve --remote wiki", "kb annotations reopen bad --remote wiki", "kb annotations list --remote other", "kb refs --remote bad x.md"} {
		if _, _, e := runCommand(t, strings.Fields(cmd)...); e == nil {
			t.Fatal(cmd)
		}
	}
	for err, want := range map[error]int{files.ErrConflict: 5, &remote.Failure{Code: "unauthorized"}: 4, &remote.Failure{Code: "unavailable"}: 3, &os.PathError{Err: os.ErrNotExist}: 3} {
		var b bytes.Buffer
		if code := ReportError(&b, []string{"--format", "json"}, err); code != want || !json.Valid(b.Bytes()) {
			t.Fatal(code, b.String())
		}
	}
}
