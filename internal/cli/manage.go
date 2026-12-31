package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	u "github.com/urfave/cli/v3"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/kb"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/remote"
)

func managedCommand(name, usage, args string, write bool, flags ...u.Flag) *u.Command {
	flags = append(flags, str("remote", "named server (required)"), str("root-id", "persistent root ID"))
	if write {
		flags = append(flags, dryRunFlag(), toggle("strict", "reject warnings"), str("id", "idempotency key"), str("plan", "expected sha256 of the reviewed changes"))
		if name != "apply" {
			flags = append(flags, str("expect", "current sha256 hash"))
		}
	}
	return leaf(name, usage, args, manageKB, flags...)
}

func addManagement(c *u.Command) *u.Command {
	c.Commands = append(c.Commands,
		managedCommand("rules", "read the administrator's writing rules", "[TOPIC]", false),
		managedCommand("log", "list changes, newest first", "[PATH]", false, str("id", "operation ID"), str("actor", "actor ID")),
		managedCommand("write", "create or replace Markdown", "PATH", true, toggle("create", "require an absent path"), str("file", "input file"), toggle("stdin", "read standard input")),
		managedCommand("apply", "apply a JSON change manifest", "FILE|-", true),
		managedCommand("move", "move a document and rewrite its links", "FROM TO", true),
		managedCommand("delete", "move a document to trash", "PATH", true),
		managedCommand("restore", "restore a revision or a trash item", "[PATH]", true, str("revision", "revision ID"), str("trash", "trash revision ID"), str("to", "new path for a trash item")),
	)
	return c
}

func readInput(name string, stdin io.Reader) ([]byte, error) {
	if name != "-" {
		f, e := os.Open(name)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		stdin = f
	}
	b, err := io.ReadAll(io.LimitReader(stdin, publish.Limit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > publish.Limit {
		return nil, errors.New("input exceeds 64 MiB")
	}
	return b, nil
}

func buildRequest(c *u.Command) (kb.Request, error) {
	p, n := c.Args().First(), c.Args().Len()
	q := kb.Request{Action: c.Name, Path: p, RootID: c.String("root-id"), ID: c.String("id"), Actor: c.String("actor")}
	if !remote.ValidName(c.String("remote")) {
		return q, errors.New("a named --remote is required")
	}
	for _, flag := range []string{"root", "depth", "glob", "hidden", "gitignore"} {
		if c.IsSet(flag) {
			return q, fmt.Errorf("--%s is local only", flag)
		}
	}
	for _, flag := range []string{"file", "root-id", "expect", "revision", "trash", "id", "actor", "plan", "to"} {
		if c.IsSet(flag) && c.String(flag) == "" && !(c.Name == "list" && flag == "trash") {
			return q, fmt.Errorf("--%s needs a value", flag)
		}
	}
	invalid := fmt.Errorf("expected %s %s with valid options", c.Name, c.ArgsUsage)
	switch c.Name {
	case "check", "log", "rules":
		if n > 1 {
			return q, invalid
		}
	case "list":
		if n != 0 || c.Bool("tree") || c.IsSet("recent") {
			return q, invalid
		}
		q.Action = "trash"
	case "read":
		if n != 1 || c.IsSet("section") || c.IsSet("lines") {
			return q, invalid
		}
		q.Action = "revision"
		q.Revision = c.String("revision")
	case "inspect":
		if n != 1 {
			return q, invalid
		}
	default:
		q.Action = "apply"
		q.Path = ""
		q.Plan = c.String("plan")
		q.DryRun = c.Bool("dry-run")
		q.Strict = c.Bool("strict")
		item := kb.Input{Action: c.Name, Path: p, Expect: c.String("expect")}
		if c.Name != "restore" && c.Name != "move" && n != 1 {
			return q, invalid
		}
		switch c.Name {
		case "write":
			if c.Bool("stdin") == c.IsSet("file") {
				return q, errors.New("choose --stdin or --file")
			}
			item.Action = "update"
			if c.Bool("create") {
				item.Action = "create"
			}
			empty := ""
			item.Content = &empty
			q.Changes = []kb.Input{item}
			if e := q.Validate(); e != nil {
				return q, e
			}
			name := c.String("file")
			if c.Bool("stdin") {
				name = "-"
			}
			data, e := readInput(name, c.Root().Reader)
			if e != nil {
				return q, e
			}
			if !utf8.Valid(data) {
				return q, errors.New("invalid UTF-8")
			}
			text := string(data)
			item.Content = &text
		case "move":
			if n != 2 {
				return q, invalid
			}
			item.To = c.Args().Get(1)
		case "restore":
			item.Revision, item.Trash, item.To = c.String("revision"), c.String("trash"), c.String("to")
			if item.Trash == "" && n != 1 || item.Trash != "" && n != 0 {
				return q, invalid
			}
		case "apply":
			if p == "" {
				return q, invalid
			}
			data, e := readInput(p, c.Root().Reader)
			if e != nil {
				return q, e
			}
			var manifest struct {
				Changes []kb.Input `json:"changes"`
			}
			if e = kb.Decode(data, &manifest); e != nil {
				return q, e
			}
			q.Changes = manifest.Changes
			return q, q.Validate()
		}
		q.Changes = []kb.Input{item}
	}
	return q, q.Validate()
}

func manageKB(ctx context.Context, c *u.Command) error {
	q, err := buildRequest(c)
	if err != nil {
		return err
	}
	client, err := remote.Open(c.String("remote"))
	if err != nil {
		return err
	}
	var result map[string]any
	if err = client.JSON(ctx, "POST", "/api/kb", q, &result); err != nil {
		return err
	}
	if q.Action == "rules" || q.Action == "revision" {
		content, ok := result["content"].(string)
		if !ok {
			return errors.New("invalid content response")
		}
		if c.String("format") != "json" {
			_, e := io.WriteString(c.Root().Writer, content)
			return e
		}
	}
	if q.Action == "inspect" {
		result["url"] = client.Link(q.Path, "")
	}
	if q.Action == "apply" && (!q.DryRun && result["verified"] != true || result["dryRun"] != q.DryRun && result["replayed"] != true) {
		return errors.New("unverified operation response")
	}
	return output(c, result)
}

func remoteCheck(ctx context.Context, c *u.Command) error {
	for _, flag := range []string{"list-rules", "explain", "changed", "since", "fix", "dry-run"} {
		if c.IsSet(flag) {
			return fmt.Errorf("--%s is local only", flag)
		}
	}
	q, err := buildRequest(c)
	if err != nil {
		return err
	}
	q.Enable, q.Disable = c.StringSlice("enable"), c.StringSlice("disable")
	if _, err = check.Rules(q.Enable, q.Disable, ""); err != nil {
		return err
	}
	client, err := remote.Open(c.String("remote"))
	if err != nil {
		return err
	}
	var result check.Result
	if err = client.JSON(ctx, "POST", "/api/kb", q, &result); err != nil {
		return err
	}
	if result.Diagnostics == nil {
		return errors.New("invalid check response")
	}
	if err = check.WriteReport(c.Root().Writer, result, check.Format(c.String("format"))); err != nil {
		return err
	}
	if result.Errors != 0 || c.Bool("strict") && result.Warnings != 0 {
		return errCheckFailure
	}
	return nil
}
