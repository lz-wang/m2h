// Package publish implements one-way publication with a per-root last verified version.
package publish

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/remote"
	"github.com/lz-wang/m2h/internal/workspace"
)

const Limit = 64 << 20

type File struct {
	Path   string `json:"path"`
	Hash   string `json:"hash"`
	Base   string `json:"base,omitempty"`
	Source string `json:"source,omitempty"`
	Data   []byte `json:"data,omitempty"`
}

type Batch struct {
	Validate bool   `json:"validate,omitempty"`
	RootID   string `json:"rootId"`
	Apply    bool   `json:"apply"`
	Files    []File `json:"files"`
}

type Change struct {
	Path    string `json:"path"`
	Current string `json:"current,omitempty"`
	Hash    string `json:"hash"`
	Action  string `json:"action"`
	URL     string `json:"url,omitempty"`
}

type Result struct {
	Operation string   `json:"operation,omitempty"`
	RootID    string   `json:"rootId"`
	Changes   []Change `json:"changes"`
	DryRun    bool     `json:"dryRun"`
	Verified  bool     `json:"verified"`
}

type Options struct {
	Check                  check.Options
	Target, RootID, Expect string
	DryRun                 bool
}

// Read confines all accesses to the opened root and refuses symbolic links,
// including directory components. A missing target is allowed for creation.
func Read(root *os.Root, p string) ([]byte, os.FileMode, error) {
	clean, err := files.CleanRelativePath(p)
	if err != nil || clean != p || files.IsHiddenPath(p) || files.IsProtectedPath(p) || strings.Contains(p, ":") {
		return nil, 0, fmt.Errorf("invalid publication path %q", p)
	}
	parts := strings.Split(p, "/")
	for i := range parts {
		name := filepath.Join(parts[:i+1]...)
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		if err != nil {
			return nil, 0, err
		}
		if info.Mode()&os.ModeSymlink != 0 || i < len(parts)-1 && !info.IsDir() {
			return nil, 0, fmt.Errorf("invalid publication component %q", name)
		}
		if i == len(parts)-1 {
			if !info.Mode().IsRegular() || info.Size() > Limit {
				return nil, 0, fmt.Errorf("expected a regular file up to 64 MiB: %q", p)
			}
			if err = files.RequireExactPath(root.Name(), p); err != nil {
				return nil, 0, err
			}
			data, err := root.ReadFile(name)
			return data, info.Mode(), err
		}
	}
	return nil, 0, os.ErrInvalid
}

