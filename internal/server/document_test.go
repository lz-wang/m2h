package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/lz-wang/m2h/internal/assets"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	appversion "github.com/lz-wang/m2h/internal/version"
)

func TestDirectoryFilesAPIUsesSharedDiscoveryAndTopology(t *testing.T) {
	root := directoryFixture(t)
	canonical := canonicalDirectory(t, root)
	options := files.DiscoverOptions{Depth: 2, Pattern: "**/*.md"}
	var logOutput bytes.Buffer
	handler := newDocumentHandler(singleRootWorkspace(rootScope{root: canonical, discovery: options}), &logOutput, directoryTestUI())

	response := performRequest(handler, http.MethodGet, "/api/files")
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/files status = %d, body = %s", response.Code, response.Body.String())
	}
	var payload fileListResponse
	decodeJSON(t, response, &payload)
	if payload.Kind != workspaceDirectory {
		t.Fatalf("directory kind = %q, want %q", payload.Kind, workspaceDirectory)
	}
	if payload.Version != appversion.Development {
		t.Fatalf("directory version = %q, want %q", payload.Version, appversion.Development)
	}

	discovered, err := files.Discover(context.Background(), root+string(os.PathSeparator), options)
	if err != nil {
		t.Fatal(err)
	}
	wantPaths := make([]string, 0, len(discovered.Markdown))
	for _, entry := range discovered.Markdown {
		wantPaths = append(wantPaths, entry.RelativePath)
	}
	if len(payload.Roots) != 1 || payload.Roots[0].ID != "r0" {
		t.Fatalf("roots = %+v, want a single r0 root", payload.Roots)
	}
	files := payload.Roots[0].Files
	gotPaths := make([]string, 0, len(files))
	for _, summary := range files {
		gotPaths = append(gotPaths, summary.Path)
		if summary.Name != filepath.Base(summary.Path) {
			t.Errorf("summary name for %q = %q", summary.Path, summary.Name)
		}
	}
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Fatalf("API paths = %v, shared discovery paths = %v", gotPaths, wantPaths)
	}
	// The listing is topology-only: no display metadata may ride along, so
	// its cost can never scale with the Markdown content it does not read.
	for _, key := range []string{`"title"`, `"description"`} {
		if strings.Contains(response.Body.String(), key) {
			t.Fatalf("listing response carries %s: %s", key, response.Body.String())
		}
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} \| 192\.0\.2\.1 \[GET\] /api/files \[200\] \d+\.\dms\n$`).MatchString(logOutput.String()) {
		t.Fatalf("request log = %q", logOutput.String())
	}
}

func TestDirectoryFilesAPIStaysMetadataFreeForBrokenFrontmatter(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	canonical := canonicalDirectory(t, root)
	writeTestFile(t, filepath.Join(root, "valid.md"),
		"---\ntitle: With\ndescription: 一句话介绍\n---\n# With\n")
	writeTestFile(t, filepath.Join(root, "invalid.md"),
		"---\ntitle: [unclosed\n---\n# Invalid\n")
	options := files.DiscoverOptions{Depth: 2, Pattern: "**/*.md"}
	handler := newDocumentHandler(singleRootWorkspace(rootScope{root: canonical, discovery: options}), nil, directoryTestUI())

	response := performRequest(handler, http.MethodGet, "/api/files")
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/files status = %d, body = %s", response.Code, response.Body.String())
	}

	// An invalid frontmatter block must not fail the listing: every document
	// stays navigable, and the raw response still carries no metadata keys —
	// opening the document is where the 422 surfaces.
	var payload fileListResponse
	decodeJSON(t, response, &payload)
	if !containsSummary(payload.Roots[0].Files, "invalid.md") {
		t.Fatalf("invalid.md missing from listing: %s", response.Body.String())
	}
	if !containsSummary(payload.Roots[0].Files, "valid.md") {
		t.Fatalf("valid.md missing from listing: %s", response.Body.String())
	}
	for _, key := range []string{`"title"`, `"description"`} {
		if strings.Contains(response.Body.String(), key) {
			t.Fatalf("listing response carries %s: %s", key, response.Body.String())
		}
	}
}

func TestDirectoryFilesAPIDepthGlobRefresh(t *testing.T) {
	root := directoryFixture(t)
	canonical := canonicalDirectory(t, root)
	handlerState := &documentHandler{
		workspace: singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 1, Pattern: "**/*.md"}}),
		discover: func(ctx context.Context, scope rootScope) (files.Discovery, error) {
			return scope.discover(ctx)
		},
	}
	requests := 0
	handlerState.discover = func(ctx context.Context, scope rootScope) (files.Discovery, error) {
		requests++
		return scope.discover(ctx)
	}
	handler := handlerState.routes(nil)

	first := performRequest(handler, http.MethodGet, "/api/files")
	var initial fileListResponse
	decodeJSON(t, first, &initial)
	if requests != 1 {
		t.Fatalf("first tree refresh scanned %d times", requests)
	}
	if containsSummary(initial.Roots[0].Files, "deep/topic/details.md") {
		t.Fatal("depth 1 response contains a depth 2 document")
	}

	writeTestFile(t, filepath.Join(root, "added.md"), "# Added")
	second := performRequest(handler, http.MethodGet, "/api/files")
	var refreshed fileListResponse
	decodeJSON(t, second, &refreshed)
	if requests != 2 {
		t.Fatalf("second tree refresh total scans = %d, want 2", requests)
	}
	if !containsSummary(refreshed.Roots[0].Files, "added.md") {
		t.Fatal("refreshed tree is missing added.md")
	}

	document := performRequest(handler, http.MethodGet, "/api/document?path=added.md")
	if document.Code != http.StatusOK || requests != 2 {
		t.Fatalf("document request status=%d scans=%d, want status 200 without tree scan", document.Code, requests)
	}
}

// The root summary carries exactly the logical document information the WebUI
// navigates with. The server's filesystem layout — absolute paths, platform
// separators, the root's input kind — must never reach the wire for any
// listener, workspace shape, or root kind: the browser has no use for it and
// every listener may be public.
func TestFilesAPIRootSummariesCarryNoServerPaths(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	alpha := filepath.Join(base, "alpha")
	beta := filepath.Join(base, "beta")
	for _, directory := range []string{alpha, beta} {
		if err := os.Mkdir(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(alpha, "README.md"), "# Alpha Readme")
	writeTestFile(t, filepath.Join(beta, "README.md"), "# Beta Readme")

	cases := []struct {
		name   string
		inputs []files.Input
	}{
		{name: "single directory", inputs: []files.Input{resolveTestInput(t, alpha)}},
		{name: "multi-root", inputs: []files.Input{resolveTestInput(t, alpha), resolveTestInput(t, beta)}},
		{name: "single file", inputs: []files.Input{resolveTestInput(t, filepath.Join(beta, "README.md"))}},
		{
			name:   "mixed directory and file",
			inputs: []files.Input{resolveTestInput(t, alpha), resolveTestInput(t, filepath.Join(beta, "README.md"))},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			workspace, err := newWorkspace(test.inputs, files.DiscoverOptions{Depth: 2}, false)
			if err != nil {
				t.Fatalf("newWorkspace() error = %v", err)
			}
			response := performRequest(newDocumentHandler(workspace, nil, directoryTestUI()), http.MethodGet, "/api/files")
			if response.Code != http.StatusOK {
				t.Fatalf("GET /api/files status = %d, body = %s", response.Code, response.Body.String())
			}
			var envelope struct {
				Roots []map[string]json.RawMessage `json:"roots"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			// The top-level envelope carries exactly kind/roots/version: the
			// server no longer picks a "default document" for the browser —
			// which document to open is the reader's decision, expressed by
			// the /doc/... address.
			var keys map[string]json.RawMessage
			if err := json.Unmarshal(response.Body.Bytes(), &keys); err != nil {
				t.Fatal(err)
			}
			if len(keys) != 3 {
				t.Fatalf("envelope keys = %v, want exactly kind/roots/version: %s", mapKeys(keys), response.Body.String())
			}
			for _, key := range []string{"kind", "roots", "version"} {
				if _, exists := keys[key]; !exists {
					t.Fatalf("envelope is missing the %q key: %s", key, response.Body.String())
				}
			}
			if len(envelope.Roots) == 0 {
				t.Fatalf("response carried no roots: %s", response.Body.String())
			}
			for index, root := range envelope.Roots {
				if len(root) != 3 {
					t.Fatalf("root %d keys = %v, want exactly id/name/files: %s", index, mapKeys(root), response.Body.String())
				}
				for _, key := range []string{"id", "name", "files"} {
					if _, exists := root[key]; !exists {
						t.Fatalf("root %d is missing the %q key: %s", index, key, response.Body.String())
					}
				}
			}
			if strings.Contains(response.Body.String(), base) {
				t.Fatalf("response leaks the serving machine's paths: %s", response.Body.String())
			}
		})
	}
}

