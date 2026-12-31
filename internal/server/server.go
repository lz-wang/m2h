// Package server provides the browser document-server HTTP service.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/store"
	appversion "github.com/lz-wang/m2h/internal/version"
)

const (
	DefaultHost = "127.0.0.1"
	DefaultPort = 8793

	shutdownTimeout = 3 * time.Second
	// Slowloris-style protections for a long-running service: header reads
	// and idle keep-alives must not be allowed to hold connections open
	// forever, and request headers stay small.
	readHeaderTimeout = 5 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 1 << 20
)

// Options configures a document server.
type Options struct {
	// Inputs lists one or more files or directories to serve. Each entry
	// keeps its own access boundary; they are never merged into one root.
	Inputs     []string
	BasePath   string
	Host       string
	Port       int
	Mode       markdown.Mode
	Width      markdown.Width
	Browser    bool
	CDN        bool
	TOC        bool
	Pattern    string
	Depth      int
	PatternSet bool
	DepthSet   bool
	TOCSet     bool
	// Gitignore makes every directory root respect the .gitignore files
	// inside it — discovery, document admission, assets and search alike.
	// The zero value keeps the check off for library callers; the CLI flag
	// defaults to true and always passes an explicit value.
	Gitignore bool
	// Hidden admits dot-prefixed paths into the published scope: discovery,
	// document admission, assets and search alike. The zero value keeps the
	// default hidden-path filtering on; the CLI passes the --hidden flag's
	// explicit value. Protected paths (.git, .ssh, .env) stay unpublished
	// whatever this says.
	Hidden  bool
	Log     io.Writer
	UI      fs.FS
	Version string

	// AuthMode selects the optional authentication layer. ModeNone (the
	// zero value) keeps the server stateless: no database, no login, no
	// annotations, no tokens. Any other mode requires AuthConfig, opens the
	// SQLite database under DataDir, and protects every document route.
	Writers, Managers, Purgers []string
	AuthMode                   auth.Mode
	AuthConfig                 *auth.Config
	DataDir                    string
	// PublicURL is the externally reachable origin behind a reverse proxy
	// (M2H_PUBLIC_URL). It decides the session cookie's Secure attribute;
	// m2h never trusts client-sent forwarded headers for it.
	PublicURL string

	OnListening func(string)
}

type dependencies struct {
	listen      func(string, string) (net.Listener, error)
	openBrowser func(string) error
}

// Run validates, starts, and gracefully shuts down one document server.
func Run(ctx context.Context, options Options) error {
	return run(ctx, options, dependencies{
		listen:      net.Listen,
		openBrowser: openBrowser,
	})
}

