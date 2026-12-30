// Package remote connects to a named m2h deployment. Credentials only come from the environment.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/lz-wang/m2h/internal/workspace"
)

type Profile struct {
	URL      string `json:"url"`
	TokenEnv string `json:"tokenEnv,omitempty"`
}

type Profiles map[string]Profile

var namePattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]*$")

var envPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")

func ValidName(name string) bool { return namePattern.MatchString(name) }

func Validate(p Profile) error {
	u, err := url.Parse(p.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("expected an HTTP(S) base URL without credentials, query or fragment")
	}
	if p.TokenEnv != "" && !envPattern.MatchString(p.TokenEnv) {
		return errors.New("invalid token environment variable name")
	}
	return nil
}

func Directory() (string, error) {
	if dir := os.Getenv("M2H_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	root, err := os.UserConfigDir()
	return filepath.Join(root, "m2h"), err
}

func Load() (Profiles, error) {
	dir, err := Directory()
	if err != nil {
		return nil, err
	}
	profiles := Profiles{}
	data, err := os.ReadFile(filepath.Join(dir, "remotes.json"))
	if errors.Is(err, os.ErrNotExist) {
		return profiles, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &profiles) != nil || profiles == nil {
		return nil, errors.New("invalid remotes.json")
	}
	for name, p := range profiles {
		if !ValidName(name) || Validate(p) != nil {
			return nil, errors.New("invalid profile in remotes.json")
		}
	}
	return profiles, nil
}

func Save(name string, value any) error {
	dir, err := Directory()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

type Client struct {
	Profile
	token string
	http  *http.Client
}

func Open(name string) (*Client, error) {
	ps, err := Load()
	if err != nil {
		return nil, err
	}
	p, ok := ps[name]
	if !ok {
		return nil, fmt.Errorf("unknown remote %q", name)
	}
	token := ""
	if p.TokenEnv != "" {
		token = os.Getenv(p.TokenEnv)
		if token == "" {
			return nil, &Failure{"unauthorized", "missing " + p.TokenEnv}
		}
	}
	return &Client{p, token, &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type Failure struct{ Code, Message string }

func (e *Failure) Error() string { return e.Message }

func (e *Failure) FailureCode() string { return e.Code }

func (c *Client) do(ctx context.Context, method, path string, input any) ([]byte, string, error) {
	var body []byte
	var err error
	if input != nil {
		body, err = json.Marshal(input)
		if err != nil {
			return nil, "", err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", &Failure{"unavailable", err.Error()}
	}
	defer resp.Body.Close()
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	const maxSize = 128 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxSize {
		return nil, "", &Failure{"too_large", "response exceeds 128 MiB"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code := map[int]string{400: "invalid_argument", 401: "unauthorized", 403: "forbidden", 404: "not_found", 409: "conflict", 412: "conflict", 429: "unavailable", 503: "unavailable"}[resp.StatusCode]
		if code == "" {
			code = "http_error"
		}
		var reason struct {
			Error string `json:"error"`
		}
		if media == "application/json" {
			_ = json.Unmarshal(data, &reason)
		}
		if reason.Error == "document_changed" {
			code = "document_changed"
		}
		return nil, "", &Failure{code, strings.TrimSpace(resp.Status + " " + reason.Error)}
	}
	return data, media, nil
}

func (c *Client) JSON(ctx context.Context, method, path string, input, out any) error {
	data, media, err := c.do(ctx, method, path, input)
	if err != nil {
		return err
	}
	if media != "application/json" || json.Unmarshal(data, out) != nil {
		return &Failure{"invalid_response", "expected an m2h JSON response"}
	}
	return nil
}

func escape(p string) string { return (&url.URL{Path: p}).EscapedPath() }

func (c *Client) Link(p, section string) string {
	link := strings.TrimRight(c.URL, "/") + "/doc/" + escape(p)
	if section != "" {
		link += "#" + url.PathEscape(section)
	}
	return link
}

func (c *Client) Raw(ctx context.Context, p string) ([]byte, error) {
	data, media, err := c.do(ctx, "GET", "/raw/"+escape(p), nil)
	if err != nil {
		return nil, err
	}
	if media != "text/markdown" {
		return nil, &Failure{"invalid_response", "expected Markdown"}
	}
	return data, nil
}

type Root struct {
	ID     string `json:"id"`
	RootID string `json:"rootId"`
	Files  []struct {
		Path string `json:"path"`
	} `json:"files"`
}

type Listing struct {
	Kind    string `json:"kind"`
	Roots   []Root `json:"roots"`
	Version string `json:"version"`
}

func (c *Client) Files(ctx context.Context) (Listing, error) {
	var r Listing
	err := c.JSON(ctx, "GET", "/api/files", nil, &r)
	return r, err
}

func (c *Client) List(ctx context.Context) ([]string, error) {
	list, err := c.Files(ctx)
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, root := range list.Roots {
		prefix := ""
		if list.Kind == "workspace" {
			prefix = root.ID + "/"
		}
		for _, f := range root.Files {
			paths = append(paths, prefix+f.Path)
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func (c *Client) Recent(ctx context.Context, kind string) ([]workspace.RecentDocument, error) {
	var groups map[string][]workspace.RecentDocument
	err := c.JSON(ctx, "GET", "/api/recent", nil, &groups)
	return groups[kind], err
}

func (c *Client) Search(ctx context.Context, q string) ([]workspace.Hit, error) {
	var response struct {
		Results []workspace.Hit `json:"results"`
	}
	err := c.JSON(ctx, "GET", "/api/search?q="+url.QueryEscape(q), nil, &response)
	return response.Results, err
}

func (c *Client) Status(ctx context.Context) (map[string]any, error) {
	var status map[string]any
	err := c.JSON(ctx, "GET", "/api/capabilities", nil, &status)
	var failure *Failure
	if errors.As(err, &failure) && (failure.Code == "not_found" || failure.Code == "forbidden") {
		err = c.JSON(ctx, "GET", "/api/config", nil, &status)
		if err == nil && status != nil {
			status["permissions"] = "unknown"
			status["version"] = "unknown"
		}
	}
	if err == nil && status == nil {
		return nil, &Failure{"invalid_response", "missing capabilities"}
	}
	return status, err
}