func mapKeys(root map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(root))
	for key := range root {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestDirectoryFilesAPIEmptyAndFailures(t *testing.T) {
	t.Parallel()

	root := canonicalDirectory(t, t.TempDir())
	handlerState := &documentHandler{
		workspace: singleRootWorkspace(rootScope{root: root, discovery: files.DiscoverOptions{Depth: 2}}),
		discover: func(ctx context.Context, scope rootScope) (files.Discovery, error) {
			return scope.discover(ctx)
		},
	}
	handler := handlerState.routes(nil)
	response := performRequest(handler, http.MethodGet, "/api/files")
	var payload fileListResponse
	decodeJSON(t, response, &payload)
	if len(payload.Roots) != 1 || payload.Roots[0].Files == nil || len(payload.Roots[0].Files) != 0 {
		t.Fatalf("empty payload = %+v", payload)
	}

	response = performRequest(handler, http.MethodGet, "/api/files?unexpected=true")
	assertJSONError(t, response, http.StatusBadRequest)
	response = performRequest(handler, http.MethodPost, "/api/files")
	assertJSONError(t, response, http.StatusMethodNotAllowed)
	if response.Header().Get("Allow") != http.MethodGet {
		t.Errorf("POST /api/files Allow = %q", response.Header().Get("Allow"))
	}

	handlerState.discover = func(context.Context, rootScope) (files.Discovery, error) {
		return files.Discovery{}, errors.New("scan failed")
	}
	response = performRequest(handler, http.MethodGet, "/api/files")
	assertJSONError(t, response, http.StatusInternalServerError)

	handlerState.discover = func(context.Context, rootScope) (files.Discovery, error) {
		return files.Discovery{Markdown: []files.Entry{{AbsolutePath: filepath.Join(root, "missing.md"), RelativePath: "missing.md"}}}, nil
	}
	response = performRequest(handler, http.MethodGet, "/api/files")
	if response.Code != http.StatusOK {
		t.Fatalf("missing discovered file status = %d, want 200", response.Code)
	}

	valid := filepath.Join(root, "valid.md")
	writeTestFile(t, valid, "# Valid")
	handlerState.discover = func(context.Context, rootScope) (files.Discovery, error) {
		return files.Discovery{Markdown: []files.Entry{{AbsolutePath: valid, RelativePath: "../invalid.md"}}}, nil
	}
	// The listing is a pure mapper over discovery output: it reads no Markdown
	// content, so the old per-file title extraction (whose fallback rejected
	// such a path with a 500) is gone. Path validity is discovery's contract —
	// the walk is root-bounded and can never emit one like this.
	response = performRequest(handler, http.MethodGet, "/api/files")
	if response.Code != http.StatusOK {
		t.Fatalf("topology mapping status = %d, want 200", response.Code)
	}
}

func TestDirectoryDocumentAPIReadsLatestContent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := filepath.Join(root, "design", "architecture.md")
	writeTestFile(t, source, "# Architecture\n\n[Guide](../guide.md)\n\nold body\n\n<details>raw HTML</details>")
	writeTestFile(t, filepath.Join(root, "guide.md"), "# Guide")
	canonical := canonicalDirectory(t, root)
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 2}}),
		nil,
		directoryTestUI(),
	)

	response := performRequest(handler, http.MethodGet, "/api/document?path=design%2Farchitecture.md")
	if response.Code != http.StatusOK {
		t.Fatalf("document status = %d, body = %s", response.Code, response.Body.String())
	}
	var document documentResponse
	decodeJSON(t, response, &document)
	if document.Path != "design/architecture.md" || document.Title != "Architecture" {
		t.Fatalf("document metadata = %+v", document)
	}
	for _, want := range []string{"old body", `href="/doc/guide.md"`, "<details>raw HTML</details>"} {
		if !strings.Contains(document.HTML, want) {
			t.Errorf("document HTML does not contain %q: %s", want, document.HTML)
		}
	}
	if strings.Contains(document.HTML, "<!doctype html>") {
		t.Fatal("document API returned a complete page instead of body HTML")
	}

	writeTestFile(t, source, "# Changed title\n\nnew body")
	response = performRequest(handler, http.MethodGet, "/api/document?path=design/architecture.md")
	decodeJSON(t, response, &document)
	if document.Title != "Changed title" || !strings.Contains(document.HTML, "new body") {
		t.Fatalf("updated document = %+v", document)
	}

	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	response = performRequest(handler, http.MethodGet, "/api/document?path=design/architecture.md")
	assertJSONError(t, response, http.StatusNotFound)
}

func TestDirectoryDocumentAPIRejectsUnsafeAndFilteredPaths(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "README.md"), "# Readme")
	writeTestFile(t, filepath.Join(root, "design", "architecture.md"), "# Architecture")
	writeTestFile(t, filepath.Join(root, "deep", "topic", "details.md"), "# Deep")
	writeTestFile(t, filepath.Join(root, "notes.txt"), "text")
	canonical := canonicalDirectory(t, root)
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 1, Pattern: "**/*.md"}}),
		nil,
		directoryTestUI(),
	)

	badQueries := []string{
		"/api/document",
		"/api/document?path=",
		"/api/document?path=README.md&path=design%2Farchitecture.md",
		"/api/document?path=README.md&extra=true",
		"/api/document?path=..%2Fsecret.md",
		"/api/document?path=%252e%252e%252fsecret.md",
		"/api/document?path=%2Fetc%2Fpasswd",
		"/api/document?path=C:%5CWindows%5Csystem.md",
		"/api/document?path=name%00.md",
	}
	for _, target := range badQueries {
		response := performRequest(handler, http.MethodGet, target)
		assertJSONError(t, response, http.StatusBadRequest)
	}

	for _, target := range []string{
		"/api/document?path=readme.md",
		"/api/document?path=missing.md",
		"/api/document?path=notes.txt",
		"/api/document?path=deep%2Ftopic%2Fdetails.md",
	} {
		response := performRequest(handler, http.MethodGet, target)
		assertJSONError(t, response, http.StatusNotFound)
	}

	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "outside.md")
		writeTestFile(t, outside, "# Outside")
		if err := os.Symlink(outside, filepath.Join(root, "escape.md")); err != nil {
			t.Fatal(err)
		}
		response := performRequest(handler, http.MethodGet, "/api/document?path=escape.md")
		assertJSONError(t, response, http.StatusNotFound)

		writeTestFile(t, filepath.Join(root, "real", "inside.md"), "# Inside")
		if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "linked")); err != nil {
			t.Fatal(err)
		}
		response = performRequest(handler, http.MethodGet, "/api/document?path=linked%2Finside.md")
		assertJSONError(t, response, http.StatusNotFound)
	}
}

