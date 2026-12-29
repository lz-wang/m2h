package files

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

// ErrPathTraversal identifies a decoded path containing a parent-directory
// segment. Callers can distinguish an attempted root escape from other invalid
// or inaccessible URL paths without duplicating percent-decoding logic.
var ErrPathTraversal = errors.New("path contains parent traversal")

// DecodeRelativePath accepts a URL path as written in Markdown or EscapedPath.
func DecodeRelativePath(value string) (string, error) {
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return "", fmt.Errorf("decode path: %w", err)
	}
	return CleanRelativePath(decoded)
}

// CleanRelativePath accepts a filename already decoded by net/http. Look for
// unsafe nested escapes without using the probe as a filesystem name: a
// literal "a%20b.md" must never select "a b.md".
func CleanRelativePath(value string) (string, error) {
	cleaned, err := cleanPath(value)
	if err != nil || !strings.Contains(value, "%") {
		return cleaned, err
	}
	probe := value
	for range 7 {
		decoded, err := url.PathUnescape(probe)
		if err != nil || decoded == probe {
			return cleaned, nil
		}
		if _, err := cleanPath(decoded); err != nil {
			return decoded, err
		}
		probe = decoded
	}
	return "", errors.New("path exceeds decoding limit")
}

func cleanPath(value string) (string, error) {
	value = strings.ReplaceAll(value, "\\", "/")
	if value == "" || strings.ContainsRune(value, '\x00') || path.IsAbs(value) || hasWindowsVolume(value) {
		return value, errors.New("path must be relative")
	}
	if slices.Contains(strings.Split(value, "/"), "..") {
		return value, fmt.Errorf("%w: path escapes root", ErrPathTraversal)
	}
	cleaned := path.Clean(value)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return cleaned, fmt.Errorf("%w: invalid relative path", ErrPathTraversal)
	}
	return cleaned, nil
}

// hasWindowsVolume reports whether value starts with a Windows drive prefix
// (C:), which can never name a path inside a served workspace root.
func hasWindowsVolume(value string) bool {
	return len(value) >= 2 && unicode.IsLetter(rune(value[0])) && value[1] == ':'
}