func run(ctx context.Context, options Options, deps dependencies) error {
	normalized, err := normalizeOptions(options)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("server: %w", err)
	}

	inputs := make([]files.Input, 0, len(normalized.Inputs))
	for _, raw := range normalized.Inputs {
		input, err := files.Resolve(raw)
		if err != nil {
			return err
		}
		if input.Kind == files.KindFile && !files.IsMarkdown(input.Path) {
			return fmt.Errorf("serve %q: expected a Markdown file", input.Path)
		}
		inputs = append(inputs, input)
	}
	// --glob and --depth are directory discovery rules. They apply to every
	// directory root in the workspace and are ignored by single-file roots —
	// a workspace mixing both must not be rejected outright — but with no
	// directory root at all there is nothing for them to mean.
	hasDirectoryRoot := false
	for _, input := range inputs {
		if input.Kind == files.KindDirectory {
			hasDirectoryRoot = true
			break
		}
	}
	if normalized.PatternSet && !hasDirectoryRoot {
		return fmt.Errorf("--glob can only be used when serving a directory")
	}
	if normalized.DepthSet && !hasDirectoryRoot {
		return fmt.Errorf("--depth can only be used when serving a directory")
	}

	logger := normalized.Log
	if logger == nil {
		logger = io.Discard
	}
	runContext, cancel := context.WithCancel(ctx)
	defer cancel()
	// Web publishing hides dot-prefixed paths unless --hidden says otherwise:
	// anything under a dot component of a directory root (.git/, .env,
	// foo/.private/) stays out of the published scope, while protected paths
	// are refused even with the flag. Static analysis (m2h check) derives its
	// own discovery from the same flag, so both commands see one scope.
	workspace, err := newWorkspace(inputs, files.DiscoverOptions{
		Depth:      normalized.Depth,
		Pattern:    normalized.Pattern,
		SkipHidden: !normalized.Hidden,
		Log:        logger,
	}, normalized.Gitignore)
	if err != nil {
		return err
	}
	// Authenticated modes open the SQLite store before listening: a
	// database that cannot open or migrate fails the run outright, and the
	// persistent workspace identities are assigned while the workspace is
	// already resolved. The default mode stays database-free and starts no
	// authentication goroutines.
	var stack *authStack
	var sessionCleanupDone chan struct{}
	if normalized.AuthMode != auth.ModeNone {
		if err := checkDataDirBoundary(normalized.DataDir, workspace); err != nil {
			return err
		}
		dataStore, err := store.Open(normalized.DataDir)
		if err != nil {
			return fmt.Errorf("auth mode %q: %w", normalized.AuthMode, err)
		}
		defer dataStore.Close()
		if err := dataStore.Migrate(runContext); err != nil {
			return fmt.Errorf("auth mode %q: %w", normalized.AuthMode, err)
		}
		if err := workspace.assignIdentities(runContext, dataStore.EnsureDocumentRoot); err != nil {
			return fmt.Errorf("auth mode %q: %w", normalized.AuthMode, err)
		}
		stack, err = buildAuthStack(normalized.AuthConfig, dataStore, normalized.BasePath)
		if err != nil {
			return fmt.Errorf("auth mode %q: %w", normalized.AuthMode, err)
		}
		if err := recoverChanges(runContext, workspace, dataStore); err != nil {
			return fmt.Errorf("recover document changes: %w", err)
		}
		stack.writers = append(normalized.Writers, normalized.Managers...)
		stack.managers = normalized.Managers
		stack.purgers = normalized.Purgers
		stack.dataDir = normalized.DataDir
		if err := stack.pruneShareOwners(runContext); err != nil {
			return err
		}
		sessionCleanupDone = stack.startSessionCleanup(runContext)
	}
	handler := newDocumentHandlerWithAuth(runContext, workspace, logger, options.UI, normalized.Version, normalized.CDN, normalized.BasePath, stack)
	httpServer := newHTTPServer(handler, runContext, logger)
	requestedAddress := net.JoinHostPort(normalized.Host, strconv.Itoa(normalized.Port))
	listener, err := deps.listen("tcp", requestedAddress)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", requestedAddress, err)
	}

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- httpServer.Serve(listener)
	}()

	address := serverOptionsURL(strings.TrimSuffix(serverURL(normalized.Host, listener.Addr()), "/")+normalized.BasePath+"/", normalized.Mode, normalized.Width, normalized.TOC)
	_, _ = fmt.Fprintf(logger, "m2h: serving %s at %s\n", strings.Join(workspace.inputPaths(), ", "), address)
	if normalized.OnListening != nil {
		normalized.OnListening(address)
	}
	if normalized.Browser {
		if err := deps.openBrowser(address); err != nil {
			_, _ = fmt.Fprintf(logger, "m2h: open browser: %v\n", err)
		}
	}

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-serveDone:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("serve documents: %w", err)
		}
	}

	cancel()
	shutdownContext, stopShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer stopShutdown()
	if err := httpServer.Shutdown(shutdownContext); err != nil && runErr == nil {
		runErr = fmt.Errorf("shut down server: %w", err)
	}
	// Let the session-cleanup loop observe the cancellation before the
	// deferred store close takes the database away from it.
	if sessionCleanupDone != nil {
		<-sessionCleanupDone
	}
	return runErr
}

// newHTTPServer assembles the hardened http.Server every run shares. It is
// a separate constructor so the lifetime-relevant settings stay in one
// testable place.
func newHTTPServer(handler http.Handler, runContext context.Context, logger io.Writer) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		// WriteTimeout is intentionally unset: /assets streams large PDFs,
		// videos and archives, and a global write deadline would cut slow
		// downloads off mid-transfer. Public slow clients are the reverse
		// proxy's problem (m2h sits behind loopback), not this server's.
		BaseContext: func(net.Listener) context.Context {
			return runContext
		},
		ErrorLog: log.New(logger, "m2h: http: ", 0),
	}
}