func TestDirectoryDocumentAPIExposesFrontMatter(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(
		t,
		filepath.Join(root, "design.md"),
		"---\ndate: 2026-07-11\ncreate_at: 2026-07-10T09:30:00+08:00\nupdate_date: 2026-07-12\ntags:\n  - Go\n  - Markdown\nauthor: lzwang\ndraft: false\n---\n# Design\n\nbody text\n",
	)
	writeTestFile(t, filepath.Join(root, "plain.md"), "# Plain\n\nno metadata\n")
	canonical := canonicalDirectory(t, root)
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 2}}),
		nil,
		directoryTestUI(),
	)

	response := performRequest(handler, http.MethodGet, "/api/document?path=design.md")
	if response.Code != http.StatusOK {
		t.Fatalf("document status = %d, body = %s", response.Code, response.Body.String())
	}
	var document documentResponse
	decodeJSON(t, response, &document)
	if document.Title != "Design" {
		t.Fatalf("title = %q", document.Title)
	}
	if document.FrontMatter == nil {
		t.Fatal("frontmatter = nil, want metadata")
	}
	if document.FrontMatter.Created != "2026-07-10" {
		t.Errorf("created = %q", document.FrontMatter.Created)
	}
	if document.FrontMatter.Updated != "2026-07-12" {
		t.Errorf("updated = %q", document.FrontMatter.Updated)
	}
	if document.FrontMatter.Date != "2026-07-11" {
		t.Errorf("date = %q", document.FrontMatter.Date)
	}
	if !reflect.DeepEqual(document.FrontMatter.Tags, []string{"Go", "Markdown"}) {
		t.Errorf("tags = %v", document.FrontMatter.Tags)
	}
	wantKeys := []string{"date", "create_at", "update_date", "tags", "author", "draft"}
	if len(document.FrontMatter.Entries) != len(wantKeys) {
		t.Fatalf("entries = %+v", document.FrontMatter.Entries)
	}
	for i, want := range wantKeys {
		if document.FrontMatter.Entries[i].Key != want {
			t.Errorf("entry %d = %q, want %q", i, document.FrontMatter.Entries[i].Key, want)
		}
	}
	// The normalized alias derivations ride along in the JSON payload.
	for _, fragment := range []string{`"created":"2026-07-10"`, `"updated":"2026-07-12"`} {
		if !strings.Contains(response.Body.String(), fragment) {
			t.Errorf("response missing %s: %s", fragment, response.Body.String())
		}
	}
	for _, fragment := range []string{"---", "date: 2026-07-11", "author: lzwang", "draft: false"} {
		if strings.Contains(document.HTML, fragment) {
			t.Errorf("HTML should not contain frontmatter YAML %q: %s", fragment, document.HTML)
		}
	}
	if !strings.Contains(document.HTML, "body text") {
		t.Errorf("HTML missing body: %s", document.HTML)
	}
	if strings.Contains(response.Body.String(), `"frontmatter":null`) {
		t.Errorf("response should serialize frontmatter metadata: %s", response.Body.String())
	}

	plain := performRequest(handler, http.MethodGet, "/api/document?path=plain.md")
	if plain.Code != http.StatusOK {
		t.Fatalf("plain document status = %d", plain.Code)
	}
	var plainDocument documentResponse
	decodeJSON(t, plain, &plainDocument)
	if plainDocument.FrontMatter != nil {
		t.Fatalf("plain frontmatter = %+v, want nil", plainDocument.FrontMatter)
	}
	if !strings.Contains(plain.Body.String(), `"frontmatter":null`) {
		t.Errorf("plain response should serialize frontmatter:null: %s", plain.Body.String())
	}
}

func TestDocumentAPITitlePrefersFrontMatter(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "both.md"), "---\ntitle: 使用指南\n---\n# Markdown to HTML\n")
	writeTestFile(t, filepath.Join(root, "no-h1.md"), "---\ntitle: 无标题正文\n---\nbody text\n")
	writeTestFile(t, filepath.Join(root, "empty-title.md"), "---\ntitle: \"\"\n---\n# Heading\n")
	writeTestFile(t, filepath.Join(root, "h1-only.md"), "# Heading\n")
	writeTestFile(t, filepath.Join(root, "no-title.md"), "正文没有标题\n")
	writeTestFile(t, filepath.Join(root, "sequence-title.md"), "---\ntitle:\n  - foo\n  - bar\n---\n# Sequence\n")
	writeTestFile(t, filepath.Join(root, "broken.md"), "---\ntags: [\n---\n# Broken\n")
	canonical := canonicalDirectory(t, root)
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 2}}),
		nil,
		directoryTestUI(),
	)

	// The listing keeps its tolerance — every document is listed, the invalid
	// frontmatter one included — while the shared title priority now lives in
	// the on-demand metadata endpoint.
	wantTitles := map[string]string{
		"both.md":           "使用指南",
		"no-h1.md":          "无标题正文",
		"empty-title.md":    "Heading",
		"h1-only.md":        "Heading",
		"no-title.md":       "no-title.md",
		"sequence-title.md": "Sequence",
		"broken.md":         "Broken",
	}
	response := performRequest(handler, http.MethodGet, "/api/files")
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/files status = %d, body = %s", response.Code, response.Body.String())
	}
	var payload fileListResponse
	decodeJSON(t, response, &payload)
	for path := range wantTitles {
		if !containsSummary(payload.Roots[0].Files, path) {
			t.Errorf("files listing missing %q", path)
		}
	}
	for path, want := range wantTitles {
		metadata := performRequest(handler, http.MethodGet, "/api/file-metadata?path="+path)
		if metadata.Code != http.StatusOK {
			t.Fatalf("metadata %q status = %d, body = %s", path, metadata.Code, metadata.Body.String())
		}
		var got fileMetadataResponse
		decodeJSON(t, metadata, &got)
		if got.Title != want {
			t.Errorf("metadata title for %q = %q, want %q", path, got.Title, want)
		}
	}

	// /api/document reports the same priority: the two APIs can never
	// disagree about a document's display title.
	for path, want := range wantTitles {
		if path == "broken.md" {
			continue
		}
		document := performRequest(handler, http.MethodGet, "/api/document?path="+path)
		if document.Code != http.StatusOK {
			t.Fatalf("document %q status = %d, body = %s", path, document.Code, document.Body.String())
		}
		var doc documentResponse
		decodeJSON(t, document, &doc)
		if doc.Title != want {
			t.Errorf("document title for %q = %q, want %q", path, doc.Title, want)
		}
	}

	// The invalid frontmatter boundary is unchanged: opening the document
	// stays a strict 422 even though the listing tolerated it.
	broken := performRequest(handler, http.MethodGet, "/api/document?path=broken.md")
	if broken.Code != http.StatusUnprocessableEntity {
		t.Fatalf("broken document status = %d, want 422", broken.Code)
	}
}

func TestDirectoryDocumentAPIExposesTableOfContents(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(
		t,
		filepath.Join(root, "guide.md"),
		"# Guide\n\n## 安装\n\n## 安装\n\n### Homebrew\n\n#### C++ API\n\nplain paragraph\n",
	)
	writeTestFile(t, filepath.Join(root, "plain.md"), "No headings here.\n")
	canonical := canonicalDirectory(t, root)
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 2}}),
		nil,
		directoryTestUI(),
	)

	response := performRequest(handler, http.MethodGet, "/api/document?path=guide.md")
	if response.Code != http.StatusOK {
		t.Fatalf("document status = %d, body = %s", response.Code, response.Body.String())
	}
	var document documentResponse
	decodeJSON(t, response, &document)
	want := []tocEntryResponse{
		{Level: 1, ID: "guide", Text: "Guide"},
		{Level: 2, ID: "安装", Text: "安装"},
		{Level: 2, ID: "安装-1", Text: "安装"},
		{Level: 3, ID: "homebrew", Text: "Homebrew"},
		{Level: 4, ID: "c-api", Text: "C++ API"},
	}
	if !reflect.DeepEqual(document.TOC, want) {
		t.Fatalf("toc = %+v, want %+v", document.TOC, want)
	}
	// Each toc id must point at a real anchor in the rendered HTML.
	for _, entry := range document.TOC {
		if !strings.Contains(document.HTML, fmt.Sprintf(`id=%q`, entry.ID)) {
			t.Errorf("HTML missing anchor for toc entry %+v", entry)
		}
	}

	plain := performRequest(handler, http.MethodGet, "/api/document?path=plain.md")
	if plain.Code != http.StatusOK {
		t.Fatalf("plain document status = %d", plain.Code)
	}
	var plainDocument documentResponse
	decodeJSON(t, plain, &plainDocument)
	if len(plainDocument.TOC) != 0 {
		t.Fatalf("plain toc = %+v, want empty", plainDocument.TOC)
	}
}

func TestDirectoryDocumentAPIInvalidFrontMatter(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "broken.md"), "---\ntags: [\n---\n# Broken\n")
	writeTestFile(t, filepath.Join(root, "scalar.md"), "---\njust text\n---\n# Scalar\n")
	canonical := canonicalDirectory(t, root)
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 2}}),
		nil,
		directoryTestUI(),
	)

	for _, target := range []string{"broken.md", "scalar.md"} {
		response := performRequest(handler, http.MethodGet, "/api/document?path="+target)
		assertJSONError(t, response, http.StatusUnprocessableEntity)
	}
}

