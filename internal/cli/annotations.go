package cli

import (
	"context"
	"errors"
	"net/url"

	"github.com/lz-wang/m2h/internal/remote"
	u "github.com/urfave/cli/v3"
)

func annotationsCommand() *u.Command {
	server := func() u.Flag { return str("remote", "named server") }
	return group("annotations", "read or resolve feedback",
		leaf("list", "list comments and highlights", "[PATH]", annotationsAction, server(), str("status", "open or resolved")),
		leaf("resolve", "mark feedback resolved", "ID", annotationsAction, server(), dryRunFlag()),
		leaf("reopen", "return feedback to open", "ID", annotationsAction, server(), dryRunFlag()))
}
func annotationsAction(ctx context.Context, c *u.Command) error {
	name, p := c.String("remote"), c.Args().First()
	if !remote.ValidName(name) {
		return errors.New("specify --remote NAME")
	}
	path := "/api/feedback"
	if c.Name == "list" {
		status := c.String("status")
		query := url.Values{}
		if c.Args().Len() > 1 || status != "" && status != "open" && status != "resolved" {
			return errors.New("expected [PATH] and --status open|resolved")
		}
		if c.Args().Len() == 1 {
			if err := validatePath(p); err != nil {
				return err
			}
			query.Set("path", p)
		}
		if status != "" {
			query.Set("status", status)
		}
		if len(query) > 0 {
			path += "?" + query.Encode()
		}
	} else {
		if c.Args().Len() != 1 || !remote.ValidName(p) {
			return errors.New("expected an annotation ID")
		}
		path += "/" + p
	}
	client, err := remote.Open(name)
	if err != nil {
		return err
	}
	var data map[string]any
	if err = client.JSON(ctx, "GET", path, nil, &data); err != nil {
		return err
	}
	if c.Name != "list" {
		status := "resolved"
		if c.Name == "reopen" {
			status = "open"
		}
		if c.Bool("dry-run") {
			return output(c, map[string]any{"id": p, "status": status, "previous": data["status"], "dryRun": true})
		}
		body := map[string]any{"status": status, "updatedAt": data["updatedAt"]}
		data = nil
		if err = client.JSON(ctx, "PATCH", path, body, &data); err != nil {
			return err
		}
	}
	return output(c, data)
}
