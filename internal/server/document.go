package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/lz-wang/m2h/internal/assets"
	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	appversion "github.com/lz-wang/m2h/internal/version"
)

// fileSummary is one navigable document in the listing: topology only. The
// listing must never read Markdown content — its cost stays proportional to
// the number of entries, never to the documents' total size — so display
// metadata (title, description) is fetched per file through
// /api/file-metadata instead.
type fileSummary struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// fileMetadataResponse is the on-demand display metadata of one document:
// the per-file complement to the file listing, fetched when the WebUI
// actually shows a sidebar entry instead of reading every Markdown up front.
type fileMetadataResponse struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// rootSummary groups one workspace root's documents. Files carry root-relative
// paths; the id prefixes the addressable (virtual) path in a multi-root
// workspace (see workspace.publicPath). The summary deliberately carries only
// what the WebUI needs to navigate: the server's filesystem layout (absolute
// paths, platform separators) never crosses this boundary, so nothing about
// the serving machine leaks to any listener.
type rootSummary struct {
	// ID is the positional root id URLs are built from ("r0"); RootID is
	// the persistent workspace identity token scopes and document refs
	// are validated against. Both appear in authenticated runs, where the
	// settings UI reads RootID to mint restricted token scopes; the
	// default mode has no persistent identities and omits the field.
	ID     string        `json:"id"`
	RootID string        `json:"rootId,omitempty"`
	Name   string        `json:"name"`
	Files  []fileSummary `json:"files"`
}

type fileListResponse struct {
	Kind    workspaceKind `json:"kind"`
	Roots   []rootSummary `json:"roots"`
	Version string        `json:"version"`
}

type frontMatterEntryResponse struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type frontMatterResponse struct {
	Entries []frontMatterEntryResponse `json:"entries"`
	Created string                     `json:"created,omitempty"`
	Updated string                     `json:"updated,omitempty"`
	Date    string                     `json:"date,omitempty"`
	Tags    []string                   `json:"tags,omitempty"`
}

type tocEntryResponse struct {
	Level int    `json:"level"`
	ID    string `json:"id"`
	Text  string `json:"text"`
}

// documentRefResponse names a document by its persistent identity: the
// root's stored UUID plus the root-relative path. It is the addressing
// annotations and tokens use, stable across input reordering; the
// positional r0/r1 URL shape stays the browser's concern.
type documentRefResponse struct {
	RootID string `json:"rootId"`
	Path   string `json:"path"`
}

type documentResponse struct {
	Editable    bool                 `json:"editable,omitempty"`
	Path        string               `json:"path"`
	Title       string               `json:"title"`
	HTML        string               `json:"html"`
	FrontMatter *frontMatterResponse `json:"frontmatter"`
	TOC         []tocEntryResponse   `json:"toc"`
	// DocumentRef and DocumentHash appear only in authenticated runs —
	// the identity and content version annotations are pinned against.
	// The hash is "sha256:" + hex of the raw Markdown source bytes.
	DocumentRef  *documentRefResponse `json:"documentRef,omitempty"`
	DocumentHash string               `json:"documentHash,omitempty"`
}

// documentHandler serves the unified React WebUI and its JSON API for every
// workspace shape. The workspace decides which Markdown files exist and
// are addressable: one root behaves exactly like the historical single-input
// serving, several roots address documents through virtual root-prefixed
// paths while each root keeps its own access boundary.
type documentHandler struct {
	publication   sync.RWMutex
	needsRecovery atomic.Bool
	logger        io.Writer
	workspace     workspace
	ui            fs.FS
	version       string
	cdn           bool
	basePath      string

	// auth is the authentication layer of an authenticated run; nil keeps
	// the default stateless mode where every route stays public.
	auth         *authStack
	shareRenders shareRenderCache

	discover func(context.Context, rootScope) (files.Discovery, error)
	search   *searchIndex
	recent   recentCache

	// runContext scopes background work that must outlive any single HTTP
	// request — the search index's refreshes. Nil means context.Background();
	// routes fills that in before the handler starts serving.
	runContext context.Context
}

func newDocumentHandler(workspace workspace, logger io.Writer, ui fs.FS) http.Handler {
	return newDocumentHandlerWithConfig(workspace, logger, ui, appversion.Development, false, "")
}

