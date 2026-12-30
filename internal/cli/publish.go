package cli

import (
	"context"
	"errors"

	u "github.com/urfave/cli/v3"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/publish"
	"github.com/lz-wang/m2h/internal/remote"
)

func publishCommand() *u.Command {
	return leaf("publish", "publish Markdown and its assets", "[PATH]", publishAction,
		str("root", "local document directory (required)"), str("remote", "named destination (required)"), str("root-id", "persistent remote root ID"),
		str("expect", "explicit base hash for one document"), globFlag(), depthFlag(), ignoreFlag(), dryRunFlag())
}

func publishAction(ctx context.Context, c *u.Command) error {
	p := c.Args().First()
	if c.Args().Len() > 1 || c.String("root") == "" || !remote.ValidName(c.String("remote")) {
		return errors.New("publish requires --root DIR --remote NAME and at most one path")
	}
	if c.Args().Len() == 1 {
		if clean, err := files.CleanRelativePath(p); err != nil || clean != p {
			return errors.New("invalid publication path")
		}
	}
	if err := publish.ValidateExpectation(p, c.String("expect")); err != nil {
		return err
	}
	if err := files.ValidateDiscoverOptions(localOptions(c)); err != nil {
		return err
	}
	client, err := remote.Open(c.String("remote"))
	if err != nil {
		return err
	}
	result, err := publish.Run(ctx, client, publish.Options{
		Check:  check.Options{Input: c.String("root"), Depth: c.Int("depth"), Pattern: c.String("glob"), Gitignore: c.Bool("gitignore")},
		Target: p, RootID: c.String("root-id"), Expect: c.String("expect"), DryRun: c.Bool("dry-run")})
	if err != nil {
		return err
	}
	return output(c, result)
}