func manifest(ctx context.Context, o Options, root *os.Root) ([]File, error) {
	var graph check.Graph
	opts := o.Check
	opts.Graph = &graph
	report, err := check.Run(ctx, opts)
	if err != nil {
		return nil, err
	}
	selected := map[string]bool{}
	sources := map[string]string{}
	for _, p := range graph.Documents {
		if o.Target == "" || p == o.Target || strings.HasPrefix(p, o.Target+"/") {
			selected[p] = true
		}
	}
	if o.Expect != "" && !selected[o.Target] {
		return nil, errors.New("--expect requires a selected file")
	}
	if len(selected) == 0 {
		return nil, errors.New("no Markdown documents selected")
	}
	for _, d := range report.Diagnostics {
		rel, _ := filepath.Rel(opts.Input, d.Path)
		if selected[filepath.ToSlash(rel)] && d.Severity == check.SeverityError {
			return nil, fmt.Errorf("check %s:%d [%s] %s", d.Path, d.Line, d.Rule, d.Message)
		}
	}
	for _, e := range graph.Edges {
		if e.Asset && selected[e.From] {
			sources[e.To] = e.From
		}
	}
	names := make([]string, 0, len(selected)+len(sources))
	for name := range sources {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, p := range graph.Documents {
		if selected[p] {
			names = append(names, p)
		}
	}
	if len(names) > 20000 {
		return nil, errors.New("more than 20000 files; publish a smaller selection")
	}
	items := make([]File, 0, len(names))
	for _, p := range names {
		data, _, err := Read(root, p)
		if err != nil {
			return nil, err
		}
		if data == nil {
			return nil, fmt.Errorf("missing local file %q", p)
		}
		hash := workspace.Hash(data)
		if selected[p] && hash != graph.Hashes[p] {
			return nil, files.ErrConflict
		}
		items = append(items, File{Path: p, Hash: hash, Source: sources[p]})
	}
	return items, nil
}

func targetRoot(list remote.Listing, id string) (remote.Root, error) {
	for _, r := range list.Roots {
		if r.RootID != "" && (r.RootID == id || id == "" && len(list.Roots) == 1) {
			return r, nil
		}
	}
	return remote.Root{}, errors.New("select an authorized persistent --root-id")
}

func stateName(dir, url, id string) string {
	return "publish-" + strings.TrimPrefix(workspace.Hash([]byte(dir+"\x00"+url+"\x00"+id)), "sha256:") + ".json"
}

func ValidHash(value string) bool {
	if len(value) != 71 || !strings.HasPrefix(value, "sha256:") {
		return false
	}
	_, err := hex.DecodeString(value[7:])
	return err == nil && strings.ToLower(value) == value
}

func ValidateExpectation(path, expected string) error {
	if expected != "" && (!files.IsMarkdown(path) || !ValidHash(expected)) {
		return errors.New("--expect requires one document and a sha256: hash")
	}
	return nil
}

func Run(ctx context.Context, c *remote.Client, o Options) (Result, error) {
	if err := ValidateExpectation(o.Target, o.Expect); err != nil {
		return Result{}, err
	}
	input, err := files.Resolve(o.Check.Input)
	if err != nil {
		return Result{}, err
	}
	root, err := os.OpenRoot(input.Path)
	if err != nil {
		return Result{}, err
	}
	defer root.Close()
	items, err := manifest(ctx, o, root)
	if err != nil {
		return Result{}, err
	}
	list, err := c.Files(ctx)
	if err != nil {
		return Result{}, err
	}
	dest, err := targetRoot(list, o.RootID)
	if err != nil {
		return Result{}, err
	}
	dir, err := remote.Directory()
	if err != nil {
		return Result{}, err
	}
	name := stateName(input.Path, c.URL, dest.RootID)
	base := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err == nil {
		if json.Unmarshal(raw, &base) != nil || base == nil {
			return Result{}, errors.New("invalid publication history")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Result{}, err
	}
	for i := range items {
		f := &items[i]
		f.Base = base[f.Path]
		if f.Path == o.Target && o.Expect != "" {
			f.Base = o.Expect
		}
	}
	batch := Batch{RootID: dest.RootID, Files: items}
	var result Result
	send := func(request Batch) (Result, error) {
		var response Result
		err := c.JSON(ctx, "POST", "/api/publish", request, &response)
		if err != nil {
			return response, err
		}
		if response.RootID != dest.RootID || len(response.Changes) != len(items) {
			return response, errors.New("invalid publication response")
		}
		for i, change := range response.Changes {
			if change.Path != items[i].Path || change.Hash != items[i].Hash {
				return response, errors.New("publication manifest mismatch")
			}
		}
		return response, nil
	}
	result, err = send(batch)
	if err != nil {
		return result, err
	}
	result.DryRun = o.DryRun
	var total int
	for i, change := range result.Changes {
		f := &items[i]
		if f.Source == "" {
			p := f.Path
			if list.Kind == "workspace" {
				p = dest.ID + "/" + p
			}
			result.Changes[i].URL = c.Link(p, "")
		}
		switch change.Action {
		case "unchanged":
			if change.Current != f.Hash {
				return result, errors.New("invalid unchanged hash")
			}
		case "create", "update", "conflict":
		default:
			return result, errors.New("invalid publication action")
		}
		if change.Action == "conflict" {
			return result, fmt.Errorf("%s: %w (remote %s)", f.Path, files.ErrConflict, change.Current)
		}
		if change.Action == "unchanged" {
			continue
		}
		data, _, e := Read(root, f.Path)
		if e != nil {
			return result, e
		}
		if data == nil || workspace.Hash(data) != f.Hash {
			return result, files.ErrConflict
		}
		total += len(data)
		if total > Limit {
			return result, errors.New("changes exceed 64 MiB; publish a smaller selection")
		}
		f.Data = data
	}
	if o.DryRun {
		batch.Validate = true
		_, err = send(batch)
		return result, err
	}
	batch.Apply = true
	applied, err := send(batch)
	result.Operation = applied.Operation
	if err != nil {
		return result, err
	}
	for i := range items {
		items[i].Data = nil
	}
	batch.Apply = false
	after, err := send(batch)
	if err != nil {
		return result, err
	}
	for i, change := range after.Changes {
		if change.Current != items[i].Hash {
			return result, fmt.Errorf("verify %s: %w", change.Path, files.ErrConflict)
		}
		base[change.Path] = change.Current
	}
	if err = remote.Save(name, base); err != nil {
		return result, err
	}
	result.Verified = true
	return result, nil
}