func newDocumentHandlerWithConfig(
	workspace workspace,
	logger io.Writer,
	ui fs.FS,
	buildVersion string,
	cdn bool,
	basePath string,
) http.Handler {
	return newDocumentHandlerWithContext(context.Background(), workspace, logger, ui, buildVersion, cdn, basePath)
}

// newDocumentHandlerWithContext is the full constructor: runContext is the
// server's lifecycle context, so the search index can refresh in the
// background without being cancelled by the HTTP request that triggered the
// refresh, while still stopping when the server shuts down.
func newDocumentHandlerWithContext(
	runContext context.Context,
	workspace workspace,
	logger io.Writer,
	ui fs.FS,
	buildVersion string,
	cdn bool,
	basePath string,
) http.Handler {
	return newDocumentHandlerWithAuth(runContext, workspace, logger, ui, buildVersion, cdn, basePath, nil)
}

// newDocumentHandlerWithAuth additionally attaches the authentication
// layer: authenticated runs route through the session middleware and
// register the auth APIs.
func newDocumentHandlerWithAuth(
	runContext context.Context,
	workspace workspace,
	logger io.Writer,
	ui fs.FS,
	buildVersion string,
	cdn bool,
	basePath string,
	stack *authStack,
) http.Handler {
	handler := &documentHandler{
		workspace:  workspace,
		ui:         ui,
		version:    buildVersion,
		cdn:        cdn,
		basePath:   basePath,
		auth:       stack,
		runContext: runContext,
	}
	return handler.routes(logger)
}

func (handler *documentHandler) routes(logger io.Writer) http.Handler {
	handler.logger = logger
	// Tests assemble documentHandler literals directly; routes is the one
	// constructor every serving path shares, so it fills in the defaults a
	// fresh handler needs — the workspace discovery function and the search
	// index — without touching fields a caller deliberately overrode.
	if handler.discover == nil {
		handler.discover = func(ctx context.Context, scope rootScope) (files.Discovery, error) {
			return scope.discover(ctx)
		}
	}
	if handler.runContext == nil {
		handler.runContext = context.Background()
	}
	if handler.search == nil {
		handler.search = newSearchIndex(handler, logger)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", handler.serveHealth)
	mux.HandleFunc("/api/config", handler.serveConfig)
	if handler.auth != nil {
		mux.HandleFunc("/api/auth/login", handler.serveLogin)
		mux.HandleFunc("/api/auth/logout", handler.serveLogout)
		mux.HandleFunc("/api/auth/me", requireGET(handler.serveAuthMe))
		mux.HandleFunc("/api/publish", handler.servePublish)
		mux.HandleFunc("/api/kb", handler.serveKB)
		mux.HandleFunc("/api/feedback", handler.serveFeedback)
		mux.HandleFunc("/api/feedback/", handler.serveFeedback)
		mux.HandleFunc("/api/annotations", handler.serveAnnotations)
		mux.HandleFunc("/api/annotations/", handler.serveAnnotationItem)
		mux.HandleFunc("/api/tokens", handler.serveTokens)
		mux.HandleFunc("/api/tokens/", handler.serveTokenItem)
		mux.HandleFunc("/api/shares", handler.serveShares)
		mux.HandleFunc(shareManagementPrefix, handler.serveShareItem)
	}
	mux.HandleFunc("/api/refs", requireGET(handler.serveRefs))
	mux.HandleFunc("/api/capabilities", requireGET(handler.serveCapabilities))
	mux.HandleFunc("/api/files", requireGET(handler.serveFiles))
	mux.HandleFunc("/api/recent", requireGET(handler.serveRecent))
	mux.HandleFunc("/api/document", requireGET(handler.serveDocument))
	mux.HandleFunc("/api/file-metadata", requireGET(handler.serveFileMetadata))
	mux.HandleFunc("/api/search", requireGET(handler.serveSearch))
	mux.HandleFunc("/api/", jsonNotFound)
	mux.Handle("/assets/", newAssetHandler(handler.workspace))
	mux.Handle("/runtime/", newRuntimeHandler())
	mux.HandleFunc("/ui/markdown.css", handler.serveMarkdownStyles)
	mux.Handle("/ui/", http.StripPrefix("/ui/", immutableUIAssets(http.FileServer(http.FS(handler.ui)))))
	mux.HandleFunc(markdown.InvalidLocalReferencePath, http.NotFound)
	mux.HandleFunc("/doc/", handler.serveDirectoryIndex)
	mux.HandleFunc("/raw/", handler.serveRawMarkdown)
	mux.HandleFunc("/", handler.serveDirectoryIndex)
	// requestLogger → securityHeaders → (sessions → authenticate) → mux:
	// the log sees the final status, and securityHeaders sits directly above
	// the base-path mount so every response — pages, APIs, assets, runtime,
	// 404s — gets the same hardening baseline while handlers keep the
	// ability to override individual headers. Authentication runs inside
	// mountBasePath, so its path decisions see the internal URL shape.
	chain := http.Handler(mux)
	if handler.auth != nil {
		protected := handler.auth.sessions.LoadAndSave(handler.authenticate(mux))
		chain = http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			// Cover authorization, reads and grant creation with the same lock as
			// lifecycle changes so a path grant cannot escape revocation.
			if request.URL.Path == "/api/publish" || request.URL.Path == "/api/kb" {
				handler.publication.Lock()
				defer handler.publication.Unlock()
			} else {
				handler.publication.RLock()
				defer handler.publication.RUnlock()
			}
			if handler.needsRecovery.Load() {
				writeJSONError(response, 503, "knowledge base requires recovery")
				return
			}
			switch path := request.URL.EscapedPath(); {
			case strings.HasPrefix(path, sharePagePrefix):
				handler.serveSharedPage(response, request)
			case strings.HasPrefix(path, shareDocumentPrefix):
				handler.serveSharedDocument(response, request)
			default:
				protected.ServeHTTP(response, request)
			}
		})
	}
	return requestLogger(securityHeaders(mountBasePath(handler.basePath, chain), handler.cdn), logger, handler.basePath)
}

