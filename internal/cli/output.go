package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lz-wang/m2h/internal/files"
	"io"
	"io/fs"
	"net"
	"strings"

	urfavecli "github.com/urfave/cli/v3"
)

func dryRunFlag() urfavecli.Flag {
	return &urfavecli.BoolFlag{Name: "dry-run", Usage: "preview changes without writing", Local: true}
}
func output(c *urfavecli.Command, value any) error {
	encoder := json.NewEncoder(c.Root().Writer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
func capabilities(version string) map[string]any {
	return map[string]any{
		"version": version, "commands": []string{"check", "export", "kb list", "kb read", "kb inspect", "kb refs", "kb annotations", "kb search", "remote"},
		"syntax": []string{"gfm", "frontmatter", "math", "mermaid", "timeline", "badge", "keys", "critic", "tabs", "footnotes", "definition-list", "superscript", "raw-html"},
	}
}

type failure interface{ FailureCode() string }

// ReportError also handles errors raised before the flag parser reaches --format.
func ReportError(w io.Writer, args []string, err error) int {
	machine := false
	for i, a := range args {
		if a == "--" {
			break
		}
		if a == "--format=json" || a == "--format" && i+1 < len(args) && args[i+1] == "json" {
			machine = true
		}
	}
	code := "invalid_argument"
	var f failure
	var file *fs.PathError
	var network net.Error
	switch {
	case errors.Is(err, files.ErrConflict):
		code = "conflict"
	case errors.As(err, &f):
		code = f.FailureCode()
	case errors.As(err, &file), errors.As(err, &network):
		code = "io_error"
	}
	exit := 3
	switch code {
	case "invalid_argument":
		exit = 2
	case "unauthorized", "forbidden":
		exit = 4
	case "conflict", "document_changed":
		exit = 5
	}
	if machine {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": strings.TrimPrefix(err.Error(), "Error: "), "retryable": code == "unavailable"}})
	} else {
		_, _ = fmt.Fprintln(w, err)
		// Keep legacy text-mode status for existing invocations.
		if !errors.As(err, &f) {
			return 1
		}
	}
	return exit
}
