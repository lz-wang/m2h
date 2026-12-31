package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/lz-wang/m2h/internal/auth"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/markdown"
	"github.com/lz-wang/m2h/internal/store"
)

// Session payload keys. The principal travels inside the signed session
// blob; the middleware re-reads and re-validates it on every request.
const (
	sessionPrincipalID = "principalID"
	sessionUsername    = "username"
	sessionDisplayName = "displayName"
	sessionProvider    = "provider"
)

// Login limiter bounds: ten failures per username inside fifteen minutes
// lock that name out. Keys are usernames alone — behind a reverse proxy
// every client shares the proxy address, so an address-keyed limiter would
// let anyone lock out any username at will.
const (
	loginFailureMax    = 10
	loginFailureWindow = 15 * time.Minute
)

// sessionCleanupInterval paces expired-session removal in authenticated
// runs. The default mode never starts this loop.
const sessionCleanupInterval = time.Hour

const (
	sessionLifetime        = 7 * 24 * time.Hour
	sessionRefreshInterval = 10 * time.Minute
)

// authStack bundles everything an authenticated run adds to the server:
// the authenticator behind the mode, the scs session manager backed by
// SQLite, the login limiter, and the trusted public origin.
type authStack struct {
	writers, managers, purgers []string
	dataDir                    string
	mode                       auth.Mode
	authenticator              auth.Authenticator
	sessions                   *scs.SessionManager
	sessionStore               *auth.SQLiteSessionStore
	limiter                    *auth.LoginLimiter
	loginGate                  *loginGate
	// authorizer re-validates previously issued credentials — sessions
	// and API tokens — against the current configuration on every
	// request, so removing an account retires its outstanding
	// credentials without waiting for expiry.
	authorizer auth.PrincipalAuthorizer
	// dataStore is the run's SQLite store: annotations and tokens
	// persist through it.
	dataStore *store.Store
	// publicOrigin is the configured external origin (M2H_PUBLIC_URL
	// without a path), or "" when unconfigured. When set, it is the only
	// accepted origin for state-changing requests.
	publicOrigin string
}

// buildAuthStack assembles the authentication layer from a validated
// config and the already-migrated store.
func buildAuthStack(config *auth.Config, dataStore *store.Store, basePath string) (*authStack, error) {
	var authenticator auth.Authenticator
	switch config.Mode {
	case auth.ModeLocal:
		built, err := auth.NewLocalAuthenticator(config.LocalUsers)
		if err != nil {
			return nil, fmt.Errorf("local authenticator: %w", err)
		}
		authenticator = built
	case auth.ModeLDAP:
		built, err := auth.NewLDAPAuthenticator(config.LDAP)
		if err != nil {
			return nil, fmt.Errorf("ldap authenticator: %w", err)
		}
		authenticator = built
	default:
		return nil, fmt.Errorf("auth mode %q has no authenticator", config.Mode)
	}

	sessionStore := auth.NewSQLiteSessionStore(dataStore.DB())
	sessions := scs.New()
	sessions.Store = sessionStore
	sessions.Lifetime = sessionLifetime
	sessions.Cookie.Name = auth.SessionCookieName
	sessions.Cookie.HttpOnly = true
	sessions.Cookie.SameSite = http.SameSiteLaxMode
	// The cookie must carry an explicit path: an unset Path makes browsers
	// fall back to the request-directory default ("/api/auth"), which
	// would confine the session cookie to the login endpoint. The base
	// path arrives normalized ("/" collapses to "").
	cookiePath := basePath
	if cookiePath == "" {
		cookiePath = "/"
	}
	sessions.Cookie.Path = cookiePath
	// The Secure flag follows the configured public origin, never a
	// client-supplied forwarded-proto header: m2h itself always speaks
	// plain HTTP, so only the deployment's own declaration is trusted.
	sessions.Cookie.Secure = strings.HasPrefix(config.PublicURL, "https://")

	authorizer, ok := authenticator.(auth.PrincipalAuthorizer)
	if !ok {
		return nil, fmt.Errorf("auth mode %q cannot re-validate persisted credentials", config.Mode)
	}
	stack := &authStack{
		mode:          config.Mode,
		authenticator: authenticator,
		sessions:      sessions,
		sessionStore:  sessionStore,
		limiter:       auth.NewLoginLimiter(loginFailureMax, loginFailureWindow),
		loginGate:     newLoginGate(),
		authorizer:    authorizer,
		dataStore:     dataStore,
	}
	if config.PublicURL != "" {
		stack.publicOrigin = publicOriginOf(config.PublicURL)
	}
	return stack, nil
}