func TestDirectoryAssetsSPAFallbackAndAPINotFound(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "README.md"), "# Readme")
	writeTestFile(t, filepath.Join(root, "data", "site.css"), "body { color: red; }")
	writeTestFile(t, filepath.Join(root, "data", "site.txt"), "body { color: red; }")
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonicalDirectory(t, root), discovery: files.DiscoverOptions{Depth: 2}}),
		nil,
		directoryTestUI(),
	)

	// Stylesheets are active web documents now: the assets route refuses
	// them so nothing inside the published root becomes same-origin CSS.
	css := performRequest(handler, http.MethodGet, "/assets/data/site.css")
	if css.Code != http.StatusNotFound {
		t.Fatalf("stylesheet response = %d, want 404", css.Code)
	}

	asset := performRequest(handler, http.MethodGet, "/assets/data/site.txt")
	if asset.Code != http.StatusOK || asset.Body.String() != "body { color: red; }" {
		t.Fatalf("asset response = %d %q", asset.Code, asset.Body.String())
	}
	if !strings.HasPrefix(asset.Header().Get("Content-Type"), "text/plain") || asset.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("asset headers content-type=%q cache=%q", asset.Header().Get("Content-Type"), asset.Header().Get("Cache-Control"))
	}

	rootPage := performRequest(handler, http.MethodGet, "/")
	deepPage := performRequest(handler, http.MethodGet, "/doc/design/architecture.md?mode=auto")
	if rootPage.Code != http.StatusOK || deepPage.Code != http.StatusNotFound || rootPage.Body.String() != deepPage.Body.String() {
		t.Fatalf("SPA responses root=%d deep=%d", rootPage.Code, deepPage.Code)
	}
	if !strings.Contains(deepPage.Body.String(), `id="root"`) {
		t.Fatal("SPA fallback does not contain the root mount")
	}
	head := performRequest(handler, http.MethodHead, "/doc/design/architecture.md")
	if head.Code != http.StatusNotFound || head.Body.Len() != 0 {
		t.Fatalf("SPA HEAD response = %d %q", head.Code, head.Body.String())
	}
	if response := performRequest(handler, http.MethodPost, "/doc/design/architecture.md"); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("SPA POST status = %d", response.Code)
	}
	if response := performRequest(handler, http.MethodGet, "/unrelated"); response.Code != http.StatusNotFound {
		t.Fatalf("unrelated route status = %d", response.Code)
	}
	invalid := performRequest(handler, http.MethodGet, markdown.InvalidLocalReferencePath+"?target=..%2Fsecret.md")
	if invalid.Code != http.StatusNotFound || strings.Contains(invalid.Body.String(), `id="root"`) {
		t.Fatalf("invalid local reference route = %d %q, want explicit non-SPA 404", invalid.Code, invalid.Body.String())
	}

	apiMissing := performRequest(handler, http.MethodGet, "/api/missing")
	assertJSONError(t, apiMissing, http.StatusNotFound)
	if !strings.HasPrefix(apiMissing.Header().Get("Content-Type"), "application/json") || strings.Contains(apiMissing.Body.String(), "<!doctype") {
		t.Fatalf("API 404 content type=%q body=%q", apiMissing.Header().Get("Content-Type"), apiMissing.Body.String())
	}
}

func TestDirectoryWebUIAssetsAndSharedMarkdownStyles(t *testing.T) {
	t.Parallel()

	root := canonicalDirectory(t, t.TempDir())
	ui := fstest.MapFS{
		"index.html":       &fstest.MapFile{Data: []byte(`<!doctype html><div id="root">production UI</div>`)},
		"assets/index.js":  &fstest.MapFile{Data: []byte(`console.log("m2h")`)},
		"assets/index.css": &fstest.MapFile{Data: []byte(`.app { color: blue; }`)},
	}
	handlerState := &documentHandler{
		workspace: singleRootWorkspace(rootScope{root: root, discovery: files.DiscoverOptions{Depth: 2}}),
		discover: func(ctx context.Context, scope rootScope) (files.Discovery, error) {
			return scope.discover(ctx)
		},
		ui: ui,
	}
	handler := handlerState.routes(nil)

	// The Markdown stylesheet is one stable, query-independent resource: its
	// URL never changes on a theme switch, so toggling light/dark issues no new
	// request. Light and dark palettes coexist, selected by html.dark.
	styles := performRequest(handler, http.MethodGet, "/ui/markdown.css")
	if styles.Code != http.StatusOK {
		t.Fatalf("GET Markdown CSS status = %d", styles.Code)
	}
	if styles.Body.String() != assets.WebStylesheet() {
		t.Errorf("Markdown CSS did not serve the stable WebUI stylesheet")
	}
	if !strings.HasPrefix(styles.Header().Get("Content-Type"), "text/css") || styles.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("Markdown CSS headers content-type=%q cache=%q", styles.Header().Get("Content-Type"), styles.Header().Get("Cache-Control"))
	}

	headStyles := performRequest(handler, http.MethodHead, "/ui/markdown.css")
	if headStyles.Code != http.StatusOK || headStyles.Body.Len() != 0 {
		t.Fatalf("Markdown CSS HEAD response = %d %q", headStyles.Code, headStyles.Body.String())
	}

	// Any query is rejected so the resource address stays stable and cacheable.
	for _, target := range []string{
		"/ui/markdown.css?mode=light",
		"/ui/markdown.css?mode=dark",
		"/ui/markdown.css?mode=auto",
		"/ui/markdown.css?mode=invalid",
		"/ui/markdown.css?extra=1",
	} {
		if response := performRequest(handler, http.MethodGet, target); response.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", target, response.Code)
		}
	}
	if response := performRequest(handler, http.MethodPost, "/ui/markdown.css"); response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("Markdown CSS POST status=%d allow=%q", response.Code, response.Header().Get("Allow"))
	}

	for target, want := range map[string]string{
		"/ui/assets/index.js":  `console.log("m2h")`,
		"/ui/assets/index.css": `.app { color: blue; }`,
	} {
		response := performRequest(handler, http.MethodGet, target)
		if response.Code != http.StatusOK || response.Body.String() != want {
			t.Errorf("GET %s response = %d %q", target, response.Code, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Errorf("GET %s cache = %q", target, response.Header().Get("Cache-Control"))
		}
	}
	if response := performRequest(handler, http.MethodGet, "/ui/assets/missing.js"); response.Code != http.StatusNotFound {
		t.Fatalf("missing WebUI asset status = %d", response.Code)
	}

	rootPage := performRequest(handler, http.MethodGet, "/")
	deepPage := performRequest(handler, http.MethodGet, "/doc/guides/setup.md?mode=dark")
	if rootPage.Code != http.StatusOK || rootPage.Body.String() != deepPage.Body.String() || !strings.Contains(rootPage.Body.String(), "production UI") {
		t.Fatalf("embedded UI root=%d deep=%d body=%q", rootPage.Code, deepPage.Code, rootPage.Body.String())
	}
}

func TestDirectoryRequestLogContainsMetadataNotBody(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "guide.md"), "# Secret title\n\nsensitive-body-text")
	var logOutput bytes.Buffer
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonicalDirectory(t, root), discovery: files.DiscoverOptions{Depth: 2}}),
		&logOutput,
		directoryTestUI(),
	)
	response := performRequest(handler, http.MethodGet, "/api/document?path=guide.md")
	if response.Code != http.StatusOK {
		t.Fatalf("document status = %d", response.Code)
	}
	logged := logOutput.String()
	for _, want := range []string{` | 192.0.2.1 [GET] `, `/api/document?path=guide.md`, `[200]`} {
		if !strings.Contains(logged, want) {
			t.Errorf("request log does not contain %q: %s", want, logged)
		}
	}
	if strings.Contains(logged, "sensitive-body-text") {
		t.Fatalf("request log contains document body: %s", logged)
	}
	if !regexp.MustCompile(` \d+\.\dms\n$`).MatchString(logged) {
		t.Fatalf("request log duration does not have one decimal place: %s", logged)
	}
}

func TestClientIP(t *testing.T) {
	t.Parallel()

	for remoteAddress, want := range map[string]string{
		"192.0.2.1:1234":   "192.0.2.1",
		"[2001:db8::1]:80": "2001:db8::1",
		"local-client":     "local-client",
	} {
		if got := clientIP(remoteAddress); got != want {
			t.Errorf("clientIP(%q) = %q, want %q", remoteAddress, got, want)
		}
	}
}

