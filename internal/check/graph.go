package check

import (
	"context"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"strings"
)

type Edge struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Line      int    `json:"line"`
	Column    int    `json:"column,omitempty"`
	Fragment  string `json:"fragment,omitempty"`
	Asset     bool   `json:"asset,omitempty"`
	Directory string `json:"-"`
	Canonical string `json:"-"`
}

type Graph struct {
	Documents []string          `json:"documents"`
	Edges     []Edge            `json:"edges"`
	Hashes    map[string]string `json:"-"`
}

func (g Graph) Query(p, mode string) map[string]any {
	var selected []Edge
	incoming := map[string]bool{}
	for _, e := range g.Edges {
		if e.From != e.To {
			incoming[e.To] = true
		}
		if mode != "outgoing" && e.To == p || mode != "incoming" && mode != "impact" && e.From == p {
			selected = append(selected, e)
		}
	}
	if mode == "orphans" {
		docs := []string{}
		for _, name := range g.Documents {
			if !incoming[name] {
				docs = append(docs, name)
			}
		}
		return map[string]any{"orphans": docs}
	}
	if mode == "impact" {
		affected := g.Affected(map[string]bool{p: true})
		docs := []string{}
		for _, d := range g.Documents {
			if d != p && affected[d] {
				docs = append(docs, d)
			}
		}
		return map[string]any{"path": p, "affected": docs, "incoming": append([]Edge{}, selected...)}
	}
	return map[string]any{"path": p, "references": append([]Edge{}, selected...)}
}

// Affected follows reverse edges, including missing targets and directory entry changes.
func (g Graph) Affected(changed map[string]bool) map[string]bool {
	reverse := map[string][]string{}
	for _, e := range g.Edges {
		for _, key := range []string{e.To, e.Directory, e.Canonical} {
			if key != "" {
				reverse[key] = append(reverse[key], e.From)
			}
		}
	}
	seen := map[string]bool{}
	var pending []string
	for name := range changed {
		if path.Base(name) == ".gitignore" {
			for _, d := range g.Documents {
				seen[d] = true
			}
			return seen
		}
		pending = append(pending, name)
		for dir := path.Dir(name); ; dir = path.Dir(dir) {
			if len(reverse[dir]) != 0 {
				pending = append(pending, dir)
			}
			if dir == "." || dir == "/" {
				break
			}
		}
	}
	for len(pending) > 0 {
		n := pending[0]
		pending = pending[1:]
		if !seen[n] {
			seen[n] = true
			pending = append(pending, reverse[n]...)
		}
	}
	return seen
}

func changedFiles(ctx context.Context, root, since string) (map[string]bool, error) {
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s in %q: %w", args[0], root, err)
		}
		return string(out), nil
	}
	rev := since
	if rev == "" {
		rev = "HEAD"
	}
	sha, err := git("rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	var tracked string
	if err != nil {
		if since != "" {
			return nil, fmt.Errorf("unknown commit %q: %w", rev, err)
		}
		tracked, err = git("ls-files", "--cached", "-z", "--", ".")
	} else {
		tracked, err = git("diff", "--relative", "--no-renames", "--name-only", "-z", "--no-ext-diff", strings.TrimSpace(sha), "--", ".")
	}
	if err != nil {
		return nil, err
	}
	untracked, err := git("ls-files", "--others", "--exclude-standard", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	changes := map[string]bool{}
	for _, name := range strings.Split(tracked+untracked, "\x00") {
		if name != "" {
			changes[name] = true
		}
	}
	return changes, nil
}

func (g Graph) filter(result *Result, scope documentScope, changed map[string]bool) {
	affected := g.Affected(changed)
	keep := map[string]bool{}
	for _, doc := range scope.documents {
		if affected[doc.relative] {
			keep[doc.display] = true
		}
	}
	result.Files = len(keep)
	result.Diagnostics = slices.DeleteFunc(result.Diagnostics, func(d Diagnostic) bool { return !keep[d.Path] })
}
