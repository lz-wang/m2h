package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	u "github.com/urfave/cli/v3"

	"github.com/lz-wang/m2h/internal/check"
	"github.com/lz-wang/m2h/internal/files"
	"github.com/lz-wang/m2h/internal/remote"
	"github.com/lz-wang/m2h/internal/workspace"
)

func str(name, usage string) u.Flag { return &u.StringFlag{Name: name, Usage: usage, Local: true} }

func toggle(name, usage string) u.Flag { return &u.BoolFlag{Name: name, Usage: usage, Local: true} }

func group(name, usage string, children ...*u.Command) *u.Command {
	return &u.Command{Name: name, Usage: usage, Commands: children, OnUsageError: normalizeUsageError, Action: func(ctx context.Context, c *u.Command) error {
		if c.Args().Len() > 0 {
			return fmt.Errorf("unknown %s subcommand %q", c.Name, c.Args().First())
		}
		return u.ShowCommandHelp(ctx, c.Lineage()[1], c.Name)
	}}
}

func leaf(name, usage, args string, action u.ActionFunc, flags ...u.Flag) *u.Command {
	return &u.Command{Name: name, Usage: usage, ArgsUsage: args, Flags: append(flags, formatFlag()), Action: action, OnUsageError: normalizeUsageError}
}

func remoteCommand() *u.Command {
	return group("remote", "manage named m2h servers",
		leaf("list", "list configured servers", "", manageRemote),
		leaf("add", "save a server URL and optional token variable", "NAME URL", manageRemote, str("token-env", "environment variable containing the token"), dryRunFlag()),
		leaf("remove", "remove a profile", "NAME", manageRemote, dryRunFlag()),
		leaf("status", "check connection, version and access", "NAME", manageRemote))
}

func manageRemote(ctx context.Context, c *u.Command) error {
	name := c.Args().First()
	count := map[string]int{"list": 0, "add": 2, "remove": 1, "status": 1}[c.Name]
	if c.Args().Len() != count || count > 0 && !remote.ValidName(name) {
		return fmt.Errorf("usage: m2h remote %s %s", c.Name, c.ArgsUsage)
	}
	var profile remote.Profile
	if c.Name == "add" {
		profile = remote.Profile{URL: strings.TrimRight(c.Args().Get(1), "/"), TokenEnv: c.String("token-env")}
		if err := remote.Validate(profile); err != nil {
			return err
		}
	}
	if c.Name == "status" {
		client, err := remote.Open(name)
		if err != nil {
			return err
		}
		status, err := client.Status(ctx)
		if err != nil {
			return err
		}
		return output(c, status)
	}
	profiles, err := remote.Load()
	if err != nil {
		return err
	}
	if c.Name == "list" {
		return output(c, profiles)
	}
	_, exists := profiles[name]
	if c.Name == "add" {
		if exists {
			return fmt.Errorf("remote %q already exists", name)
		}
		profiles[name] = profile
	} else {
		if !exists {
			return fmt.Errorf("unknown remote %q", name)
		}
		delete(profiles, name)
	}
	if !c.Bool("dry-run") {
		if err = remote.Save("remotes.json", profiles); err != nil {
			return err
		}
	}
	return output(c, map[string]any{"action": c.Name, "name": name, "dryRun": c.Bool("dry-run")})
}

func sourceFlags() []u.Flag {
	return []u.Flag{&u.StringFlag{Name: "root", Value: ".", Usage: "local document directory", Local: true}, str("remote", "named server"), globFlag(), depthFlag(), hiddenFlag(), ignoreFlag()}
}

