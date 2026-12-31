package kb

import (
	"strings"
	"testing"
)

func TestContract(t *testing.T) {
	hash := "sha256:" + strings.Repeat("a", 64)
	for _, c := range []Input{{Action: "create", Path: "a.md", Content: new(string)}, {Action: "move", Path: "a.md", To: "b.md", Expect: hash}, {Action: "restore", Trash: "a"}, {Action: "update", Path: "a.md", Expect: hash, Content: new(string)}, {Action: "delete", Path: "a.md", Expect: hash}} {
		if err := (Request{Action: "apply", Changes: []Input{c}}).Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []Input{{}, {Action: "create", Path: "a.md", Expect: hash}, {Action: "delete", Path: "a.md"}, {Action: "delete", Path: "../a.md"}, {Action: "move", Path: "a.md", Expect: hash}, {Action: "restore", Trash: "x", Path: "a.md"}, {Action: "invalid", Path: "a.md", Expect: hash}} {
		if err := (Request{Action: "apply", Changes: []Input{c}}).Validate(); err == nil {
			t.Fatal(c)
		}
	}
	for _, q := range []Request{{Action: "revision"}, {Action: "apply"}, {Action: "log", Path: "../a"}, {Action: "rules", DryRun: true}, {Action: "check", Plan: "bad"}, {}} {
		if q.Validate() == nil {
			t.Fatal(q)
		}
	}
	for _, s := range []string{"{} {}", "{", "\xff"} {
		if Decode([]byte(s), new(Request)) == nil {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"check", "log", "rules", "trash", "inspect", "revision"} {
		var q Request
		if err := Decode([]byte(`{"action":"`+s+`","path":"a.md","revision":"v1"}`), &q); err != nil || q.Validate() != nil {
			t.Fatal(s, err)
		}
	}
}

func TestRewrite(t *testing.T) {
	data := "---\ntitle: example\n---\n# test\n\n[a](a.md?q=1#x) [b](/a.md) [c](https://e/a.md)\n\n![logo](pic.png)\n\n[doc][r]\n\n[r]: a.md \"title\"\n\n<a href=\"a.md\">A</a>\n\n`[a](a.md)`\n"
	got, err := Rewrite([]byte(data), "source.md", "nested/source.md", map[string]string{"a.md": "new file.md"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[a](../new%20file.md?q=1#x)", "[b](/new%20file.md)", "[c](https://e/a.md)", "![logo](../pic.png)", "[r]: ../new%20file.md", "<a href=\"../new%20file.md\">", "`[a](a.md)`"} {
		if !strings.Contains(string(got), want) {
			t.Error(want, string(got))
		}
	}
	b, e := Rewrite([]byte("[D](dir/)\n"), "x.md", "x.md", map[string]string{"dir/index.md": "new.md"}, map[string]string{"dir": "dir/index.md"})
	if e != nil || string(b) != "[D](new.md)\n" {
		t.Fatal(e, string(b))
	}
	if _, e = Rewrite([]byte("[D](\na.md)\n"), "x.md", "x.md", map[string]string{"a.md": "new.md"}, nil); e == nil {
		t.Error("unsafe multiline rewrite")
	}
	if _, e = Rewrite([]byte("---\nx: [\n---\n"), "x.md", "x.md", nil, nil); e == nil {
		t.Error("invalid frontmatter")
	}
}

func TestFileOperationBoundaries(t *testing.T) {
	bad := int64(-1)
	for _, q := range []Request{
		{Action: "purge", Revision: "x", Path: "a.md", DryRun: true}, {Action: "purge", KeepBytes: &bad, DryRun: true},
		{Action: "purge", OlderThan: "-1h", DryRun: true}, {Action: "purge", OlderThan: "1h"}, {Action: "purge", OlderThan: "1h", Revision: "x", DryRun: true},
		{Action: "purge", DryRun: true}, {Action: "check", TrashOnly: true}, {Action: "log", Unused: true}, {Action: "download", Path: "a.js"},
	} {
		if q.Validate() == nil {
			t.Error(q)
		}
	}
	for _, c := range []Input{
		{Action: "upload", Asset: true, Path: "a.png", Content: new(string)},
		{Action: "upload", Asset: true, Path: "a.png"},
		{Action: "delete", Asset: true, Path: "a.png"},
		{Action: "delete", Recursive: true, Path: "a", Expect: "x"},
		{Action: "move", Recursive: true, Path: "a", To: "a/b"},
		{Action: "upload", Asset: true, Path: "a.md", Data: new([]byte)},
		{Action: "edit", Mode: "set", Path: "a.md", Target: "x.y"},
		{Action: "delete", Mode: "append", Path: "a.md"},
	} {
		if c.validate() == nil {
			t.Error(c)
		}
	}
}
