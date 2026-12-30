package check

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReferenceCanonicalVisibility(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{".gitignore": "memo.*\n", "index.md": "# Links\n\n[document](a.md) [file](b.txt) [alias](c.txt) [one](guide/) [two](guide/)\n", "memo.md": "# Private\n", "memo.txt": "example", "guide/README.md": "# Guide\n"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"a.md": "memo.md", "b.txt": "memo.txt", "c.txt": "index.md"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skip(err)
		}
	}
	for ignore, want := range map[bool]int{true: 3, false: 1} {
		r, err := Run(context.Background(), Options{Input: dir, Depth: 4, Gitignore: ignore})
		if err != nil || r.Errors != want {
			t.Fatalf("ignore %v: %+v %v", ignore, r, err)
		}
	}
}