func normalizeOptions(options Options) (Options, error) {
	basePath, err := NormalizeBasePath(options.BasePath)
	if err != nil {
		return Options{}, err
	}
	options.BasePath = basePath
	if len(options.Inputs) == 0 {
		return Options{}, fmt.Errorf("input path is required")
	}
	for _, input := range options.Inputs {
		if strings.TrimSpace(input) == "" {
			return Options{}, fmt.Errorf("input path is required")
		}
	}
	if options.Version == "" {
		options.Version = appversion.Development
	}
	if _, err := appversion.Parse(options.Version); err != nil {
		return Options{}, fmt.Errorf("invalid server version: %w", err)
	}
	if options.Host == "" {
		options.Host = DefaultHost
	}
	if options.Port == 0 {
		options.Port = DefaultPort
	}
	if options.Width == "" {
		options.Width = markdown.WidthStandard
	}
	if !options.TOCSet {
		options.TOC = true
	}
	if options.Port < 1 || options.Port > 65535 {
		return Options{}, fmt.Errorf("invalid port %d: expected 1 through 65535", options.Port)
	}
	switch options.Mode {
	case markdown.ModeLight, markdown.ModeDark, markdown.ModeAuto:
	default:
		return Options{}, fmt.Errorf("invalid mode %q: expected light, dark, or auto", options.Mode)
	}
	switch options.Width {
	case markdown.WidthStandard, markdown.WidthWide, markdown.WidthFull:
	default:
		return Options{}, fmt.Errorf("invalid width %q: expected standard, wide, or full", options.Width)
	}
	if err := files.ValidateDiscoverOptions(files.DiscoverOptions{Depth: options.Depth, Pattern: options.Pattern}); err != nil {
		return Options{}, err
	}
	mode, err := auth.ParseMode(string(options.AuthMode))
	if err != nil {
		return Options{}, fmt.Errorf("invalid auth mode %q: expected none, local, or ldap", options.AuthMode)
	}
	options.AuthMode = mode
	for _, name := range options.Purgers {
		if !slices.Contains(options.Managers, name) {
			return Options{}, fmt.Errorf("--allow-purge requires --allow-manage for the same account")
		}
	}
	if len(options.Writers)+len(options.Managers) > 0 && mode == auth.ModeNone {
		return Options{}, fmt.Errorf("--allow-write requires --auth local or ldap")
	}
	for _, name := range append(options.Writers, options.Managers...) {
		if strings.TrimSpace(name) == "" {
			return Options{}, fmt.Errorf("--allow-write requires a username")
		}
	}
	if options.PublicURL != "" {
		parsed, parseErr := url.Parse(options.PublicURL)
		if parseErr != nil || parsed.Scheme == "" || parsed.Host == "" ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") {
			return Options{}, fmt.Errorf("invalid public URL %q: expected an absolute http(s) URL", options.PublicURL)
		}
	}
	if options.AuthMode != auth.ModeNone {
		if options.AuthConfig == nil {
			return Options{}, fmt.Errorf("auth mode %q requires an auth configuration", options.AuthMode)
		}
		if options.AuthConfig.Mode != options.AuthMode {
			return Options{}, fmt.Errorf("auth configuration mode %q does not match --auth %q",
				options.AuthConfig.Mode, options.AuthMode)
		}
		if strings.TrimSpace(options.DataDir) == "" {
			return Options{}, fmt.Errorf("auth mode %q requires a data directory", options.AuthMode)
		}
	}
	return options, nil
}

func serverURL(host string, address net.Addr) string {
	if host == "0.0.0.0" || host == "::" || host == "" {
		host = DefaultHost
	}
	port := DefaultPort
	if tcpAddress, ok := address.(*net.TCPAddr); ok {
		port = tcpAddress.Port
	} else if _, value, err := net.SplitHostPort(address.String()); err == nil {
		if parsed, parseErr := strconv.Atoi(value); parseErr == nil {
			port = parsed
		}
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/"
}

func serverOptionsURL(address string, mode markdown.Mode, width markdown.Width, toc bool) string {
	parameters := url.Values{}
	if mode != markdown.ModeAuto {
		parameters.Set("mode", string(mode))
	}
	if width != markdown.WidthStandard {
		parameters.Set("width", string(width))
	}
	if !toc {
		parameters.Set("toc", "false")
	}
	if query := parameters.Encode(); query != "" {
		return address + "?" + query
	}
	return address
}