func (handler *documentHandler) serveFiles(response http.ResponseWriter, request *http.Request) {
	if request.URL.RawQuery != "" {
		writeJSONError(response, http.StatusBadRequest, "query parameters are not supported")
		return
	}
	scopeFilter := handler.tokenScopeFilter(request)
	roots := make([]rootSummary, 0, handler.workspace.rootCount())
	for _, root := range handler.workspace.roots {
		if identity := principalFromRequest(request); identity != nil && identity.Via == principalViaToken {
			scope, ok := handler.scopeOfRequestToken(request)
			if !ok || (scope.Resource.Type != auth.ResourceAllPublished && scope.Resource.RootID != root.identity) {
				continue
			}
		}
		discovered, err := handler.discover(request.Context(), root.scope)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				discovered = files.Discovery{}
			} else {
				if handler.logger != nil {
					_, _ = fmt.Fprintf(handler.logger, "m2h: list documents for %q: %v\n", root.scope.root, err)
				}
				writeJSONError(response, http.StatusInternalServerError, "discover Markdown files")
				return
			}
		}

		summaries := make([]fileSummary, 0, len(discovered.Markdown))
		for _, entry := range discovered.Markdown {
			// Token scopes apply to the listing too: names, titles and
			// directory shapes of out-of-scope documents stay invisible.
			if !scopeFilter(handler.workspace.publicPath(root.id, entry.RelativePath)) {
				continue
			}
			summaries = append(summaries, fileSummary{
				Path: entry.RelativePath,
				Name: path.Base(entry.RelativePath),
			})
		}
		roots = append(roots, rootSummary{
			ID:     root.id,
			RootID: root.identity,
			Name:   root.label,
			Files:  summaries,
		})
	}
	writeJSON(response, http.StatusOK, fileListResponse{
		Kind:    handler.workspace.kind(),
		Roots:   roots,
		Version: handler.version,
	})
}

// singlePathQuery extracts the single "path" query parameter shared by the
// document and file-metadata endpoints, so both keep identical parsing rules:
// exactly one query parameter named path, anything else is a bad request.
func singlePathQuery(request *http.Request) (string, bool) {
	values, exists := request.URL.Query()["path"]
	if !exists || len(values) != 1 || len(request.URL.Query()) != 1 {
		return "", false
	}
	return values[0], true
}