func TestExactPathResolution(t *testing.T) {
	t.Parallel()

	root := canonicalDirectory(t, t.TempDir())
	writeTestFile(t, filepath.Join(root, "Folder", "Guide.md"), "# Guide")
	if _, err := resolveRequestFile(root, "Folder/Guide.md"); err != nil {
		t.Fatalf("resolveRequestFile() error = %v", err)
	}
	if _, err := resolveRequestFile(root, "folder/Guide.md"); err == nil {
		t.Fatal("resolveRequestFile() accepted a case-mismatched component")
	}
	if _, err := resolveRequestFile(root, "Folder"); err == nil {
		t.Fatal("resolveRequestFile() accepted a directory")
	}
}

// multiRootFixture builds a two-root workspace whose roots deliberately share
// file names: both carry README.md and images/logo.png so routing can prove
// that identical relative paths never cross between roots.
func multiRootFixture(t *testing.T) workspace {
	t.Helper()

	base := t.TempDir()
	alpha := filepath.Join(base, "alpha")
	beta := filepath.Join(base, "beta")
	for _, directory := range []string{alpha, beta} {
		if err := os.MkdirAll(filepath.Join(directory, "images"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(alpha, "README.md"), "# Alpha Readme")
	writeTestFile(t, filepath.Join(alpha, "notes.md"), "# Notes")
	writeTestFile(t, filepath.Join(alpha, "images", "logo.png"), "alpha-logo")
	writeTestFile(t, filepath.Join(beta, "README.md"), "# Beta Readme")
	writeTestFile(t, filepath.Join(beta, "images", "logo.png"), "beta-logo")

	workspace, err := newWorkspace(
		[]files.Input{
			resolveTestInput(t, alpha),
			resolveTestInput(t, beta),
		},
		files.DiscoverOptions{Depth: 4},
		false,
	)
	if err != nil {
		t.Fatalf("newWorkspace() error = %v", err)
	}
	return workspace
}

func TestWorkspaceFilesAPILabelsRootsAndPrefersThePrimaryRoot(t *testing.T) {
	t.Parallel()

	// The primary root has neither README.md nor index.md while the second
	// root has a README: the primary's first document still wins — the CLI's
	// first input decides where the WebUI opens.
	base := t.TempDir()
	alpha := filepath.Join(base, "alpha")
	beta := filepath.Join(base, "beta")
	for _, directory := range []string{alpha, beta} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(alpha, "zeta.md"), "# Zeta")
	writeTestFile(t, filepath.Join(beta, "README.md"), "# Beta Readme")
	workspace, err := newWorkspace(
		[]files.Input{resolveTestInput(t, alpha), resolveTestInput(t, beta)},
		files.DiscoverOptions{Depth: 4},
		false,
	)
	if err != nil {
		t.Fatalf("newWorkspace() error = %v", err)
	}
	handler := newDocumentHandler(workspace, nil, directoryTestUI())

	response := performRequest(handler, http.MethodGet, "/api/files")
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/files status = %d, body = %s", response.Code, response.Body.String())
	}
	var payload fileListResponse
	decodeJSON(t, response, &payload)
	if payload.Kind != workspaceMultiRootKind {
		t.Fatalf("workspace kind = %q, want %q", payload.Kind, workspaceMultiRootKind)
	}
	if len(payload.Roots) != 2 {
		t.Fatalf("roots = %+v, want two", payload.Roots)
	}
	if payload.Roots[0].ID != "r0" || payload.Roots[0].Name != "alpha" || payload.Roots[1].ID != "r1" || payload.Roots[1].Name != "beta" {
		t.Fatalf("root summaries = %+v", payload.Roots)
	}
	// Files stay root-relative inside their root summary.
	if len(payload.Roots[0].Files) != 1 || payload.Roots[0].Files[0].Path != "zeta.md" {
		t.Fatalf("alpha files = %+v", payload.Roots[0].Files)
	}
}

func TestWorkspaceDocumentAPIRoutesVirtualPathsPerRoot(t *testing.T) {
	t.Parallel()

	workspace := multiRootFixture(t)
	writeTestFile(t, filepath.Join(workspace.roots[0].scope.root, "README.md"), "# Alpha Readme\n\n[Notes](/notes.md)\n![Logo](/images/logo.png)\n[Escape](../r1/README.md)\n")
	writeTestFile(t, filepath.Join(workspace.roots[1].scope.root, "README.md"), "# Beta Readme\n\n[Readme](/README.md)\n![Logo](/images/logo.png)\n")
	handler := newDocumentHandler(workspace, nil, directoryTestUI())

	// Identical relative paths in two roots resolve to their own root's file.
	alpha := performRequest(handler, http.MethodGet, "/api/document?path=r0/README.md")
	if alpha.Code != http.StatusOK {
		t.Fatalf("alpha document status = %d, body = %s", alpha.Code, alpha.Body.String())
	}
	var alphaDocument documentResponse
	decodeJSON(t, alpha, &alphaDocument)
	if alphaDocument.Title != "Alpha Readme" || alphaDocument.Path != "r0/README.md" {
		t.Fatalf("alpha document = %+v", alphaDocument)
	}
	for _, want := range []string{
		`href="/doc/r0/notes.md"`,
		`src="/assets/r0/images/logo.png"`,
		`href="/__m2h_invalid_local_reference__?target=..%2Fr1%2FREADME.md"`,
	} {
		if !strings.Contains(alphaDocument.HTML, want) {
			t.Errorf("alpha document HTML missing %q: %s", want, alphaDocument.HTML)
		}
	}

	beta := performRequest(handler, http.MethodGet, "/api/document?path=r1/README.md")
	if beta.Code != http.StatusOK {
		t.Fatalf("beta document status = %d, body = %s", beta.Code, beta.Body.String())
	}
	var betaDocument documentResponse
	decodeJSON(t, beta, &betaDocument)
	if betaDocument.Title != "Beta Readme" || betaDocument.Path != "r1/README.md" {
		t.Fatalf("beta document = %+v", betaDocument)
	}
	for _, want := range []string{
		`href="/doc/r1/README.md"`,
		`src="/assets/r1/images/logo.png"`,
	} {
		if !strings.Contains(betaDocument.HTML, want) {
			t.Errorf("beta document HTML missing %q: %s", want, betaDocument.HTML)
		}
	}

	// A multi-root workspace only addresses documents through a known root id.
	for _, target := range []string{
		"/api/document?path=README.md",
		"/api/document?path=r2/README.md",
		"/api/document?path=alpha/README.md",
		"/api/document?path=r0",
		"/api/document?path=r0%2Fmissing.md",
	} {
		response := performRequest(handler, http.MethodGet, target)
		if response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, response.Code)
		}
	}

	// Cross-root traversal is rejected by the shared path validation (400),
	// never resolved against another root.
	if response := performRequest(handler, http.MethodGet, "/api/document?path=r0%2F..%2Fr1%2FREADME.md"); response.Code != http.StatusBadRequest {
		t.Fatalf("cross-root traversal status = %d, want 400", response.Code)
	}
}

func TestWorkspaceAssetHandlerRoutesPerRoot(t *testing.T) {
	t.Parallel()

	workspace := multiRootFixture(t)
	handler := newDocumentHandler(workspace, nil, directoryTestUI())

	// Same-named attachments never cross roots.
	alpha := performRequest(handler, http.MethodGet, "/assets/r0/images/logo.png")
	if alpha.Code != http.StatusOK || alpha.Body.String() != "alpha-logo" {
		t.Fatalf("alpha asset = %d %q", alpha.Code, alpha.Body.String())
	}
	beta := performRequest(handler, http.MethodGet, "/assets/r1/images/logo.png")
	if beta.Code != http.StatusOK || beta.Body.String() != "beta-logo" {
		t.Fatalf("beta asset = %d %q", beta.Code, beta.Body.String())
	}

	for _, target := range []string{
		// Multi-root assets require the root prefix.
		"/assets/images/logo.png",
		// Unknown root ids and cross-root traversal resolve nowhere. (The
		// traversal case is sent pre-encoded: the mux answers an unencoded
		// ".." with a redirect before the handler ever sees it.)
		"/assets/r2/images/logo.png",
		"/assets/r0/%2e%2e/r1/images/logo.png",
		// Markdown is never served as an attachment.
		"/assets/r0/README.md",
		"/assets/r0/notes.md",
		"/assets/r0/missing.png",
	} {
		response := performRequest(handler, http.MethodGet, target)
		if response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, response.Code)
		}
	}
}

