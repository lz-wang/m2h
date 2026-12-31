package kb

import (
	"strings"
	"testing"
)

func TestEdits(t *testing.T) {
	for _, tc := range []struct{ mode, target, text, old, want string }{
		{"append", "", "2", "1", "12"},
		{"replace", "one", "two", "one!", "two!"},
		{"replace", "x", "y", "xx", ""},
		{"section", "b", "## New\n", "# A\n## B\nx\n## C\n", "# A\n## New\n## C\n"},
		{"section", "b", "bad", "# A\n## B\nx\n## C\n", ""},
		{"section", "none", "bad", "# A\n", ""},
		{"set", "title", "new", "body", "---\ntitle: \"new\"\n---\nbody"},
		{"set", "lang", "中文", "---\r\ntitle: t\r\n---\r\nbody", "---\r\nlang: \"中文\"\r\ntitle: t\r\n---\r\nbody"},
		{"set", "title", "中文", "---\ntitle: was # note\ntags: [a, b]\n---\nbody", "---\ntitle: \"中文\" # note\ntags: [a, b]\n---\nbody"},
		{"set", "title", "x", "---\ntitle: [\n---\n", ""},
		{"set", "title", "x", "---\n{title: x}\n---\n", ""},
		{"set", "title", "x", "---\ntitle: |\n  test\n---\n", ""},
		{"bad", "", "", "", ""},
	} {
		got, e := Edit([]byte(tc.old), Input{Mode: tc.mode, Target: tc.target, Content: &tc.text})
		if tc.want == "" && e == nil || tc.want != "" && (e != nil || string(got) != tc.want) {
			t.Errorf("%+v: %q %v", tc, got, e)
		}
	}
}

func TestDifferences(t *testing.T) {
	for _, pair := range [][3]string{{"A\nB\nC\n", "A\nD\nC\n", "@@ -2,1 +2,1 @@\n-B\n+D\n"}, {"", "x", "@@ -0,0 +1,1 @@\n+x\n\\ No newline"}, {"a\n", "", "-a\n"}} {
		if text := Diff("file.md", "A", "B", []byte(pair[0]), []byte(pair[1])); !strings.Contains(text, pair[2]) {
			t.Fatal(text)
		}
	}
	if Diff("a", "", "", nil, nil) != "" {
		t.Fatal("identical")
	}
}

func TestFileInputs(t *testing.T) {
	for _, c := range []Input{{Path: "a", Asset: true, Action: "delete"}, {Path: "bad.js", Asset: true, Action: "upload", Data: new([]byte)}, {Recursive: true, Path: "a", To: "a/b", Action: "move"}, {Recursive: true, Path: "a", Action: "delete", Expect: "bad"}, {Path: "a", Asset: true, Mode: "set"}, {Path: "a.md", Action: "edit", Mode: "replace"}, {Path: "b.md", Action: "delete", Mode: "append"}} {
		if e := c.validate(); e == nil {
			t.Error("accepted", c)
		}
	}
	for _, c := range []Input{{Path: "a", Asset: true, Action: "upload", Data: new([]byte)}, {Path: "a", Action: "delete", Recursive: true}} {
		if e := c.validate(); e != nil {
			t.Fatal(e)
		}
	}
	for _, q := range []Request{{Action: "purge", OlderThan: "5s", DryRun: true}, {Action: "purge", KeepBytes: new(int64), DryRun: true}, {Action: "download", Path: "image.png"}} {
		if e := q.Validate(); e != nil {
			t.Fatal(e)
		}
	}
	for _, q := range []Request{{Action: "purge", OlderThan: "bad"}, {Action: "purge", Revision: "v"}, {Action: "download", Path: "a.md"}} {
		if e := q.Validate(); e == nil {
			t.Fatal(q)
		}
	}
}