func (handler *documentHandler) serveDocument(response http.ResponseWriter, request *http.Request) {
	value, ok := singlePathQuery(request)
	if !ok {
		writeJSONError(response, http.StatusBadRequest, "exactly one path query parameter is required")
		return
	}
	virtual, err := files.CleanRelativePath(value)
	if err != nil {
		writeJSONError(response, http.StatusBadRequest, "invalid document path")
		return
	}
	root, relative, target, err := handler.resolveVisibleDocument(virtual)
	if err != nil {
		writeJSONError(response, resolveVisibleStatus(err), "document not found")
		return
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		writeJSONError(response, resolveVisibleStatus(err), "document not found")
		return
	}
	if !tokenContentMatches(request, contents) {
		writeJSONError(response, http.StatusConflict, "document_changed")
		return
	}
	handler.renderDocument(response, request, root, relative, contents)
}

// A draft uses the same link base, title rules and Markdown renderer as the stored file.
func (handler *documentHandler) renderDocument(response http.ResponseWriter, request *http.Request, root workspaceRoot, relative string, contents []byte) {
	virtual := handler.workspace.publicPath(root.id, relative)
	body, frontMatter, err := markdown.ParseFrontMatter(contents)
	if err != nil {
		writeJSONError(
			response,
			http.StatusUnprocessableEntity,
			fmt.Sprintf("invalid frontmatter: %v", err),
		)
		return
	}
	rendered, err := markdown.Render(body, markdown.RenderOptions{
		URLMode:           markdown.URLWeb,
		WebBasePath:       handler.basePath,
		DirectoryDocument: handler.directoryDocumentResolver(request.Context(), root),
		RootPath:          handler.workspace.publicRoot(root.id),
		// Rendering resolves relative Markdown links and attachments against
		// the virtual (public) path. RootPath anchors both document-relative
		// and workspace-root-relative destinations inside the current root,
		// routing them through /doc/<root>/<...> or /assets/<root>/<...>
		// without allowing a sibling root to become the resolution base.
		SourcePath: virtual,
	})
	if err != nil {
		writeJSONError(response, http.StatusInternalServerError, "render Markdown document")
		return
	}
	document := documentResponse{
		Path:        handler.workspace.publicPath(root.id, relative),
		Title:       markdown.PreferredTitle(frontMatter, rendered.Title),
		HTML:        rendered.Body,
		FrontMatter: frontMatterResponseFrom(frontMatter),
		TOC:         tocEntriesFrom(rendered.Headings),
	}
	if handler.auth != nil {
		who := principalFromRequest(request)
		_, token := handler.scopeOfRequestToken(request)
		document.Editable = !token && who != nil && !root.scope.isSingleFile() && slices.Contains(handler.auth.writers, who.Username)
		// The annotation layer needs the persistent identity and the
		// exact content version; both are omitted in the default mode.
		digest := sha256.Sum256(contents)
		document.DocumentHash = "sha256:" + hex.EncodeToString(digest[:])
		document.DocumentRef = &documentRefResponse{
			RootID: root.identity,
			Path:   relative,
		}
	}
	writeJSON(response, http.StatusOK, document)
}

// serveFileMetadata answers the display metadata (title, description) of one
// addressable document: GET /api/file-metadata?path=... lets the WebUI fetch
// a single file's sidebar metadata on demand. Resolution goes through
// resolveVisibleDocument — the same boundary as /api/document, so unknown
// roots, hidden paths, traversal and symlink escapes fail identically — and
// an invalid frontmatter block falls back to plain title extraction instead
// of failing the request, exactly like the file listing always treated it.
func (handler *documentHandler) serveFileMetadata(response http.ResponseWriter, request *http.Request) {
	value, ok := singlePathQuery(request)
	if !ok {
		writeJSONError(response, http.StatusBadRequest, "exactly one path query parameter is required")
		return
	}
	virtual, err := files.CleanRelativePath(value)
	if err != nil {
		writeJSONError(response, http.StatusBadRequest, "invalid document path")
		return
	}
	_, relative, target, err := handler.resolveVisibleDocument(virtual)
	if err != nil {
		writeJSONError(response, resolveVisibleStatus(err), "document not found")
		return
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		writeJSONError(response, resolveVisibleStatus(err), "document not found")
		return
	}
	if !tokenContentMatches(request, contents) {
		writeJSONError(response, http.StatusConflict, "document_changed")
		return
	}
	metadata, err := fileDisplayMetadata(contents, relative)
	if err != nil {
		writeJSONError(response, http.StatusInternalServerError, "extract Markdown title")
		return
	}
	writeJSON(response, http.StatusOK, fileMetadataResponse{
		Title:       metadata.Title,
		Description: metadata.Description,
	})
}