func TestWorkspaceDocumentRendersVirtualLinkRouting(t *testing.T) {
	t.Parallel()

	// Both roots carry same-named link targets; the rendered links must name
	// their own root, and a link climbing past the virtual root stays a
	// dead relative href instead of crossing into the other root.
	base := t.TempDir()
	alpha := filepath.Join(base, "alpha")
	beta := filepath.Join(base, "beta")
	for _, directory := range []string{alpha, beta} {
		if err := os.MkdirAll(filepath.Join(directory, "deep", "images"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(directory, "README.md"), "# Readme")
		writeTestFile(t, filepath.Join(directory, "images", "logo.png"), "logo")
		writeTestFile(t, filepath.Join(directory, "deep", "guide.md"),
			"# Guide\n\n[Home](../README.md)\n\n![Logo](../images/logo.png)\n\n[Short escape](../../README.md)\n\n[Long escape](../../../README.md)\n")
	}
	workspace, err := newWorkspace(
		[]files.Input{
			resolveTestInput(t, alpha),
			resolveTestInput(t, beta),
		},
		files.DiscoverOptions{Depth: 4},
		false,
	)
	if err != nil {
		t.Fatalf("newWorkspace() error = %v", err)
	}
	handler := newDocumentHandler(workspace, nil, directoryTestUI())

	response := performRequest(handler, http.MethodGet, "/api/document?path=r1/deep/guide.md")
	if response.Code != http.StatusOK {
		t.Fatalf("document status = %d, body = %s", response.Code, response.Body.String())
	}
	var document documentResponse
	decodeJSON(t, response, &document)

	// Same-root relative links and images resolve under the document's own
	// root prefix.
	for _, want := range []string{
		`href="/doc/r1/README.md"`,
		`src="/assets/r1/images/logo.png"`,
	} {
		if !strings.Contains(document.HTML, want) {
			t.Errorf("document HTML missing %q: %s", want, document.HTML)
		}
	}
	// A local link rejected by the logical resolver must never be handed back
	// to the browser as a relative href: from /doc/r1/deep/guide.md the browser
	// could otherwise normalize it into a valid route for a sibling root.
	for _, want := range []string{
		`href="/__m2h_invalid_local_reference__?target=..%2F..%2FREADME.md"`,
		`href="/__m2h_invalid_local_reference__?target=..%2F..%2F..%2FREADME.md"`,
	} {
		if !strings.Contains(document.HTML, want) {
			t.Errorf("rejected local link missing invalid route %q: %s", want, document.HTML)
		}
	}
	if strings.Contains(document.HTML, "/doc/r0/") || strings.Contains(document.HTML, "/assets/r0/") {
		t.Errorf("document leaks the other root's prefix: %s", document.HTML)
	}

	// The rewritten addresses really serve their own root's bytes.
	logo := performRequest(handler, http.MethodGet, "/assets/r1/images/logo.png")
	if logo.Code != http.StatusOK || logo.Body.String() != "logo" {
		t.Fatalf("linked asset = %d %q", logo.Code, logo.Body.String())
	}
	home := performRequest(handler, http.MethodGet, "/api/document?path=r1/README.md")
	if home.Code != http.StatusOK {
		t.Fatalf("linked document status = %d", home.Code)
	}
}

func TestRawMarkdownServesOriginalBytesAndHeaders(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	source := "---\ntitle: Raw\n---\n# Raw\n\nbody with `code`\n"
	writeTestFile(t, filepath.Join(root, "README.md"), source)
	writeTestFile(t, filepath.Join(root, "guide.md"), "# Guide")
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonicalDirectory(t, root), discovery: files.DiscoverOptions{Depth: 2}}),
		nil,
		directoryTestUI(),
	)

	// The raw route serves the untouched source file, frontmatter included.
	response := performRequest(handler, http.MethodGet, "/raw/README.md")
	if response.Code != http.StatusOK {
		t.Fatalf("GET /raw/README.md status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Body.String() != source {
		t.Fatalf("raw body = %q, want the untouched original source", response.Body.String())
	}
	for header, want := range map[string]string{
		"Content-Type":           "text/markdown; charset=utf-8",
		"Cache-Control":          "no-cache",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := response.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}

	// Latest on-disk bytes, not a snapshot from startup.
	updated := "# Changed\n"
	writeTestFile(t, filepath.Join(root, "guide.md"), updated)
	refreshed := performRequest(handler, http.MethodGet, "/raw/guide.md")
	if refreshed.Code != http.StatusOK || refreshed.Body.String() != updated {
		t.Fatalf("refreshed raw = %d %q, want %q", refreshed.Code, refreshed.Body.String(), updated)
	}

	head := performRequest(handler, http.MethodHead, "/raw/README.md")
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD /raw/README.md = %d %q, want empty body", head.Code, head.Body.String())
	}
	if head.Header().Get("Content-Type") != "text/markdown; charset=utf-8" {
		t.Fatalf("HEAD content-type = %q", head.Header().Get("Content-Type"))
	}

	post := performRequest(handler, http.MethodPost, "/raw/README.md")
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /raw/README.md = %d allow=%q, want 405 with Allow", post.Code, post.Header().Get("Allow"))
	}
	if response := performRequest(handler, http.MethodGet, "/raw/README.md?extra=1"); response.Code != http.StatusBadRequest {
		t.Fatalf("GET /raw/README.md?extra=1 status = %d, want 400", response.Code)
	}
}

func TestRawMarkdownRejectsUnsafeAndFilteredPaths(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "README.md"), "# Readme")
	writeTestFile(t, filepath.Join(root, "design", "architecture.md"), "# Architecture")
	writeTestFile(t, filepath.Join(root, "deep", "topic", "details.md"), "# Deep")
	writeTestFile(t, filepath.Join(root, "notes.txt"), "text")
	canonical := canonicalDirectory(t, root)
	handler := newDocumentHandler(
		singleRootWorkspace(rootScope{root: canonical, discovery: files.DiscoverOptions{Depth: 1, Pattern: "**/*.md"}}),
		nil,
		directoryTestUI(),
	)

	// Malformed addressable paths are refused exactly like /api/document.
	// Traversal is sent pre-encoded: an unencoded ".." is canonicalized away
	// by the router (a redirect) before the handler ever sees it.
	for _, target := range []string{
		"/raw/",
		"/raw/..%2Fsecret.md",
		"/raw/%2e%2e%2fsecret.md",
		"/raw/%252e%252e%252fsecret.md",
		"/raw/%2Fetc%2Fpasswd",
		"/raw/C:%5CWindows%5Csystem.md",
		"/raw/name%00.md",
	} {
		if response := performRequest(handler, http.MethodGet, target); response.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", target, response.Code)
		}
	}

	// Well-formed addresses to invisible documents resolve nowhere: missing
	// files, non-Markdown files, case mismatches and depth-filtered trees.
	for _, target := range []string{
		"/raw/missing.md",
		"/raw/notes.txt",
		"/raw/readme.md",
		"/raw/deep%2Ftopic%2Fdetails.md",
	} {
		if response := performRequest(handler, http.MethodGet, target); response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, response.Code)
		}
	}

	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "outside.md")
		writeTestFile(t, outside, "# Outside")
		if err := os.Symlink(outside, filepath.Join(root, "escape.md")); err != nil {
			t.Fatal(err)
		}
		if response := performRequest(handler, http.MethodGet, "/raw/escape.md"); response.Code != http.StatusNotFound {
			t.Fatalf("symlink escape status = %d, want 404", response.Code)
		}
	}
}

func TestRawMarkdownServesSingleFileRoot(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	writeTestFile(t, filepath.Join(base, "solo.md"), "# Solo\n\nonly document\n")
	writeTestFile(t, filepath.Join(base, "sibling.md"), "# Sibling")
	singleFile, err := newWorkspace(
		[]files.Input{resolveTestInput(t, filepath.Join(base, "solo.md"))},
		files.DiscoverOptions{Depth: 2},
		false,
	)
	if err != nil {
		t.Fatalf("newWorkspace() error = %v", err)
	}
	handler := newDocumentHandler(singleFile, nil, directoryTestUI())

	response := performRequest(handler, http.MethodGet, "/raw/solo.md")
	if response.Code != http.StatusOK || response.Body.String() != "# Solo\n\nonly document\n" {
		t.Fatalf("single-file raw = %d %q", response.Code, response.Body.String())
	}
	// The scope admits only the named file; siblings stay unreachable.
	if response := performRequest(handler, http.MethodGet, "/raw/sibling.md"); response.Code != http.StatusNotFound {
		t.Fatalf("sibling status = %d, want 404", response.Code)
	}
}

