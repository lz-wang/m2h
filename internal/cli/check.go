package cli

import (
	"context"
	"errors"
	"fmt"

	urfavecli "github.com/urfave/cli/v3"

	"github.com/lz-wang/m2h/internal/check"
)

func checkCommand() *urfavecli.Command {
	return &urfavecli.Command{
		Name:         "check",
		Usage:        "check Markdown documents for problems",
		ArgsUsage:    "[file|directory]",
		Flags:        checkFlags(),
		Action:       checkAction,
		OnUsageError: normalizeUsageError,
	}
}

// checkFlags returns the document-scope and reporting options for the check
// subcommand. --glob, --depth, --gitignore and --hidden mirror the root serve
// command's flags so "m2h docs" and "m2h check docs" always see the same
// document scope, while --enable/--disable select which rules run: the
// defaults, widened by --enable and narrowed by --disable (which wins).
func checkFlags() []urfavecli.Flag {
	return []urfavecli.Flag{
		globFlag(), depthFlag(), formatFlag(), str("remote", "check a remote directory"), str("root-id", "persistent remote root ID"),
		&urfavecli.BoolFlag{Name: "strict", Usage: "treat warnings as failures", Local: true},
		&urfavecli.StringSliceFlag{
			Name:  "enable",
			Usage: `enable additional check rules (comma-separated; "all" addresses every rule)`,
			Local: true,
		},
		&urfavecli.StringSliceFlag{
			Name:  "disable",
			Usage: `disable check rules, overriding --enable (comma-separated; "all" addresses every rule)`,
			Local: true,
		},
		ignoreFlag(), hiddenFlag(),
		toggle("list-rules", "list rules and effective settings"), str("explain", "explain one rule ID"),
		toggle("changed", "check working tree changes and affected documents"), str("since", "compare the working tree to a Git commit"),
		toggle("fix", "apply safe fixes and recheck"), dryRunFlag(),
	}
}

var runCheck = check.Run

var errCheckFailure = errors.New("check found issues")

// IsCheckFailure reports whether err represents a completed check whose
// diagnostics require a non-zero process exit. The report already contains
// the details, so the process entrypoint must not print this internal signal.
func IsCheckFailure(err error) bool {
	return errors.Is(err, errCheckFailure)
}

func checkAction(ctx context.Context, command *urfavecli.Command) error {
	if command.Args().Len() == 0 && command.NumFlags() == 0 {
		return urfavecli.ShowCommandHelp(ctx, command.Root(), command.Name)
	}
	if command.IsSet("remote") {
		return remoteCheck(ctx, command)
	}
	if command.IsSet("root-id") {
		return errors.New("--root-id requires --remote")
	}
	if command.IsSet("explain") || command.Bool("list-rules") {
		if command.Args().Len() != 0 || command.IsSet("explain") && (command.Bool("list-rules") || command.String("explain") == "") {
			return errors.New("use --list-rules or --explain ID without a path")
		}
		for _, flag := range []string{"glob", "depth", "gitignore", "hidden", "strict", "fix", "dry-run", "changed", "since"} {
			if command.IsSet(flag) {
				return fmt.Errorf("--%s is not valid in rule queries", flag)
			}
		}
		rules, err := check.Rules(command.StringSlice("enable"), command.StringSlice("disable"), command.String("explain"))
		if err != nil {
			return err
		}
		if command.String("format") == "json" {
			return output(command, rules)
		}
		for _, r := range rules {
			fmt.Fprintf(command.Root().Writer, "%s\t%s\tenabled=%t\t%s\n", r.ID, r.Severity, r.Enabled, r.Description)
			if command.IsSet("explain") {
				fmt.Fprintf(command.Root().Writer, "%s\nExample: %q\n", r.Suggestion, r.Example)
			}
		}
		return nil
	}
	if command.Bool("dry-run") && !command.Bool("fix") {
		return errors.New("--dry-run requires --fix")
	}
	if command.IsSet("since") && command.String("since") == "" {
		return errors.New("--since requires a revision")
	}
	if command.Args().Len() != 1 {
		return fmt.Errorf("Error: requires exactly one file or directory")
	}
	result, err := runCheck(ctx, check.Options{
		Input: command.Args().First(), Changed: command.Bool("changed"), Since: command.String("since"), Fix: command.Bool("fix"), DryRun: command.Bool("dry-run"),
		Pattern:      command.String("glob"),
		Depth:        command.Int("depth"),
		Gitignore:    command.Bool("gitignore"),
		Hidden:       command.Bool("hidden"),
		EnableRules:  command.StringSlice("enable"),
		DisableRules: command.StringSlice("disable"),
	})
	if err != nil {
		return fmt.Errorf("Error: %w", err)
	}
	if err := check.WriteReport(command.Root().Writer, result, check.Format(command.String("format"))); err != nil {
		return fmt.Errorf("Error: %w", err)
	}
	if result.Errors > 0 || (command.Bool("strict") && result.Warnings > 0) {
		return errCheckFailure
	}
	return nil
}

func globFlag() urfavecli.Flag {
	return &urfavecli.StringFlag{Name: "glob", Usage: "match Markdown paths with a doublestar glob", Local: true}
}

func depthFlag() urfavecli.Flag {
	return &urfavecli.IntFlag{
		Name:    "depth",
		Aliases: []string{"d"},
		Value:   defaultDepth,
		Usage:   "maximum directory recursion depth",
		Local:   true,
		Validator: func(value int) error {
			if value < 0 {
				return fmt.Errorf("Error: --depth must be zero or greater")
			}
			return nil
		},
	}
}

func formatFlag() urfavecli.Flag {
	return &urfavecli.StringFlag{
		Name:             "format",
		Value:            string(check.FormatText),
		Usage:            "output format: text or json",
		ValidateDefaults: true,
		Local:            true,
		Validator: func(value string) error {
			switch check.Format(value) {
			case check.FormatText, check.FormatJSON:
				return nil
			default:
				return fmt.Errorf("Error: --format must be text or json")
			}
		},
	}
}

func ignoreFlag() urfavecli.Flag {
	return &urfavecli.BoolWithInverseFlag{Name: "gitignore", Value: true, Usage: "respect .gitignore files within directory roots", Local: true}
}

func hiddenFlag() urfavecli.Flag {
	return &urfavecli.BoolWithInverseFlag{Name: "hidden", Value: false, Usage: "include hidden files and directories", Local: true}
}
