package check

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIncremental(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v", b, err)
		}
	}
	git("init", "-q")
	dir = filepath.Join(dir, "docs")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.md", "# A\n\n[ref](b.md#body) ![Logo](img.png)\n")
	write("b.md", "# Body\n")
	write("c.md", "# C\n\n[ref](a.md)\n")
	write("d.md", "# D\n\n[x](missing.md)\n")
	write("img.png", "image")
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	ctx := t.Context()
	var g Graph
	opt := Options{Input: dir, Depth: 4, Gitignore: true, Changed: true, Graph: &g}
	check := func(n, e int) {
		t.Helper()
		r, err := Run(ctx, opt)
		if err != nil || r.Files != n || r.Errors != e {
			t.Fatalf("%+v %v", r, err)
		}
	}
	check(0, 0)
	write("b.md", "# New\n")
	check(3, 1)
	if len(g.Query("b.md", "impact")["affected"].([]string)) != 2 || len(g.Query("", "orphans")["orphans"].([]string)) != 2 || len(g.Query("a.md", "outgoing")["references"].([]Edge)) != 2 {
		t.Fatal(g)
	}
	for _, target := range []string{"img.png", "b.md"} {
		direct := g.Query(target, "impact")["incoming"].([]Edge)
		if len(direct) != 1 || direct[0].From != "a.md" || direct[0].Line != 3 || direct[0].Column < 1 || direct[0].Asset != (target == "img.png") {
			t.Error(target, direct)
		}
	}
	git("mv", "b.md", "new.md")
	opt.Since = "HEAD"
	opt.Changed = false
	check(3, 1)
	write("fresh.md", "# Other\n")
	check(4, 1)
	write(".gitignore", "img.png\n")
	check(5, 3)
	opt.Since = "invalid-revision"
	if _, e := Run(ctx, opt); e == nil {
		t.Fatal("bad ref")
	}
	opt.Input = filepath.Join(dir, "c.md")
	if _, e := Run(ctx, opt); e == nil {
		t.Fatal("file")
	}
}

func TestSafeEdits(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	for i, pair := range [][2]string{{"中文  ", "中文  \n"}, {"a\r\n\r\n \t", "a\r\n"}, {"", "\n"}, {"\r\n\r\n", "\r\n"}, {"a\n \n", "a\n"}} {
		name := filepath.Join(dir, "doc.md")
		if err := os.WriteFile(name, []byte(pair[0]), 0640); err != nil {
			t.Fatal(err)
		}
		opt := Options{Input: name, Fix: true, DryRun: true}
		r, err := Run(ctx, opt)
		if err != nil || len(r.Edits) != 1 || r.Edits[0].Applied {
			t.Fatal(i, r, err)
		}
		old, _ := os.ReadFile(name)
		if string(old) != pair[0] {
			t.Fatal("dry run changed source")
		}
		opt.DryRun = false
		r, err = Run(ctx, opt)
		if err != nil || len(r.Edits) != 1 || !r.Edits[0].Applied || r.Warnings != 0 {
			t.Fatal(r, err)
		}
		if e := applyEdit(dir, document{relative: "doc.md"}, r.Edits[0]); e == nil {
			t.Fatal("stale edit")
		}
		r, err = Run(ctx, opt)
		if err != nil || len(r.Edits) != 0 {
			t.Fatal(i, r, err)
		}
		data, _ := os.ReadFile(name)
		if string(data) != pair[1] {
			t.Fatalf("%q != %q", data, pair[1])
		}
	}
	rules, e := Rules([]string{"all"}, nil, "")
	if e != nil || len(rules) != 32 {
		t.Fatal(rules, e)
	}
	for _, d := range rules {
		if !d.Enabled || strings.TrimSpace(d.Suggestion) == "" || d.Description == "" || d.Example == "" {
			t.Fatal(d)
		}
	}
	if _, err := Rules(nil, nil, "unknown"); err == nil {
		t.Fatal("unknown rule")
	}
}