func TestRawMarkdownMultiRootNeverCrossesRoots(t *testing.T) {
	t.Parallel()

	workspace := multiRootFixture(t)
	handler := newDocumentHandler(workspace, nil, directoryTestUI())

	// Identical relative paths in two roots serve their own root's bytes.
	alpha := performRequest(handler, http.MethodGet, "/raw/r0/README.md")
	if alpha.Code != http.StatusOK || alpha.Body.String() != "# Alpha Readme" {
		t.Fatalf("alpha raw = %d %q", alpha.Code, alpha.Body.String())
	}
	beta := performRequest(handler, http.MethodGet, "/raw/r1/README.md")
	if beta.Code != http.StatusOK || beta.Body.String() != "# Beta Readme" {
		t.Fatalf("beta raw = %d %q", beta.Code, beta.Body.String())
	}

	// A multi-root workspace only serves documents through a known root id.
	for _, target := range []string{
		"/raw/README.md",
		"/raw/r2/README.md",
		"/raw/alpha/README.md",
		"/raw/r0",
		"/raw/r0%2Fmissing.md",
	} {
		if response := performRequest(handler, http.MethodGet, target); response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, response.Code)
		}
	}

	// Cross-root traversal is rejected by the shared path validation (400),
	// never resolved against another root.
	if response := performRequest(handler, http.MethodGet, "/raw/r0%2F..%2Fr1%2FREADME.md"); response.Code != http.StatusBadRequest {
		t.Fatalf("cross-root traversal status = %d, want 400", response.Code)
	}
}

func TestDirectoryServingHidesHiddenPaths(t *testing.T) {
	root := canonicalDirectory(t, t.TempDir())
	writeTestFile(t, filepath.Join(root, "guide.md"), "# Guide")
	writeTestFile(t, filepath.Join(root, ".secret.md"), "# Secret")
	writeTestFile(t, filepath.Join(root, "foo", ".secret.md"), "# Nested secret")

	// The production workspace shape: discovery carries SkipHidden, so the
	// tree, the document API, the rendered page and the raw route all refuse
	// hidden documents through the same admission rule.
	handler := newDocumentHandler(singleRootWorkspace(rootScope{
		root:      root,
		discovery: files.DiscoverOptions{Depth: 4, SkipHidden: true},
	}), nil, directoryTestUI())

	listing := performRequest(handler, http.MethodGet, "/api/files")
	if listing.Code != http.StatusOK {
		t.Fatalf("GET /api/files status = %d", listing.Code)
	}
	var payload fileListResponse
	decodeJSON(t, listing, &payload)
	if got := payload.Roots[0].Files; len(got) != 1 || got[0].Path != "guide.md" {
		t.Fatalf("file tree = %+v, want guide.md only", got)
	}

	if response := performRequest(handler, http.MethodGet, "/api/document?path=guide.md"); response.Code != http.StatusOK {
		t.Fatalf("visible document status = %d, want 200", response.Code)
	}
	for _, target := range []string{
		"/api/document?path=.secret.md",
		"/api/document?path=foo/.secret.md",
	} {
		assertJSONError(t, performRequest(handler, http.MethodGet, target), http.StatusNotFound)
	}
	for _, target := range []string{"/doc/.secret.md", "/doc/foo/.secret.md", "/raw/.secret.md", "/raw/foo/.secret.md"} {
		if response := performRequest(handler, http.MethodGet, target); response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, response.Code)
		}
	}
	if response := performRequest(handler, http.MethodGet, "/doc/guide.md"); response.Code != http.StatusOK {
		t.Fatalf("GET /doc/guide.md status = %d, want 200", response.Code)
	}
}

func TestSingleFileServingKeepsExplicitHiddenInput(t *testing.T) {
	root := canonicalDirectory(t, t.TempDir())
	source := filepath.Join(root, ".private.md")
	writeTestFile(t, source, "# Private")

	handler := newDocumentHandler(singleRootWorkspace(rootScope{root: root, file: ".private.md"}), nil, directoryTestUI())

	if response := performRequest(handler, http.MethodGet, "/api/document?path=.private.md"); response.Code != http.StatusOK {
		t.Fatalf("explicit hidden input status = %d, want 200", response.Code)
	}
	if response := performRequest(handler, http.MethodGet, "/raw/.private.md"); response.Code != http.StatusOK {
		t.Fatalf("raw explicit hidden input status = %d, want 200", response.Code)
	}
}

func TestSymlinkAliasesCannotBypassPublishingPolicy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary on Windows")
	}

	root := canonicalDirectory(t, t.TempDir())
	writeTestFile(t, filepath.Join(root, ".secret.md"), "# Secret")
	writeTestFile(t, filepath.Join(root, "docs", "real.md"), "# Real")
	// Visible aliases whose canonical targets are hidden: the publishing
	// policy must apply to both the requested identity and the canonical
	// target, or a visible symlink becomes a hole in the boundary.
	if err := os.Symlink(filepath.Join(root, ".secret.md"), filepath.Join(root, "public.md")); err != nil {
		t.Fatal(err)
	}
	// A legal alias: visible name, visible target — stays served, with the
	// depth/glob semantics still judged by the alias path.
	if err := os.Symlink(filepath.Join(root, "docs", "real.md"), filepath.Join(root, "alias.md")); err != nil {
		t.Fatal(err)
	}

	handler := newDocumentHandler(singleRootWorkspace(rootScope{
		root:      root,
		discovery: files.DiscoverOptions{Depth: 4, SkipHidden: true},
	}), nil, directoryTestUI())

	// The hidden-target alias is unreachable through every document entrance
	// and never surfaces in the file tree.
	for _, target := range []string{"/doc/public.md", "/raw/public.md", "/api/document?path=public.md"} {
		if response := performRequest(handler, http.MethodGet, target); response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, response.Code)
		}
	}
	listing := performRequest(handler, http.MethodGet, "/api/files")
	var payload fileListResponse
	decodeJSON(t, listing, &payload)
	if containsSummary(payload.Roots[0].Files, "public.md") {
		t.Fatal("hidden-target alias appeared in the file tree")
	}

	// The legal alias keeps working end to end.
	if response := performRequest(handler, http.MethodGet, "/api/document?path=alias.md"); response.Code != http.StatusOK {
		t.Fatalf("visible-target alias status = %d, want 200", response.Code)
	}
	if response := performRequest(handler, http.MethodGet, "/raw/alias.md"); response.Code != http.StatusOK {
		t.Fatalf("raw visible-target alias status = %d, want 200", response.Code)
	}
}

