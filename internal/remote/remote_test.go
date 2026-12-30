package remote

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRemote(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("M2H_CONFIG_DIR", dir)
	ctx := t.Context()
	if _, err := Open("missing"); err == nil {
		t.Fatal("missing")
	}
	var legacy bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing bearer")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/docs/api/capabilities":
			if legacy {
				w.WriteHeader(403)
			} else {
				fmt.Fprint(w, `{"version":"1"}`)
			}
		case "/docs/api/config":
			fmt.Fprint(w, `{"authMode":"local"}`)
		case "/docs/api/search":
			fmt.Fprint(w, `{"results":[{"path":"r1/a%.md"}]}`)
		case "/docs/api/recent":
			fmt.Fprint(w, `{"created":[{"title":"A"}]}`)
		case "/docs/api/files":
			fmt.Fprint(w, `{"kind":"workspace","roots":[{"id":"r1","files":[{"path":"a%.md"}]}]}`)
		case "/docs/raw/r1/a%.md":
			w.Header().Set("Content-Type", "text/markdown")
			fmt.Fprint(w, "# A")
		case "/docs/redirect":
			http.Redirect(w, r, "/docs/api/config", 302)
		case "/docs/changed":
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":"document_changed"}`)
		case "/docs/test":
			fmt.Fprint(w, "{}")
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	p := Profile{s.URL + "/docs", "TEST_M2H_TOKEN"}
	if err := Save("remotes.json", Profiles{"wiki": p}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(p.TokenEnv, "")
	if _, err := Open("wiki"); err == nil {
		t.Fatal("empty token")
	}
	t.Setenv(p.TokenEnv, "fixture")
	c, err := Open("wiki")
	if err != nil {
		t.Fatal(err)
	}
	if st, e := c.Status(ctx); e != nil || st["version"] != "1" {
		t.Fatal(st, e)
	}
	legacy = true
	if st, e := c.Status(ctx); e != nil || st["permissions"] != "unknown" {
		t.Fatal(st, e)
	}
	paths, e := c.List(ctx)
	if e != nil || paths[0] != "r1/a%.md" {
		t.Fatal(paths, e)
	}
	h, e := c.Search(ctx, "a")
	if e != nil || h[0].Path != paths[0] {
		t.Fatal(h, e)
	}
	recent, e := c.Recent(ctx, "created")
	if e != nil || recent[0].Title != "A" {
		t.Fatal(recent, e)
	}
	raw, e := c.Raw(ctx, paths[0])
	if e != nil || string(raw) != "# A" || c.Link(paths[0], "x") != p.URL+"/doc/r1/a%25.md#x" {
		t.Fatal(e)
	}
	for path, code := range map[string]string{"/redirect": "http_error", "/missing": "not_found", "/changed": "document_changed"} {
		var f *Failure
		err = c.JSON(ctx, "GET", path, nil, nil)
		if !errors.As(err, &f) || f.FailureCode() != code || f.Error() == "" {
			t.Fatal(err)
		}
	}
	var result map[string]any
	if err = c.JSON(ctx, "POST", "/test", 1, &result); err != nil {
		t.Fatal(err)
	}
	if err = c.JSON(ctx, "GET", "/raw/r1/a%25.md", nil, &result); err == nil {
		t.Fatal("wrong response")
	}
	for _, bad := range []Profile{{"ftp://example.com", ""}, {"https://user@example.com", ""}, {p.URL, "--"}} {
		if Validate(bad) == nil {
			t.Fatal(bad)
		}
	}
	for _, invalid := range []string{"null", `{"bad":{}}`} {
		if err = os.WriteFile(filepath.Join(dir, "remotes.json"), []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = Load(); err == nil {
			t.Fatal(invalid)
		}
	}
}
