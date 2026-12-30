package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKnowledgeCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("M2H_CONFIG_DIR", dir)
	if err := os.Mkdir(filepath.Join(dir, "guide"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "guide", "doc.md"), []byte("# Page\n\n## Intro\n\nexample\n"), 0644); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"sample"}`))
	}))
	defer server.Close()
	ok := func(s, needle string) {
		t.Helper()
		out, _, err := runCommand(t, strings.Fields(strings.ReplaceAll(strings.ReplaceAll(s, "DIR", dir), "URL", server.URL))...)
		if err != nil || !strings.Contains(out, needle) {
			t.Fatalf("%s: %s %v", s, out, err)
		}
	}
	bad := func(s string) {
		t.Helper()
		if _, _, err := runCommand(t, strings.Fields(s)...); err == nil {
			t.Fatal(s)
		}
	}
	ok("kb", "search")
	ok("kb refs guide/doc.md --root DIR --impact", "affected")
	ok("kb refs --root DIR --orphans", "guide/doc.md")
	bad("kb refs --impact --incoming")
	bad("kb refs --orphans page.md")
	bad("kb refs ../x")
	ok("check --list-rules --format json", "defaultEnabled")
	ok("check --explain anchor.missing", "Example")
	ok("check DIR --fix --dry-run", "Checked")
	for _, s := range []string{"check --explain bad", "check --list-rules --strict", "check --list-rules docs", "check --dry-run docs", "check --since= docs"} {
		bad(s)
	}
	ok("kb list --root DIR", "guide/doc.md")
	ok("kb list --root DIR --format json", "files")
	ok("kb list --root DIR --recent created", "Page")
	ok("kb list --root DIR --recent updated --format json", "updated")
	ok("kb list --root DIR --tree", "guide/\n  doc.md")
	ok("kb list --root DIR --tree --format json", "guide/doc.md")
	ok("kb read guide/doc.md --root DIR --section intro", "## Intro")
	ok("kb read guide/doc.md --root DIR --lines 1:1 --format json", "startLine")
	ok("kb inspect guide/doc.md --root DIR --fields headings", "intro")
	ok("kb search example --root DIR", "doc.md#intro")
	ok("kb search example --root DIR --format json", "results")
	ok("remote add wiki URL --dry-run", "true")
	bad("remote status wiki")
	ok("remote add wiki URL", "wiki")
	bad("remote add wiki https://example.com")
	ok("remote list", "wiki")
	ok("remote status wiki", "sample")
	ok("remote remove wiki", "wiki")
	for _, s := range []string{"kb nope", "remote add", "remote add wiki bad", "remote remove wiki", "kb list --remote foo --hidden", "kb list --remote .", "kb read ../x.md", "kb read", "kb read a.md --section h --lines 1:2", "kb list --tree --recent created", "kb search x --limit 0", "kb inspect a.md --fields bad", "kb read a.md --remote foo --root .", "kb read a.md --lines 0:2", "kb list --remote missing"} {
		bad(s)
	}
}