func TestFileMetadataAPIResolvesDisplayMetadata(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	canonical := canonicalDirectory(t, root)
	writeTestFile(t, filepath.Join(root, "frontmatter.md"),
		"---\ntitle: Frontmatter Title\ndescription: 一句话描述\n---\n# H1 Title\n")
	writeTestFile(t, filepath.Join(root, "h1.md"), "# H1 Title\n")
	writeTestFile(t, filepath.Join(root, "bare.md"), "no heading at all\n")
	writeTestFile(t, filepath.Join(root, "invalid.md"),
		"---\ntitle: [unclosed\n---\n# Invalid Fallback\n")
	writeTestFile(t, filepath.Join(root, ".hidden.md"), "# Hidden\n")
	options := files.DiscoverOptions{Depth: 2, Pattern: "**/*.md", SkipHidden: true}
	handler := newDocumentHandler(singleRootWorkspace(rootScope{root: canonical, discovery: options}), nil, directoryTestUI())

	// A valid frontmatter title outranks the first H1 and the description
	// rides along.
	response := performRequest(handler, http.MethodGet, "/api/file-metadata?path=frontmatter.md")
	if response.Code != http.StatusOK {
		t.Fatalf("frontmatter metadata status = %d, body = %s", response.Code, response.Body.String())
	}
	var payload fileMetadataResponse
	decodeJSON(t, response, &payload)
	if payload.Title != "Frontmatter Title" || payload.Description != "一句话描述" {
		t.Fatalf("frontmatter metadata = %+v", payload)
	}

	// Without frontmatter the H1 outranks the filename, and the omitempty
	// description key must not appear in the raw JSON at all.
	response = performRequest(handler, http.MethodGet, "/api/file-metadata?path=h1.md")
	if response.Code != http.StatusOK {
		t.Fatalf("h1 metadata status = %d, body = %s", response.Code, response.Body.String())
	}
	payload = fileMetadataResponse{}
	decodeJSON(t, response, &payload)
	if payload.Title != "H1 Title" || payload.Description != "" {
		t.Fatalf("h1 metadata = %+v", payload)
	}
	if strings.Contains(response.Body.String(), `"description"`) {
		t.Fatalf("description key present without a description: %s", response.Body.String())
	}

	// A file without any heading falls back to its filename.
	response = performRequest(handler, http.MethodGet, "/api/file-metadata?path=bare.md")
	if response.Code != http.StatusOK {
		t.Fatalf("bare metadata status = %d, body = %s", response.Code, response.Body.String())
	}
	payload = fileMetadataResponse{}
	decodeJSON(t, response, &payload)
	if payload.Title != "bare.md" {
		t.Fatalf("bare metadata = %+v", payload)
	}

	// An invalid frontmatter block falls back to plain title extraction —
	// the listing always treated it as non-fatal, so the metadata endpoint
	// must not turn it into an error either.
	response = performRequest(handler, http.MethodGet, "/api/file-metadata?path=invalid.md")
	if response.Code != http.StatusOK {
		t.Fatalf("invalid frontmatter status = %d, body = %s", response.Code, response.Body.String())
	}
	payload = fileMetadataResponse{}
	decodeJSON(t, response, &payload)
	if payload.Title != "Invalid Fallback" || payload.Description != "" {
		t.Fatalf("invalid frontmatter metadata = %+v", payload)
	}

	// Unknown, hidden and non-document paths all answer 404.
	for _, path := range []string{"missing.md", ".hidden.md"} {
		response := performRequest(handler, http.MethodGet, "/api/file-metadata?path="+path)
		if response.Code != http.StatusNotFound {
			t.Errorf("path %q status = %d, want 404", path, response.Code)
		}
	}

	// Malformed requests answer 400: missing path, repeated path, an extra
	// query parameter, and an encoded traversal.
	for _, target := range []string{
		"/api/file-metadata",
		"/api/file-metadata?path=a.md&path=b.md",
		"/api/file-metadata?path=a.md&extra=1",
		"/api/file-metadata?path=..%2Fsecret.md",
	} {
		if response := performRequest(handler, http.MethodGet, target); response.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", target, response.Code)
		}
	}
	if response := performRequest(handler, http.MethodPost, "/api/file-metadata?path=a.md"); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST metadata status = %d, want 405", response.Code)
	}
}

func TestFileMetadataAPIRoutesVirtualPathsPerRoot(t *testing.T) {
	t.Parallel()

	workspace := multiRootFixture(t)
	handler := newDocumentHandler(workspace, nil, directoryTestUI())

	// Identical relative paths in two roots resolve to their own root's file.
	for virtual, want := range map[string]string{
		"r0/README.md": "Alpha Readme",
		"r1/README.md": "Beta Readme",
	} {
		response := performRequest(handler, http.MethodGet, "/api/file-metadata?path="+virtual)
		if response.Code != http.StatusOK {
			t.Fatalf("metadata %q status = %d, body = %s", virtual, response.Code, response.Body.String())
		}
		var payload fileMetadataResponse
		decodeJSON(t, response, &payload)
		if payload.Title != want {
			t.Errorf("metadata %q title = %q, want %q", virtual, payload.Title, want)
		}
	}

	// A path naming no known root never falls into another root's tree.
	if response := performRequest(handler, http.MethodGet, "/api/file-metadata?path=r9/README.md"); response.Code != http.StatusNotFound {
		t.Fatalf("unknown root status = %d, want 404", response.Code)
	}
}

func directoryFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "README.md"), "Overview without H1")
	writeTestFile(t, filepath.Join(root, "index.md"), "# Index")
	writeTestFile(t, filepath.Join(root, "notes.md"), "Notes")
	writeTestFile(t, filepath.Join(root, "design", "architecture.md"), "# Architecture")
	writeTestFile(t, filepath.Join(root, "deep", "topic", "details.md"), "# Deep")
	writeTestFile(t, filepath.Join(root, "asset.txt"), "asset")
	return root
}

func canonicalDirectory(t *testing.T, root string) string {
	t.Helper()
	input, err := files.Resolve(root)
	if err != nil {
		t.Fatal(err)
	}
	return input.Path
}

func performRequest(handler http.Handler, method, target string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, target, nil))
	return response
}

func decodeJSON(t *testing.T, response *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
		t.Fatalf("decode JSON %q: %v", response.Body.String(), err)
	}
}

func assertJSONError(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("response status = %d, want %d; body = %s", response.Code, status, response.Body.String())
	}
	var payload struct {
		Error string `json:"error"`
	}
	decodeJSON(t, response, &payload)
	if payload.Error == "" {
		t.Fatalf("JSON error is empty: %s", response.Body.String())
	}
}

// containsSummary reports whether the listing carries one root-relative path.
func containsSummary(summaries []fileSummary, relative string) bool {
	for _, summary := range summaries {
		if summary.Path == relative {
			return true
		}
	}
	return false
}

// directoryTestUI is the embedded WebUI filesystem used by directory handler tests.
func directoryTestUI() fstest.MapFS {
	return fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte(`<!doctype html><div id="root"></div>`)},
	}
}

func TestWorkspaceSkipsDeniedSubtreesOnly(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	locked := filepath.Join(second, "atlas", "drafts")
	writeTestFile(t, filepath.Join(first, "orbit.md"), "# Zenith")
	writeTestFile(t, filepath.Join(locked, "unlisted.md"), "# Zenith")
	writeTestFile(t, filepath.Join(second, "atlas", "sky", "stars.md"), "# Zenith")
	var logs bytes.Buffer
	options := files.DiscoverOptions{Depth: 4, Log: &logs}
	ws, err := newWorkspace([]files.Input{resolveTestInput(t, first), resolveTestInput(t, second)}, options, true)
	if err != nil {
		t.Fatal(err)
	}
	handler := newDocumentHandler(ws, &logs, directoryTestUI())
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(locked, 0o755); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("process can read restricted directories")
	} else if !os.IsPermission(err) {
		t.Fatal(err)
	}
	if _, err := files.Discover(context.Background(), second, options); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("strict discovery: %v", err)
	}
	response := performRequest(handler, http.MethodGet, "/api/files")
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	var listing fileListResponse
	decodeJSON(t, response, &listing)
	if len(listing.Roots) != 2 || len(listing.Roots[0].Files) != 1 || listing.Roots[0].Files[0].Path != "orbit.md" ||
		len(listing.Roots[1].Files) != 1 || listing.Roots[1].Files[0].Path != "atlas/sky/stars.md" {
		t.Fatalf("roots = %+v", listing.Roots)
	}
	if !strings.Contains(logs.String(), "drafts") {
		t.Fatalf("missing warning: %s", logs.String())
	}
	if results := indexedSearchQuery(t, handler, "zenith").Results; len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	options.SkipUnreadableDirs = true
	if _, err := files.Discover(context.Background(), locked, options); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("restricted root: %v", err)
	}
}

func TestFileListLogsRuleErrorsPrivately(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "map.md"), "# Map")
	if err := os.Mkdir(filepath.Join(root, ".gitignore"), 0o755); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	ws, err := newWorkspace([]files.Input{resolveTestInput(t, root)}, files.DiscoverOptions{Depth: 4, Log: &logs}, true)
	if err != nil {
		t.Fatal(err)
	}
	handler := newDocumentHandler(ws, &logs, directoryTestUI())
	response := performRequest(handler, http.MethodGet, "/api/files")
	assertJSONError(t, response, http.StatusInternalServerError)
	if !strings.Contains(logs.String(), ".gitignore") || strings.Contains(response.Body.String(), ".gitignore") || strings.Contains(response.Body.String(), filepath.Base(root)) {
		t.Fatalf("logs = %s, body = %s", logs.String(), response.Body.String())
	}
}
