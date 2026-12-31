package check

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProposedTree(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "index.md")
	if err := os.WriteFile(name, []byte("[old](old.md)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "old.md"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := Options{Input: root, Depth: 4, Overlay: map[string][]byte{
		"index.md":       []byte("[next](next/)\n\n![pic](pic.png)\n"),
		"next/README.md": []byte("[back](../index.md)\n"),
		"pic.png":        {}, "old.md": nil,
	}}
	r, err := Run(t.Context(), opts)
	if err != nil || r.Files != 2 || r.Errors != 0 {
		t.Fatal(r, err)
	}
	delete(opts.Overlay, "index.md")
	r, err = Run(t.Context(), opts)
	if err != nil || r.Errors != 1 || r.Diagnostics[0].Rule != RuleLocalTargetMissing {
		t.Fatal(r, err)
	}
	opts.Fix = true
	if _, err = Run(t.Context(), opts); err == nil {
		t.Fatal("accepted mutating overlay")
	}
	if b, _ := os.ReadFile(name); string(b) != "[old](old.md)\n" {
		t.Fatal("wrote to input")
	}
}
