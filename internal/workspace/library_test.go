package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lz-wang/m2h/internal/files"
)

func TestLocal(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	text := "---\r\ntitle: 安装\r\ncreate_date: 2026-01-01\r\nupdate_date: 2026-02-01\r\n---\r\n# 安装\r\n\r\n## 配置\r\n\r\n### 子节\r\n\r\n:badge[示例]{color=green} ![a](a.png) [next](b.md)\r\n\r\n## 配置\r\n"
	for k, v := range map[string]string{"a.md": text, "b.md": "# B\n", "ignore.md": "# B\n", ".gitignore": "ignore.md\n"} {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Open(dir, files.DiscoverOptions{Depth: 4}, true)
	if err != nil {
		t.Fatal(err)
	}
	if items, e := l.List(ctx); e != nil || len(items) != 2 || l.Link("", "") != "" {
		t.Fatal(items, e)
	}
	for _, invalid := range []string{"ignore.md", "../bad.md", "a.txt", "absent.md"} {
		if _, e := l.Raw(ctx, invalid); e == nil {
			t.Fatal(invalid)
		}
	}
	data, e := l.Raw(ctx, "a.md")
	if e != nil || string(data) != text || !strings.HasPrefix(Hash(data), "sha256:") {
		t.Fatal(e)
	}
	result, e := l.Search(ctx, "示例")
	if e != nil || len(result) != 1 || result[0].Heading.ID != "子节" {
		t.Fatal(result, e)
	}
	for _, k := range []string{"created", "updated"} {
		d, e := l.Recent(ctx, k)
		if e != nil || len(d) == 0 {
			t.Fatal(d, e)
		}
	}
	m, e := Inspect("a.md", data)
	if e != nil || len(m["extensions"].([]string)) != 1 || len(m["assets"].([]any)) != 1 || len(m["links"].([]any)) != 1 {
		t.Fatal(m, e)
	}
	piece, a, b, e := Extract(data, "配置", "")
	if e != nil || a != 8 || b != 13 || !strings.Contains(string(piece), "子节") {
		t.Fatal(string(piece), a, b, e)
	}
	piece, _, _, e = Extract(data, "", "6:6")
	if e != nil || string(piece) != "# 安装\r\n" {
		t.Fatal(string(piece), e)
	}
	for _, v := range []string{"0:1", "3:1", "1:200", "bad"} {
		if _, _, _, err := Extract(data, "", v); err == nil {
			t.Fatal(v)
		}
	}
	if _, _, _, e := Extract(data, "missing", ""); e == nil {
		t.Fatal("unknown section")
	}
	for _, root := range []string{filepath.Join(dir, "a.md"), dir + "/missing"} {
		if _, e := Open(root, files.DiscoverOptions{}, true); e == nil {
			t.Fatal(root)
		}
	}
	if _, e := Open(dir, files.DiscoverOptions{Pattern: "["}, true); e == nil {
		t.Fatal("glob")
	}
}
