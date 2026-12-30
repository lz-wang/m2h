package cli

import (
	"context"
	"errors"
	"net/url"

	u "github.com/urfave/cli/v3"

	"github.com/lz-wang/m2h/internal/remote"
)

func annotationsCommand() *u.Command {
	revision := func() u.Flag {
		return &u.Int64Flag{Name: "updated-at", Usage: "require this feedback revision in milliseconds", Local: true}
	}
	server := func() u.Flag { return str("remote", "named server") }
	return group("annotations", "read or resolve feedback",
		leaf("list", "list comments and highlights", "[PATH]", annotationsAction, server(), str("status", "open or resolved")),
		leaf("resolve", "mark feedback resolved", "ID", annotationsAction, server(), revision(), dryRunFlag()),
		leaf("reopen", "return feedback to open", "ID", annotationsAction, server(), revision(), dryRunFlag()))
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
		if c.IsSet("updated-at") && c.Int64("updated-at") <= 0 {
			return errors.New("expected positive --updated-at")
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
		if c.IsSet("updated-at") && data["updatedAt"] != float64(c.Int64("updated-at")) {
			return &remote.Failure{Code: "conflict", Message: "feedback changed"}
		}
		if c.Bool("dry-run") {
			return output(c, map[string]any{"id": p, "status": status, "previous": data["status"], "updatedAt": data["updatedAt"], "dryRun": true})
		}
		body := map[string]any{"status": status, "updatedAt": data["updatedAt"]}
		data = nil
		if err = client.JSON(ctx, "PATCH", path, body, &data); err != nil {
			return err
		}
	}
	return output(c, data)
}