// fileDisplayInfo is the file-list entry's display metadata, resolved in one
// frontmatter parse: the title (a valid frontmatter title outranks the first
// H1) and the description tooltip text. An invalid frontmatter block must not
// fail the whole listing — opening that document surfaces the 422, the
// sidebar should still list it — so the invalid block falls back to plain
// first-H1/filename extraction over the full source, with no description.
type fileDisplayInfo struct {
	Title       string
	Description string
}

func fileDisplayMetadata(contents []byte, relativePath string) (fileDisplayInfo, error) {
	body, frontMatter, err := markdown.ParseFrontMatter(contents)
	if err != nil {
		title, titleErr := markdown.Title(contents, relativePath)
		return fileDisplayInfo{Title: title}, titleErr
	}
	fallback, err := markdown.Title(body, relativePath)
	if err != nil {
		return fileDisplayInfo{}, err
	}
	metadata := fileDisplayInfo{
		Title: markdown.PreferredTitle(frontMatter, fallback),
	}
	if frontMatter != nil {
		metadata.Description = frontMatter.Description
	}
	return metadata, nil
}

// resolveVisibleDocument maps an addressable (virtual) document path onto its
// root, root-relative path and absolute file target. It is the one filesystem
// boundary shared by /api/document and /raw/ so both entrances can never drift
// apart: unknown roots, filtered or non-Markdown files, traversal and symlink
// escapes all fail here. A file symlink whose canonical target is hidden is
// refused here too — the publishing policy runs on the requested identity and
// again on the canonical one. Callers keep their own HTTP error shape and
// rendering.
// errIgnoreUnavailable marks a failure inside a root's ignore-rule files
// (.gitignore unreadable or unparsable). Resolution failures carrying it are
// server-side faults and answer 500, while every plain refusal stays 404 —
// the visitor never learns why a document is hidden, only that it is.
var errIgnoreUnavailable = errors.New("ignore rules are unavailable")

func (handler *documentHandler) resolveVisibleDocument(virtual string) (workspaceRoot, string, string, error) {
	root, relative, err := handler.workspace.locate(virtual)
	if err != nil {
		return workspaceRoot{}, "", "", err
	}
	// The alias path is judged first, then the canonical target after
	// filesystem resolution — so a visible symlink cannot hand out an
	// ignored file, and an ignored alias cannot hand out anything at all.
	admitted, err := root.scope.admittedByPolicy(relative)
	if err != nil {
		return workspaceRoot{}, "", "", fmt.Errorf("%w: %v", errIgnoreUnavailable, err)
	}
	if !admitted {
		return workspaceRoot{}, "", "", fmt.Errorf("document %q is not served by its root", virtual)
	}
	resolved, err := resolveRequestFile(root.scope.root, relative)
	if err != nil {
		return workspaceRoot{}, "", "", err
	}
	resolvedAdmitted, err := root.scope.resolvedAdmittedByPolicy(resolved.relative)
	if err != nil {
		return workspaceRoot{}, "", "", fmt.Errorf("%w: %v", errIgnoreUnavailable, err)
	}
	if !resolvedAdmitted {
		return workspaceRoot{}, "", "", fmt.Errorf("document %q resolves to an ignored target", virtual)
	}
	return root, relative, resolved.target, nil
}

// resolveVisibleStatus maps a resolveVisibleDocument error onto an HTTP
// status: ignore-rule failures are server faults (500), everything else —
// including every policy refusal — is a plain miss (404).
func resolveVisibleStatus(err error) int {
	if errors.Is(err, errIgnoreUnavailable) {
		return http.StatusInternalServerError
	}
	return http.StatusNotFound
}

