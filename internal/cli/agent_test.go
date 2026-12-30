package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMachineCLI(t *testing.T) {
	for _, args := range [][]string{{"--glob", "a.md", "check", "."}, {"--no-gitignore", "check", "."}, {"check", "--format", "json"}, {"export", "--dry-run"}} {
		if _, _, err := runCommand(t, args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "page.md")
	if err := os.WriteFile(p, []byte("# Test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--version", "--format=json"}, {"export", p, "--dry-run", "--format", "json"}} {
		out, _, err := runCommand(t, args...)
		if err != nil || !json.Valid([]byte(out)) {
			t.Fatalf("%v: %s %v", args, out, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "page.html")); !os.IsNotExist(err) {
		t.Fatal("wrote preview")
	}
	var b bytes.Buffer
	if ReportError(&b, []string{"--format=json"}, errors.New("invalid")) != 2 || !json.Valid(b.Bytes()) {
		t.Fatal(b.String())
	}
}
