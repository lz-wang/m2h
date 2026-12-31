// Package kb defines the wire contract shared by remote maintenance commands
// and the authenticated document service. Paths are relative to one root.
package kb

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/publish"
)

type Request struct {
	Content   *string  `json:"content,omitempty"`
	TrashOnly bool     `json:"trashOnly,omitempty"`
	OlderThan string   `json:"olderThan,omitempty"`
	KeepBytes *int64   `json:"keepBytes,omitempty"`
	Unused    bool     `json:"unused,omitempty"`
	Action    string   `json:"action"`
	RootID    string   `json:"rootId,omitempty"`
	Path      string   `json:"path,omitempty"`
	Revision  string   `json:"revision,omitempty"`
	ID        string   `json:"id,omitempty"`
	Actor     string   `json:"actor,omitempty"`
	Enable    []string `json:"enable,omitempty"`
	Disable   []string `json:"disable,omitempty"`
	Changes   []Input  `json:"changes,omitempty"`
	DryRun    bool     `json:"dryRun,omitempty"`
	Strict    bool     `json:"strict,omitempty"`
	Plan      string   `json:"plan,omitempty"`
}

type Input struct {
	Recursive bool    `json:"recursive,omitempty"`
	Asset     bool    `json:"asset,omitempty"`
	Data      *[]byte `json:"data,omitempty"`
	Mode      string  `json:"mode,omitempty"`
	Target    string  `json:"target,omitempty"`
	Action    string  `json:"action"`
	Path      string  `json:"path,omitempty"`
	To        string  `json:"to,omitempty"`
	Expect    string  `json:"expect,omitempty"`
	Content   *string `json:"content,omitempty"`
	Revision  string  `json:"revision,omitempty"`
	Trash     string  `json:"trash,omitempty"`
}

func Decode(data []byte, target any) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func ValidPath(p string) bool {
	clean, err := files.CleanRelativePath(p)
	return err == nil && p == clean && !strings.ContainsAny(p, ":\\\x00\r\n") && !files.IsHiddenPath(p) && !files.IsProtectedPath(p)
}

func (r Request) Validate() error {
	if len(r.ID) > 128 || strings.ContainsAny(r.ID, "\x00\r\n") || r.Plan != "" && !publish.ValidHash(r.Plan) {
		return errors.New("invalid operation id or plan")
	}
	if r.Action != "purge" && (r.KeepBytes != nil || r.OlderThan != "" || r.TrashOnly) || r.Action != "assets" && r.Unused {
		return errors.New("unexpected retention or attachment options")
	}
	if r.Path != "" && !ValidPath(r.Path) {
		return errors.New("invalid relative path")
	}
	if (r.Action == "preview") != (r.Content != nil) {
		return errors.New("only draft preview requires content")
	}
	switch r.Action {
	case "preview":
		if !files.IsMarkdown(r.Path) || len(*r.Content) > publish.Limit {
			return errors.New("preview requires a Markdown path and at most 64 MiB")
		}
	case "apply":
		if len(r.Changes) == 0 || len(r.Changes) > 20000 {
			return errors.New("expected 1 to 20000 changes")
		}
		for i, c := range r.Changes {
			if err := c.validate(); err != nil {
				return fmt.Errorf("change %d: %w", i+1, err)
			}
		}
	case "purge":
		count := 0
		if r.Revision != "" {
			count++
		}
		if r.OlderThan != "" {
			if d, e := time.ParseDuration(r.OlderThan); e != nil || d <= 0 {
				return errors.New("specify a positive duration")
			}
			count++
		}
		if r.KeepBytes != nil {
			if *r.KeepBytes < 0 {
				return errors.New("negative retention budget")
			}
			count++
		}
		if r.Path != "" || r.Actor != "" || r.ID != "" || len(r.Enable)+len(r.Disable) > 0 || count != 1 || !r.DryRun && r.Plan == "" || len(r.Changes) > 0 || r.Strict {
			return errors.New("purge requires one retention selector and a reviewed --plan or --dry-run")
		}
		return nil
	case "revision":
		if r.Revision == "" || !files.IsMarkdown(r.Path) {
			return errors.New("revision and Markdown path required")
		}
	case "download":
		if r.Path == "" || !files.AssetAllowed(r.Path, true) {
			return errors.New("expected a passive attachment")
		}
	case "assets", "current", "check", "log", "rules", "trash", "inspect":
	default:
		return errors.New("unknown knowledge base action")
	}
	if r.Action != "apply" && (len(r.Changes) > 0 || r.DryRun || r.Plan != "" || r.Strict) {
		return errors.New("write options require apply")
	}
	return nil
}

func (c Input) validate() error {
	if c.Path != "" && !ValidPath(c.Path) || c.To != "" && !ValidPath(c.To) {
		return errors.New("invalid relative path")
	}
	if c.Recursive || c.Asset || c.Data != nil {
		return c.validateFiles()
	}
	if c.Path != "" && !files.IsMarkdown(c.Path) || c.To != "" && !files.IsMarkdown(c.To) && c.Trash == "" {
		return errors.New("invalid Markdown path")
	}
	if c.Action != "edit" && (c.Mode != "" || c.Target != "") {
		return errors.New("mode and target require edit")
	}
	if c.Action == "edit" {
		if c.Mode != "append" && c.Mode != "replace" && c.Mode != "section" && c.Mode != "set" || (c.Mode == "append") != (c.Target == "") || c.Mode == "set" && !keyName.MatchString(c.Target) {
			return errors.New("choose append, replace, section or set with a valid target")
		}
	}
	if c.Trash != "" {
		if c.Action != "restore" || c.Path != "" || c.Expect != "" || c.Content != nil || c.Revision != "" || strings.HasSuffix(c.Trash, "~") {
			return errors.New("trash restore takes only an ID and optional destination")
		}
		return nil
	}
	if c.Path == "" {
		return errors.New("path required")
	}
	if c.Action == "create" {
		if c.Expect != "" {
			return errors.New("create expects an absent file")
		}
	} else if !publish.ValidHash(c.Expect) {
		return errors.New("expected current sha256 hash")
	}
	if (c.Action == "move") != (c.To != "") || (c.Action == "restore") != (c.Revision != "") || (c.Action == "create" || c.Action == "update" || c.Action == "edit") != (c.Content != nil) {
		return errors.New("invalid change fields")
	}
	switch c.Action {
	case "edit", "create", "update", "move", "delete", "restore":
		return nil
	default:
		return errors.New("unknown change action")
	}
}

func (c Input) validateFiles() error {
	if c.Path == "" || c.Trash != "" || c.Mode != "" || c.Target != "" || c.Revision != "" || c.Content != nil {
		return errors.New("invalid file operation")
	}
	if c.Recursive {
		if c.Asset || c.Expect != "" || c.Data != nil || c.Action != "move" && c.Action != "delete" || (c.Action == "move") != (c.To != "") || c.To != "" && strings.HasPrefix(c.To+"/", c.Path+"/") {
			return errors.New("recursive move or delete requires a distinct directory and no --expect")
		}
		return nil
	}
	if !c.Asset || !files.AssetAllowed(c.Path, true) || c.To != "" || c.Expect != "" && !publish.ValidHash(c.Expect) {
		return errors.New("invalid attachment")
	}
	if c.Action == "delete" && c.Expect != "" && c.Data == nil || c.Action == "upload" && c.Data != nil {
		return nil
	}
	return errors.New("specify an upload or a conditional attachment delete")
}