// serveRawMarkdown streams the original Markdown source of one addressable
// document: GET /raw/<virtual-path> is a stable, browser-addressable URL for
// sharing and future integrations (external editors, downloads), not just an
// internal fetch helper. Resolution goes through resolveVisibleDocument, so
// the whole /api/document access boundary applies unchanged.
func (handler *documentHandler) serveRawMarkdown(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		response.Header().Set("Allow", "GET, HEAD")
		http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "query parameters are not supported", http.StatusBadRequest)
		return
	}
	virtual, err := files.CleanRelativePath(strings.TrimPrefix(request.URL.Path, "/raw/"))
	if err != nil {
		http.Error(response, "invalid document path", http.StatusBadRequest)
		return
	}
	_, _, target, err := handler.resolveVisibleDocument(virtual)
	if err != nil {
		http.Error(response, http.StatusText(resolveVisibleStatus(err)), resolveVisibleStatus(err))
		return
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		http.NotFound(response, request)
		return
	}
	if !tokenContentMatches(request, contents) {
		writeJSONError(response, http.StatusConflict, "document_changed")
		return
	}
	response.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	response.Header().Set("Cache-Control", "no-cache")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	if request.Method == http.MethodHead {
		return
	}
	_, _ = response.Write(contents)
}

func (handler *documentHandler) serveDirectoryIndex(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		response.Header().Set("Allow", "GET, HEAD")
		http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if request.URL.Path != "/" && !strings.HasPrefix(request.URL.Path, "/doc/") {
		http.NotFound(response, request)
		return
	}
	index, err := fs.ReadFile(handler.ui, "index.html")
	if err != nil {
		http.Error(response, "read embedded WebUI", http.StatusInternalServerError)
		return
	}

	status := http.StatusOK
	// In authenticated runs, anonymous deep links still receive the shell
	// without probing the document: the HTTP status must not reveal
	// whether a document exists before the visitor logs in.
	if strings.HasPrefix(request.URL.Path, "/doc/") &&
		(handler.auth == nil || principalFromRequest(request) != nil) {
		virtual, err := files.CleanRelativePath(strings.TrimPrefix(request.URL.Path, "/doc/"))
		if err != nil {
			http.NotFound(response, request)
			return
		}
		if _, _, _, err := handler.resolveVisibleDocument(virtual); err != nil {
			status = resolveVisibleStatus(err)
		}
	}
	response.Header().Set("Content-Type", "text/html; charset=utf-8")
	response.Header().Set("Cache-Control", "no-cache")
	response.WriteHeader(status)
	if request.Method == http.MethodGet {
		index = renderIndexHTML(index, handler.basePath, handler.cdn)
		_, _ = response.Write(index)
	}
}

func (handler *documentHandler) serveMarkdownStyles(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		response.Header().Set("Allow", "GET, HEAD")
		http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// The WebUI stylesheet is a single mode-independent resource: light and
	// dark palettes coexist, selected by the html.dark class the client already
	// toggles. The URL never changes, so a theme switch triggers no new request.
	// Reject any query to keep the resource address stable and cache-friendly.
	if request.URL.RawQuery != "" {
		http.Error(response, "query parameters are not supported", http.StatusBadRequest)
		return
	}
	stylesheet := assets.WebStylesheet()
	response.Header().Set("Content-Type", "text/css; charset=utf-8")
	response.Header().Set("Cache-Control", "no-cache")
	if request.Method == http.MethodGet {
		_, _ = io.WriteString(response, stylesheet)
	}
}

func immutableUIAssets(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		next.ServeHTTP(response, request)
	})
}

func jsonNotFound(response http.ResponseWriter, _ *http.Request) {
	writeJSONError(response, http.StatusNotFound, "API route not found")
}

func requireGET(next http.HandlerFunc) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			response.Header().Set("Allow", http.MethodGet)
			writeJSONError(response, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		next(response, request)
	}
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}

func writeJSONError(response http.ResponseWriter, status int, message string) {
	writeJSON(response, status, struct {
		Error string `json:"error"`
	}{Error: message})
}

