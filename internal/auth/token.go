package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// TokenKind separates the two token lifecycles: temporary shares (minutes)
// and persistent agent credentials (months).
type TokenKind string

const (
	TokenTemporary  TokenKind = "temporary"
	TokenPersistent TokenKind = "persistent"
)

// Write includes all read access within the same resource.
const (
	PermissionRead   = "read"
	PermissionWrite  = "write"
	PermissionManage = "manage"
)

// Resource types scope a token's reach: every published document, one
// root's tree, or exactly one document.
const (
	ResourceAllPublished = "all_published"
	ResourceRoot         = "root"
	ResourceDocument     = "document"
)

// TokenScope is the authorization envelope of one token.
type TokenScope struct {
	Actions    []string `json:"actions,omitempty"`
	Permission string   `json:"permission"`
	Resource   struct {
		Type   string `json:"type"`
		RootID string `json:"rootId,omitempty"`
		Path   string `json:"path,omitempty"`
	} `json:"resource"`
}

// TokenExpiry bounds finite lifetimes. Persistent tokens can also be permanent.
const (
	TemporaryTokenDefault  = 30 * time.Minute
	TemporaryTokenMax      = 24 * time.Hour
	PersistentTokenDefault = 180 * 24 * time.Hour
	PersistentTokenMax     = 365 * 24 * time.Hour
)

// tokenPrefix marks m2h-issued bearer secrets so unrelated Authorization
// schemes fail fast.
const tokenPrefix = "m2h_"

// ErrInvalidScope marks rejected scope payloads.
var ErrInvalidScope = errors.New("invalid token scope")

// ParseTokenScope validates the wire form of a scope.
func ParseTokenScope(payload []byte) (TokenScope, error) {
	var scope TokenScope
	if err := json.Unmarshal(payload, &scope); err != nil {
		return TokenScope{}, fmt.Errorf("%w: malformed JSON", ErrInvalidScope)
	}
	return scope, scope.Validate()
}

func (scope TokenScope) Validate() error {
	if scope.Permission != PermissionRead && scope.Permission != PermissionWrite && scope.Permission != PermissionManage {
		return fmt.Errorf("%w: choose read, write or manage", ErrInvalidScope)
	}
	if scope.Actions != nil && len(scope.Actions) == 0 {
		return fmt.Errorf("%w: actions must not be empty", ErrInvalidScope)
	}
	for i, action := range scope.Actions {
		if !scope.Can(action) || slices.Contains(scope.Actions[:i], action) {
			return fmt.Errorf("%w: invalid action %q", ErrInvalidScope, action)
		}
	}
	switch scope.Resource.Type {
	case ResourceAllPublished:
		if scope.Resource.RootID != "" || scope.Resource.Path != "" {
			return fmt.Errorf("%w: all_published takes no resource ids", ErrInvalidScope)
		}
	case ResourceRoot:
		if scope.Resource.RootID == "" || scope.Resource.Path != "" {
			return fmt.Errorf("%w: root scope requires rootId", ErrInvalidScope)
		}
	case ResourceDocument:
		if scope.Permission == PermissionManage {
			return fmt.Errorf("%w: management requires a directory root", ErrInvalidScope)
		}
		if scope.Resource.RootID == "" || scope.Resource.Path == "" {
			return fmt.Errorf("%w: document scope requires rootId and path", ErrInvalidScope)
		}
	default:
		return fmt.Errorf("%w: unknown resource type %q", ErrInvalidScope, scope.Resource.Type)
	}
	return nil
}

// Allows reports effective access within the selected resource.
func (scope TokenScope) Allows(permission string) bool {
	switch permission {
	case PermissionRead:
		return scope.Permission == PermissionRead || scope.Allows(PermissionWrite)
	case PermissionWrite:
		return scope.Permission == PermissionWrite || scope.Permission == PermissionManage
	case PermissionManage:
		return scope.Permission == PermissionManage
	default:
		return false
	}
}

// Can narrows a permission to an explicit set of mutations. Purging must
// always be selected explicitly, even for a management credential.
func (scope TokenScope) Can(action string) bool {
	if len(scope.Actions) > 0 && !slices.Contains(scope.Actions, action) {
		return false
	}
	switch action {
	case "create", "update", "feedback":
		return scope.Allows(PermissionWrite)
	case "upload":
		return scope.Allows(PermissionWrite) && scope.Resource.Type != ResourceDocument
	case "delete", "move", "restore":
		return scope.Allows(PermissionManage)
	case "purge":
		return scope.Allows(PermissionManage) && len(scope.Actions) > 0
	}
	return false
}

// CoversDocument reports whether the scope reaches one root-relative
// document. all_published reaches everything; root reaches its own tree;
// document reaches exactly the named file.
func (scope TokenScope) CoversDocument(rootID, path string) bool {
	switch scope.Resource.Type {
	case ResourceAllPublished:
		return true
	case ResourceRoot:
		return scope.Resource.RootID == rootID
	case ResourceDocument:
		return scope.Resource.RootID == rootID && scope.Resource.Path == path
	default:
		return false
	}
}

// MarshalScope encodes the scope for storage.
func MarshalScope(scope TokenScope) (string, error) {
	encoded, err := json.Marshal(scope)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// UnmarshalScope validates stored credentials against the current policy.
func UnmarshalScope(raw string) (TokenScope, error) {
	return ParseTokenScope([]byte(raw))
}

// TokenKindBounds returns the default and maximum lifetime of one kind.
func TokenKindBounds(kind TokenKind) (def, max time.Duration, err error) {
	switch kind {
	case TokenTemporary:
		return TemporaryTokenDefault, TemporaryTokenMax, nil
	case TokenPersistent:
		return PersistentTokenDefault, PersistentTokenMax, nil
	default:
		return 0, 0, fmt.Errorf("invalid token kind %q", string(kind))
	}
}

// GenerateTokenSecret mints one 256-bit secret in its presentation form
// ("m2h_" + base64url). The database never sees the plaintext.
func GenerateTokenSecret() (secret, hash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate token secret: %w", err)
	}
	secret = tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return secret, HashTokenSecret(secret), nil
}

// HashTokenSecret derives the storage key of a presented secret.
func HashTokenSecret(secret string) string {
	digest := sha256.Sum256([]byte(secret))
	return fmt.Sprintf("%x", digest)
}

// LooksLikeTokenSecret reports whether an Authorization bearer value has
// m2h's token shape.
func LooksLikeTokenSecret(secret string) bool {
	return strings.HasPrefix(secret, tokenPrefix) && len(secret) > len(tokenPrefix)
}