// publicOriginOf reduces a configured public URL to its origin
// (scheme://host[:port]).
func publicOriginOf(publicURL string) string {
	if index := strings.Index(publicURL, "://"); index >= 0 {
		if slash := strings.IndexByte(publicURL[index+3:], '/'); slash >= 0 {
			return publicURL[:index+3+slash]
		}
	}
	return publicURL
}

// startSessionCleanup periodically drops expired sessions until the
// context ends; the returned channel closes after the final pass.
func (stack *authStack) startSessionCleanup(ctx context.Context) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(sessionCleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanupContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_ = stack.sessionStore.CleanupSessions(cleanupContext)
				_ = stack.dataStore.CleanupTokens(cleanupContext, time.Now().Add(-7*24*time.Hour))
				_ = stack.dataStore.CleanupShares(cleanupContext, time.Now())
				cancel()
			}
		}
	}()
	return done
}

// principal is the request-scoped identity the middleware installs.
type principal struct {
	ID          string
	Username    string
	DisplayName string
	Provider    string
	// Via records which credential produced the identity — a browser
	// session or (later) an API token. Write-scoped APIs (annotations)
	// accept sessions only.
	Via string
}

// Credential sources for principal.Via.
const (
	principalViaSession = "session"
	principalViaToken   = "token"
)

type principalContextKey struct{}

// principalFromRequest returns the authenticated identity of a request, or
// nil for anonymous requests.
func principalFromRequest(request *http.Request) *principal {
	value, ok := request.Context().Value(principalContextKey{}).(*principal)
	if !ok {
		return nil
	}
	return value
}

// requestWithPrincipal installs the identity on the request context.
func requestWithPrincipal(request *http.Request, identity *principal) *http.Request {
	return request.WithContext(context.WithValue(request.Context(), principalContextKey{}, identity))
}