func kbCommand() *u.Command {
	query := func(name, usage, args string, flags ...u.Flag) *u.Command {
		return leaf(name, usage, args, queryKB, append(sourceFlags(), flags...)...)
	}
	return addManagement(group("kb", "query and maintain documents and feedback", annotationsCommand(),
		leaf("refs", "analyze document references", "[PATH]", refsAction, append(sourceFlags(), toggle("orphans", "documents without incoming links"), toggle("incoming", "incoming links"), toggle("outgoing", "outgoing links"), toggle("impact", "transitive dependencies on this target"))...),
		query("list", "list documents or recent changes", "", toggle("tree", "print a directory tree"), str("recent", "created or updated"), toggle("assets", "list attachments"), toggle("unused", "only unreferenced attachments"), toggle("trash", "list deleted documents"), str("root-id", "persistent remote root ID")),
		query("search", "search Markdown text", "QUERY", &u.IntFlag{Name: "limit", Value: 50, Usage: "maximum results (1–50)", Local: true}),
		query("read", "read Markdown with original line endings", "PATH", str("section", "heading ID"), str("lines", "inclusive START:END"), str("revision", "read historical content"), str("root-id", "persistent remote root ID")),
		query("inspect", "extract document structure and dependencies", "PATH", str("fields", "comma-separated result fields"), toggle("related", "include revision, annotations and incoming references"), str("root-id", "persistent remote root ID"))))
}

func localOptions(c *u.Command) files.DiscoverOptions {
	return files.DiscoverOptions{Depth: c.Int("depth"), SkipHidden: !c.Bool("hidden"), Pattern: c.String("glob")}
}

func openSource(c *u.Command) (workspace.Source, error) {
	if c.IsSet("remote") {
		if !remote.ValidName(c.String("remote")) {
			return nil, errors.New("invalid remote name")
		}
		for _, flag := range []string{"root", "glob", "depth", "hidden", "gitignore"} {
			if c.IsSet(flag) {
				return nil, fmt.Errorf("--%s cannot accompany --remote", flag)
			}
		}
		return remote.Open(c.String("remote"))
	}
	return workspace.Open(c.String("root"), localOptions(c), c.Bool("gitignore"))
}

func validatePath(p string) error {
	if clean, err := files.CleanRelativePath(p); err != nil || clean != p || !files.IsMarkdown(p) {
		return fmt.Errorf("expected a root-relative Markdown path, got %q", p)
	}
	return nil
}

func validateQuery(c *u.Command) error {
	p := c.Args().First()
	if c.Name == "list" {
		kind := c.String("recent")
		if c.Args().Len() != 0 || c.IsSet("recent") && (kind != "created" && kind != "updated" || c.Bool("tree")) {
			return errors.New("list accepts --tree or --recent created|updated")
		}
		return nil
	}
	if c.Args().Len() != 1 {
		return fmt.Errorf("expected one %s", c.ArgsUsage)
	}
	if c.Name == "search" {
		if strings.TrimSpace(p) == "" || utf8.RuneCountInString(p) > 128 || c.Int("limit") < 1 || c.Int("limit") > 50 {
			return errors.New("expected a query of 1–128 characters and a limit of 1–50")
		}
		return nil
	}
	if err := validatePath(p); err != nil {
		return err
	}
	if c.IsSet("section") && (c.IsSet("lines") || c.String("section") == "") {
		return errors.New("choose --section ID or --lines START:END")
	}
	if c.IsSet("lines") {
		_, _, err := workspace.ParseLines(c.String("lines"))
		return err
	}
	if c.IsSet("fields") {
		for _, f := range strings.Split(c.String("fields"), ",") {
			if !slices.Contains([]string{"path", "title", "frontmatter", "headings", "links", "assets", "extensions", "hash", "bytes", "url"}, f) {
				return fmt.Errorf("unknown field %q", f)
			}
		}
	}
	return nil
}