func tocEntriesFrom(headings []markdown.Heading) []tocEntryResponse {
	entries := make([]tocEntryResponse, 0, len(headings))
	for _, heading := range headings {
		entries = append(entries, tocEntryResponse{
			Level: heading.Level,
			ID:    heading.ID,
			Text:  heading.Text,
		})
	}
	return entries
}

func frontMatterResponseFrom(frontMatter *markdown.FrontMatter) *frontMatterResponse {
	if frontMatter == nil {
		return nil
	}
	entries := make([]frontMatterEntryResponse, 0, len(frontMatter.Entries))
	for _, entry := range frontMatter.Entries {
		entries = append(entries, frontMatterEntryResponse{
			Key:   entry.Key,
			Value: entry.Value,
		})
	}
	return &frontMatterResponse{
		Entries: entries,
		Created: frontMatter.CreatedDate,
		Updated: frontMatter.UpdatedDate,
		Date:    frontMatter.Date,
		Tags:    frontMatter.Tags,
	}
}

// resolveRequestFile maps a decoded root-relative request path onto the exact
// resolvedRequestFile pairs the absolute file the workspace would serve with
// its canonical target path relative to the root. The two diverge exactly
// when the request named a file symlink: the requested identity keeps the
// alias path, the canonical identity names what is actually read. Publishing
// policy is applied to both, while this resolution itself understands none.
type resolvedRequestFile struct {
	target   string
	relative string
}

// resolveRequestFile applies the shared filesystem boundary: exact-case
// components, no symlink directories, canonical resolution inside the root
// and a regular-file requirement.
func resolveRequestFile(root, relative string) (resolvedRequestFile, error) {
	if err := files.RequireExactPath(root, relative); err != nil {
		return resolvedRequestFile{}, err
	}
	target, err := files.CanonicalPath(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return resolvedRequestFile{}, err
	}
	if !files.IsWithin(root, target) {
		return resolvedRequestFile{}, fmt.Errorf("resolved path escapes root")
	}
	canonicalRelative, err := filepath.Rel(root, target)
	if err != nil {
		return resolvedRequestFile{}, fmt.Errorf("make %q relative to %q: %w", target, root, err)
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return resolvedRequestFile{}, fmt.Errorf("path is not a regular file")
	}
	return resolvedRequestFile{
		target:   target,
		relative: files.NormalizeRelativePath(canonicalRelative),
	}, nil
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
}

func (writer *statusResponseWriter) WriteHeader(status int) {
	if writer.status != 0 {
		return
	}
	writer.status = status
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *statusResponseWriter) Write(body []byte) (int, error) {
	if writer.status == 0 {
		writer.WriteHeader(http.StatusOK)
	}
	return writer.ResponseWriter.Write(body)
}

type flushingStatusResponseWriter struct {
	*statusResponseWriter
	flusher http.Flusher
}

func (writer *flushingStatusResponseWriter) Flush() {
	if writer.status == 0 {
		writer.WriteHeader(http.StatusOK)
	}
	writer.flusher.Flush()
}

func requestLogger(next http.Handler, logger io.Writer, basePath string) http.Handler {
	if logger == nil {
		logger = io.Discard
	}
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		started := time.Now()
		writer := &statusResponseWriter{ResponseWriter: response}
		var wrapped http.ResponseWriter = writer
		if flusher, ok := response.(http.Flusher); ok {
			wrapped = &flushingStatusResponseWriter{statusResponseWriter: writer, flusher: flusher}
		}
		next.ServeHTTP(wrapped, request)
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		_, _ = fmt.Fprintf(logger, "%s | %s [%s] %s [%d] %.1fms\n",
			started.Format("2006-01-02 15:04:05"),
			sanitizeLogValue(clientIP(request.RemoteAddr)),
			sanitizeLogValue(request.Method),
			sanitizeLogValue(requestLogURI(request.URL, basePath)),
			status,
			float64(time.Since(started).Microseconds())/1000,
		)
	})
}

func clientIP(remoteAddress string) string {
	host, _, err := net.SplitHostPort(remoteAddress)
	if err == nil {
		return host
	}
	return remoteAddress
}

func sanitizeLogValue(value string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, value)
}