// loginRequest is the JSON body of POST /api/auth/login.
type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// principalResponse is the JSON body of /api/auth/me and login success.
type principalResponse struct {
	CanPurge    bool   `json:"canPurge,omitempty"`
	CanManage   bool   `json:"canManage,omitempty"`
	CanWrite    bool   `json:"canWrite,omitempty"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Provider    string `json:"provider"`
}

// serveLogin verifies credentials and establishes a session. Failures are
// uniform — 401 for bad credentials, 429 when the limiter is engaged — and
// the response never reveals which part was wrong.
func (handler *documentHandler) serveLogin(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		response.Header().Set("Allow", http.MethodPost)
		writeJSONError(response, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !handler.sameOrigin(request) {
		writeJSONError(response, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	request.Body = http.MaxBytesReader(response, request.Body, 4<<10)
	var credentials loginRequest
	if err := json.NewDecoder(request.Body).Decode(&credentials); err != nil {
		writeJSONError(response, http.StatusBadRequest, "invalid login request")
		return
	}

	limiterKey := credentials.Username
	stack := handler.auth
	if !stack.limiter.Allowed(limiterKey) {
		writeJSONError(response, http.StatusTooManyRequests, "too many failed attempts")
		return
	}
	if !stack.loginGate.acquire() {
		writeJSONError(response, http.StatusTooManyRequests, "too many login attempts")
		return
	}
	defer stack.loginGate.release()

	identity, err := stack.authenticator.Authenticate(request.Context(), credentials.Username, credentials.Password)
	if err != nil {
		stack.limiter.RecordFailure(limiterKey)
		writeJSONError(response, http.StatusUnauthorized, "invalid credentials")
		return
	}
	stack.limiter.Reset(limiterKey)

	// Renew before writing the identity: the token issued before login
	// (and anything fixed to it) cannot survive as a valid session.
	if err := stack.sessions.RenewToken(request.Context()); err != nil {
		writeJSONError(response, http.StatusInternalServerError, "establish session")
		return
	}
	stack.sessions.Put(request.Context(), sessionPrincipalID, identity.ID)
	stack.sessions.Put(request.Context(), sessionUsername, identity.Username)
	stack.sessions.Put(request.Context(), sessionDisplayName, identity.DisplayName)
	stack.sessions.Put(request.Context(), sessionProvider, identity.Provider)

	writeJSON(response, http.StatusOK, principalResponse{CanPurge: slices.Contains(handler.auth.purgers, identity.Username), CanManage: slices.Contains(handler.auth.managers, identity.Username), CanWrite: slices.Contains(handler.auth.writers, identity.Username),
		Username:    identity.Username,
		DisplayName: identity.DisplayName,
		Provider:    identity.Provider,
	})
}

// serveLogout destroys the current session.
func (handler *documentHandler) serveLogout(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		response.Header().Set("Allow", http.MethodPost)
		writeJSONError(response, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !handler.sameOrigin(request) {
		writeJSONError(response, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	if err := handler.auth.sessions.Destroy(request.Context()); err != nil {
		writeJSONError(response, http.StatusInternalServerError, "destroy session")
		return
	}
	writeJSON(response, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{OK: true})
}

// serveAuthMe answers the caller's own identity; the middleware guarantees
// a principal is present.
func (handler *documentHandler) serveAuthMe(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		response.Header().Set("Allow", http.MethodGet)
		writeJSONError(response, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	identity := principalFromRequest(request)
	if identity == nil {
		writeJSONError(response, http.StatusUnauthorized, "authentication required")
		return
	}
	writeJSON(response, http.StatusOK, principalResponse{CanPurge: slices.Contains(handler.auth.purgers, identity.Username), CanManage: slices.Contains(handler.auth.managers, identity.Username), CanWrite: slices.Contains(handler.auth.writers, identity.Username),
		Username:    identity.Username,
		DisplayName: identity.DisplayName,
		Provider:    identity.Provider,
	})
}

// configResponse is the capability description GET /api/config serves to
// both modes. It carries no user or deployment details.
type configResponse struct {
	AuthMode string `json:"authMode"`
	Features struct {
		Annotations bool `json:"annotations"`
		Tokens      bool `json:"tokens"`
		Shares      bool `json:"shares,omitempty"`
	} `json:"features"`
}

// serveConfig describes which capabilities this deployment exposes. Public
// in every mode: the WebUI needs it before it can even show a login page.
func (handler *documentHandler) serveConfig(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		response.Header().Set("Allow", "GET, HEAD")
		writeJSONError(response, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var config configResponse
	if handler.auth != nil {
		config.AuthMode = string(handler.auth.mode)
		// Annotations and tokens ship with the authenticated reader.
		config.Features.Annotations = true
		config.Features.Tokens = true
		config.Features.Shares = true
	} else {
		config.AuthMode = string(auth.ModeNone)
	}
	writeJSON(response, http.StatusOK, config)
}

// sameOrigin enforces the CSRF baseline for credential-bearing state
// changes: the Origin header (or the Referer's origin when Origin is
// absent, as with some same-origin form posts) must match the request's
// direct origin, or the configured public origin when set. Browsers send
// one of the two on cross-site POSTs; a mismatch is a forged request.
func (handler *documentHandler) sameOrigin(request *http.Request) bool {
	if origin := strings.TrimSpace(request.Header.Get("Origin")); origin != "" {
		return handler.originAllowed(request, origin)
	}
	if referer := strings.TrimSpace(request.Header.Get("Referer")); referer != "" {
		if index := strings.Index(referer, "://"); index >= 0 {
			if slash := strings.IndexByte(referer[index+3:], '/'); slash >= 0 {
				return handler.originAllowed(request, referer[:index+3+slash])
			}
			return handler.originAllowed(request, referer)
		}
		return false
	}
	return false
}

func (handler *documentHandler) originAllowed(request *http.Request, origin string) bool {
	if handler.auth != nil && handler.auth.publicOrigin != "" {
		return strings.EqualFold(origin, handler.auth.publicOrigin)
	}
	scheme := "http"
	if request.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(origin, scheme+"://"+request.Host)
}

// checkDataDirBoundary refuses a data directory that overlaps any served
// root's tree. The SQLite files (including write-ahead logs) must never sit
// inside a published document or attachment scope, nor may a root live
// inside the data directory where session and token rows would surface as
// reachable paths. Both directions are judged on canonical paths so
// symlinked roots cannot smuggle an overlap past the check.
func checkDataDirBoundary(dataDir string, workspace workspace) error {
	canonical, err := files.CanonicalPath(dataDir)
	if err != nil {
		return fmt.Errorf("resolve data directory %q: %w", dataDir, err)
	}
	for _, root := range workspace.roots {
		boundary := root.scope.root
		if files.IsWithin(boundary, canonical) {
			return fmt.Errorf("data directory %q must not live inside served root %q", dataDir, root.input.Path)
		}
		if files.IsWithin(canonical, boundary) {
			return fmt.Errorf("served root %q must not live inside data directory %q", root.input.Path, dataDir)
		}
	}
	return nil
}

func (h *documentHandler) serveCapabilities(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	scope, scoped := h.scopeOfRequestToken(r)
	features := []string{"list", "recent", "raw"}
	result := map[string]any{"version": h.version, "syntax": markdown.Syntax(), "permission": auth.PermissionRead}
	record, _ := r.Context().Value(tokenRecordContextKey{}).(store.TokenRecord)
	if !limitedToken(record) {
		features = append(features, "search")
	}
	if !scoped || scope.Resource.Type != auth.ResourceDocument {
		features = append(features, "refs")
	}
	if scoped {
		result["permission"] = scope.Permission
		actions := []string{}
		for _, action := range []string{"create", "update", "feedback", "upload", "move", "delete", "restore", "purge"} {
			if scope.Can(action) {
				actions = append(actions, action)
			}
		}
		result["actions"] = actions
		result["resource"] = scope.Resource
		if !limitedToken(record) {
			features = append(features, "feedback", "attachments")
			roots := []map[string]string{}
			directory := false
			for _, root := range h.workspace.roots {
				if scope.Resource.Type != auth.ResourceAllPublished && scope.Resource.RootID != root.identity {
					continue
				}
				roots = append(roots, map[string]string{"id": root.id, "rootId": root.identity, "name": root.label})
				directory = directory || !root.scope.isSingleFile()
			}
			result["roots"] = roots
			if directory && scope.Resource.Type != auth.ResourceDocument {
				features = append(features, "check", "log", "rules", "diff", "assets", "download")
				if scope.Allows(auth.PermissionManage) {
					features = append(features, "trash")
					for _, action := range []string{"move", "delete", "restore", "purge"} {
						if scope.Can(action) {
							features = append(features, action)
						}
					}
					if scope.Can("move") || scope.Can("delete") {
						features = append(features, "recursive")
					}
				}
			}
			if scope.Can("feedback") {
				features = append(features, "resolve")
			}
			if directory {
				if scope.Can("create") || scope.Can("update") {
					features = append(features, "publish", "write")
				}
				if scope.Can("update") {
					features = append(features, "edit")
				}
				if scope.Can("upload") {
					features = append(features, "upload")
				}
				if scope.Can("create") || scope.Can("update") || scope.Can("upload") || scope.Can("delete") || scope.Can("move") || scope.Can("restore") {
					features = append(features, "apply")
				}
			}
		}
	}
	result["features"] = features
	writeJSON(w, http.StatusOK, result)
}