func queryKB(ctx context.Context, c *u.Command) error {
	if err := validateQuery(c); err != nil {
		return err
	}
	if c.Name == "list" && (c.Bool("trash") || c.Bool("assets") || c.Bool("unused")) || c.Name == "read" && c.IsSet("revision") || c.Name == "inspect" && c.Bool("related") {
		if c.IsSet("fields") {
			return errors.New("--related includes all fields")
		}
		return manageKB(ctx, c)
	}
	if c.IsSet("root-id") {
		return errors.New("--root-id requires --assets, --trash, --revision or --related")
	}
	src, err := openSource(c)
	if err != nil {
		return err
	}
	p := c.Args().First()
	machine := c.String("format") == "json"
	w := c.Root().Writer
	switch c.Name {
	case "list":
		if kind := c.String("recent"); kind != "" {
			entries, err := src.Recent(ctx, kind)
			if err != nil {
				return err
			}
			if machine {
				return output(c, map[string]any{kind: entries})
			}
			for _, d := range entries {
				fmt.Fprintf(w, "%s\t%s\t%s\n", d.Date, d.Path, d.Title)
			}
			return nil
		}
		paths, err := src.List(ctx)
		if err != nil {
			return err
		}
		if c.Bool("tree") {
			tree := map[string]any{}
			seen := map[string]bool{}
			for _, p := range paths {
				node := tree
				parts := strings.Split(p, "/")
				for i, s := range parts {
					k := strings.Join(parts[:i+1], "/")
					dir := i < len(parts)-1
					if !seen[k] {
						seen[k] = true
						label := s
						node[s] = p
						if dir {
							label += "/"
							node[s] = map[string]any{}
						}
						if !machine {
							fmt.Fprintln(w, strings.Repeat("  ", i)+label)
						}
					}
					if dir {
						child, ok := node[s].(map[string]any)
						if !ok {
							return &remote.Failure{Code: "invalid_response", Message: "conflicting directory and document names"}
						}
						node = child
					}
				}
			}
			if machine {
				return output(c, tree)
			}
			return nil
		}
		if machine {
			return output(c, map[string]any{"files": paths})
		}
		for _, path := range paths {
			fmt.Fprintln(w, path)
		}
		return nil
	case "search":
		hits, err := src.Search(ctx, p)
		if err != nil {
			return err
		}
		hits = hits[:min(len(hits), c.Int("limit"))]
		for i, h := range hits {
			id := ""
			location := h.Path
			if h.Heading != nil {
				id = h.Heading.ID
				location += "#" + id
			}
			hits[i].URL = src.Link(h.Path, id)
			if !machine {
				fmt.Fprintf(w, "%s\t%s\t%s\n", location, h.Title, h.Snippet)
			}
		}
		if machine {
			return output(c, map[string]any{"query": p, "results": hits})
		}
		return nil
	}
	data, err := src.Raw(ctx, p)
	if err != nil {
		return err
	}
	if c.Name == "inspect" {
		doc, err := workspace.Inspect(p, data)
		if err != nil {
			return err
		}
		doc["url"] = src.Link(p, "")
		if fields := c.String("fields"); fields != "" {
			keep := strings.Split(fields, ",")
			for name := range doc {
				if !slices.Contains(keep, name) {
					delete(doc, name)
				}
			}
		}
		return output(c, doc)
	}
	section := c.String("section")
	raw, start, end, err := workspace.Extract(data, section, c.String("lines"))
	if err != nil {
		return err
	}
	if !machine {
		_, err = w.Write(raw)
		return err
	}
	if !utf8.Valid(raw) {
		return errors.New("invalid UTF-8 in Markdown")
	}
	return output(c, map[string]any{"path": p, "hash": workspace.Hash(data), "startLine": start, "endLine": end, "content": string(raw), "url": src.Link(p, section)})
}

func refsAction(ctx context.Context, c *u.Command) error {
	mode := ""
	for _, flag := range []string{"incoming", "outgoing", "impact", "orphans"} {
		if c.Bool(flag) {
			if mode != "" {
				return errors.New("choose only one reference mode")
			}
			mode = flag
		}
	}
	p := c.Args().First()
	if mode == "orphans" {
		if c.Args().Len() != 0 {
			return errors.New("--orphans takes no path")
		}
	} else if clean, err := files.CleanRelativePath(p); err != nil || clean != p || c.Args().Len() != 1 {
		return errors.New("expected one relative path")
	}
	source, err := openSource(c)
	if err != nil {
		return err
	}
	var graph check.Graph
	if client, ok := source.(*remote.Client); ok {
		err = client.JSON(ctx, "GET", "/api/refs", nil, &graph)
	} else {
		_, err = check.Run(ctx, check.Options{Input: c.String("root"), Pattern: c.String("glob"), Depth: c.Int("depth"), Hidden: c.Bool("hidden"), Gitignore: c.Bool("gitignore"), Graph: &graph})
	}
	if err != nil {
		return err
	}
	return output(c, graph.Query(p, mode))
}
