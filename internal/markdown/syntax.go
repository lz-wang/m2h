package markdown

// Syntax lists the named formats and extensions exposed for capability discovery.
func Syntax() []string {
	return []string{"gfm", "frontmatter", "math", "mermaid", "timeline", "badge", "keys", "critic", "tabs", "footnotes", "definition-list", "superscript", "raw-html"}
}
