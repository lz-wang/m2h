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
	"unicode/utf8"

	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/publish"
)

type Request struct {
	Action   string   `json:"action"`
	RootID   string   `json:"rootId,omitempty"`
	Path     string   `json:"path,omitempty"`
	Revision string   `json:"revision,omitempty"`
	ID       string   `json:"id,omitempty"`
	Actor    string   `json:"actor,omitempty"`
	Enable   []string `json:"enable,omitempty"`
	Disable  []string `json:"disable,omitempty"`
	Changes  []Input  `json:"changes,omitempty"`
	DryRun   bool     `json:"dryRun,omitempty"`
	Strict   bool     `json:"strict,omitempty"`
	Plan     string   `json:"plan,omitempty"`
}

type Input struct {
	Action   string  `json:"action"`
	Path     string  `json:"path,omitempty"`
	To       string  `json:"to,omitempty"`
	Expect   string  `json:"expect,omitempty"`
	Content  *string `json:"content,omitempty"`
	Revision string  `json:"revision,omitempty"`
	Trash    string  `json:"trash,omitempty"`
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
	if r.Path != "" && !ValidPath(r.Path) {
		return errors.New("invalid relative path")
	}
	switch r.Action {
	case "apply":
		if len(r.Changes) == 0 || len(r.Changes) > 20000 {
			return errors.New("expected 1 to 20000 changes")
		}
		for i, c := range r.Changes {
			if err := c.validate(); err != nil {
				return fmt.Errorf("change %d: %w", i+1, err)
			}
		}
	case "revision":
		if r.Revision == "" || !files.IsMarkdown(r.Path) {
			return errors.New("revision and Markdown path required")
		}
	case "check", "log", "rules", "trash", "inspect":
	default:
		return errors.New("unknown knowledge base action")
	}
	if r.Action != "apply" && (len(r.Changes) > 0 || r.DryRun || r.Plan != "" || r.Strict) {
		return errors.New("write options require apply")
	}
	return nil
}

func (c Input) validate() error {
	if c.Path != "" && (!ValidPath(c.Path) || !files.IsMarkdown(c.Path)) || c.To != "" && (!ValidPath(c.To) || !files.IsMarkdown(c.To)) {
		return errors.New("invalid Markdown path")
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
	if (c.Action == "move") != (c.To != "") || (c.Action == "restore") != (c.Revision != "") || (c.Action == "create" || c.Action == "update") != (c.Content != nil) {
		return errors.New("invalid change fields")
	}
	switch c.Action {
	case "create", "update", "move", "delete", "restore":
		return nil
	default:
		return errors.New("unknown change action")
	}
}
