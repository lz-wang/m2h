package check

import "fmt"

// RuleDefinition is the static metadata of one check rule: its stable id, the
// severity its diagnostics carry and whether it runs without being named on
// the command line. Message texts stay at the emission sites — a message
// describes the individual finding ("heading level jumps from H1 to H4"), not
// the rule — so this registry only holds data every finding of the rule
// shares.
type RuleDefinition struct {
	ID             string   `json:"id"`
	Severity       Severity `json:"severity"`
	DefaultEnabled bool     `json:"defaultEnabled"`
	Enabled        bool     `json:"enabled"`
	Description    string   `json:"description"`
	Example        string   `json:"example"`
	Suggestion     string   `json:"suggestion"`
	Fixable        bool     `json:"fixable"`
}

// ruleDefinitions lists every rule the checker knows. Rule ids are the stable
// contract CI and tooling consume and are never renamed; new rules join the
// list in the order they should surface in documentation.
var ruleDefinitions = []RuleDefinition{
	{ID: RuleFrontMatterInvalid, Severity: SeverityError, DefaultEnabled: true, Description: "Frontmatter YAML 无法解析（未闭合序列），文档完全不可渲染", Suggestion: "修复 YAML 缩进、引号和括号", Example: "---\ntitle: [\n---"},
	{ID: RuleLocalTargetMissing, Severity: SeverityError, DefaultEnabled: true, Description: "图片引用的本地文件不存在", Suggestion: "核对文件名、大小写和相对路径", Example: "![logo](missing.png)"},
	{ID: RuleLocalTargetNotRegular, Severity: SeverityError, DefaultEnabled: true, Description: "链接指向目录而不是普通文件", Suggestion: "确认目标类型，图片必须指向文件，目录链接要有可见入口", Example: "![logo](images/)"},
	{ID: RuleLocalTargetOutsideRoot, Severity: SeverityError, DefaultEnabled: true, Description: "连续 `../` 越出文档根目录", Suggestion: "核对输入根和路径，不绕过根目录边界", Example: "[file](../../outside.md)"},
	{ID: RuleMarkdownTargetNotServed, Severity: SeverityError, DefaultEnabled: true, Description: "单文件模式下引用相邻文档（文件存在但不被服务）", Suggestion: "文件存在但当前模式不可访问，复核单文件模式和目录过滤条件", Example: "[page](excluded.md)"},
	{ID: RuleAnchorMissing, Severity: SeverityError, DefaultEnabled: true, Description: "页内锚点指向不存在的标题", Suggestion: "对照目标文档的实际标题和锚点", Example: "[sec](#missing)"},
	{ID: RuleReferenceUndefined, Severity: SeverityError, DefaultEnabled: true, Description: "`[text][label]` 引用了不存在的 reference 定义", Suggestion: "补充已核实的链接定义或修正标签", Example: "[text][missing]"},
	{ID: RuleFootnoteUndefined, Severity: SeverityError, DefaultEnabled: true, Description: "`[^label]` 脚注标记没有定义", Suggestion: "对齐脚注标记和定义", Example: "[^missing]"},
	{ID: RuleFootnoteEmpty, Severity: SeverityError, DefaultEnabled: true, Description: "脚注定义没有任何内容", Suggestion: "从来源补齐脚注内容", Example: "[^id]:"},
	{ID: RuleTableColumnMismatch, Severity: SeverityError, DefaultEnabled: true, Description: "表格数据行列数多于分隔行（渲染时被截断）", Suggestion: "检查多余列及未转义的竖线，防止丢失数据", Example: "|a|\n|---|\n|1|2|"},
	{ID: RuleHTMLCommentUnclosed, Severity: SeverityError, DefaultEnabled: true, Description: "`<!--` 未闭合，其后内容整体渲染为注释", Suggestion: "核实隐藏范围并闭合注释", Example: "<!-- open"},
	{ID: RuleLinkReversed, Severity: SeverityError, DefaultEnabled: true, Description: "高置信度反转链接写法 `(text)[url]`", Suggestion: "改为 `[文字](目标)`", Example: "(title)[page.md]"},
	{ID: RuleImageAltEmpty, Severity: SeverityWarning, DefaultEnabled: true, Description: "图片没有 alt 文本", Suggestion: "为有信息的图片补充替代文本", Example: "![](image.png)"},
	{ID: RuleDocumentMultipleH1, Severity: SeverityWarning, DefaultEnabled: true, Description: "一个文档包含多个 H1", Suggestion: "确认主标题，调整次级章节", Example: "# One\n# Two"},
	{ID: RuleHeadingLevelSkip, Severity: SeverityWarning, DefaultEnabled: true, Description: "标题层级从 H1 直接跳到 H4", Suggestion: "按上下级关系补齐层级", Example: "# H1\n### H3"},
	{ID: RuleHeadingDuplicate, Severity: SeverityWarning, DefaultEnabled: true, Description: "同一父章节下重复的\"安装\"标题", Suggestion: "区分同级标题并复查入站锚点", Example: "## Same\n## Same"},
	{ID: RuleCodeFenceLanguageMissing, Severity: SeverityWarning, DefaultEnabled: true, Description: "fenced code 未指定语言", Suggestion: "补语言标识，纯文本用 `text`", Example: "```\ncode\n```"},
	{ID: RuleFrontMatterDateInvalid, Severity: SeverityWarning, DefaultEnabled: true, Description: "Frontmatter 日期字段写了不存在的日期（2 月 30 日）", Suggestion: "核对实际日期和格式", Example: "update_date: 2026-02-30"},
	{ID: RuleLinkEmptyDestination, Severity: SeverityWarning, DefaultEnabled: true, Description: "链接 destination 为空（顺带演示与 `image.alt-empty` 独立报告）", Suggestion: "核实链接地址，未知时报告", Example: "[title]()"},
	{ID: RuleReferenceUnused, Severity: SeverityWarning, DefaultEnabled: true, Description: "定义了但从未使用的 reference", Suggestion: "核对是否遗漏链接引用", Example: "[unused]: link.md"},
	{ID: RuleFootnoteUnused, Severity: SeverityWarning, DefaultEnabled: true, Description: "有内容但从未被引用的脚注", Suggestion: "核对是否遗漏脚注引用", Example: "[^unused]: text"},

	{ID: RuleFrontMatterTitleMismatch, Severity: SeverityWarning, DefaultEnabled: true, Description: "有效 title 与首个 H1 的内容不一致", Suggestion: "核对展示标题与首个 H1", Example: "---\ntitle: A\n---\n# B"},
	{ID: RuleFrontMatterTagsCount, Severity: SeverityWarning, DefaultEnabled: true, Description: "存在 tags 字段，但规范化后的标签数量不在 1–5 之间", Suggestion: "检查规范化后是否有 1–5 个标签", Example: "tags: []"},
	{ID: RuleDocumentTrailingBlankLines, Severity: SeverityWarning, DefaultEnabled: true, Description: "缺少结束换行或结尾存在额外空白行", Suggestion: "文件末尾保留一个换行", Example: "text\n\n", Fixable: true},

	// Document integrity: source-level defects that make the whole file
	// unreliable, reported before or alongside the parsed-document rules.
	{ID: RuleHTMLBlockBlankAfter, Severity: SeverityWarning, DefaultEnabled: true, Description: "Type 6/7 HTML 块的顶层元素闭合后，非空正文未用空行分隔，仍留在原始 HTML 块内", Suggestion: "在 HTML 块与后续正文之间加空行", Example: "<div>\n</div>\n# title"},
	{ID: RuleCodeFenceUnclosed, Severity: SeverityError, DefaultEnabled: true, Description: "代码围栏缺少显式关闭行，被解析器隐式终止到文档末尾或容器边界", Suggestion: "在代码实际结束位置补匹配的围栏", Example: "```go\npackage main"},
	{ID: RuleDocumentMergeConflict, Severity: SeverityError, DefaultEnabled: true, Description: "文件残留未解决的 Git 冲突标记（`<<<<<<<` … `>>>>>>>`）", Suggestion: "对照双方内容解决冲突，不能只删除标记", Example: "<<<<<<< HEAD\nA\n=======\nB\n>>>>>>> change"},
	{ID: RuleDocumentInvalidUTF8, Severity: SeverityError, DefaultEnabled: true, Description: "文件包含非法 UTF-8 字节序列（演示文件仅说明规则与复现步骤）", Suggestion: "保留原件，确认源编码后转为 UTF-8", Example: "0xff"},

	// Opt-in quality rules: false-positive-prone by nature, so they run only
	// when named by --enable.
	{ID: RuleSectionEmpty, Severity: SeverityWarning, DefaultEnabled: false, Description: "标题与下一标题之间没有任何渲染内容（`<hr>` 计为内容）", Suggestion: "核对空章节的用途，补充内容或合并", Example: "## Empty\n## Next"},
	{ID: RuleLinkTextNondescriptive, Severity: SeverityWarning, DefaultEnabled: false, Description: "链接文本为 `click here` / `点击这里` 等无信息短语", Suggestion: "用目标名称代替“点击这里”", Example: "[click here](guide.md)"},
	{ID: RuleUnicodeMojibake, Severity: SeverityWarning, DefaultEnabled: false, Description: "`CafÃ©`、`Itâ€™s` 等多字符错误编码签名", Suggestion: "对照原文排查乱码", Example: "CafÃ©"},
	{ID: RuleUnicodeInvisibleCharacter, Severity: SeverityWarning, DefaultEnabled: false, Description: "行首零宽空格（U+200B）等可疑不可见字符", Suggestion: "检查不可见字符，保留语言和表情所需的字符", Example: "a\\u200Bb"},
}

// ruleAll is the special rule name that addresses every known rule, so
// "--enable all" widens the run and "--enable all --disable foo" narrows
// it. Disable always wins, so "--disable all --enable foo" runs nothing.
const ruleAll = "all"

// RuleSet is the resolved selection of rules one check run executes.
type RuleSet struct {
	enabled map[string]struct{}
}

// NewRuleSet resolves the rule selection for one run: the default rules, plus
// the rules named by enable, minus the rules named by disable — disable always
// wins. An unknown name fails here, before any file is read, because a typo
// silently changing what a CI run checks is worse than a stopped run.
func NewRuleSet(enable []string, disable []string) (RuleSet, error) {
	set := DefaultRuleSet()
	for _, name := range enable {
		if err := set.add(name); err != nil {
			return RuleSet{}, err
		}
	}
	for _, name := range disable {
		if err := set.remove(name); err != nil {
			return RuleSet{}, err
		}
	}
	return set, nil
}

// DefaultRuleSet selects every rule whose definition is enabled by default.
func DefaultRuleSet() RuleSet {
	enabled := make(map[string]struct{}, len(ruleDefinitions))
	for _, definition := range ruleDefinitions {
		if definition.DefaultEnabled {
			enabled[definition.ID] = struct{}{}
		}
	}
	return RuleSet{enabled: enabled}
}

// Enabled reports whether the rule should run.
func (set RuleSet) Enabled(rule string) bool {
	_, ok := set.enabled[rule]
	return ok
}

// NeedsReferenceWalk reports whether any enabled rule inspects individual
// Markdown references. The walk covers both cheap per-reference warnings and
// target rules; it can run without constructing a filesystem resolver.
func (set RuleSet) NeedsReferenceWalk() bool {
	return set.Enabled(RuleImageAltEmpty) ||
		set.Enabled(RuleLinkEmptyDestination) ||
		set.NeedsTargetResolution()
}

// NeedsTargetResolution reports whether any enabled rule resolves a
// reference destination against document scope, anchors or the filesystem.
// Keeping this narrower than NeedsReferenceWalk guarantees that leaving only
// image.alt-empty/link.empty-destination enabled performs no target I/O.
func (set RuleSet) NeedsTargetResolution() bool {
	return set.Enabled(RuleAnchorMissing) ||
		set.Enabled(RuleLocalTargetMissing) ||
		set.Enabled(RuleLocalTargetNotRegular) ||
		set.Enabled(RuleLocalTargetOutsideRoot) ||
		set.Enabled(RuleMarkdownTargetNotServed)
}

// add enables one named rule, or every rule for the special name "all".
func (set *RuleSet) add(name string) error {
	if name == ruleAll {
		for _, definition := range ruleDefinitions {
			set.enabled[definition.ID] = struct{}{}
		}
		return nil
	}
	if _, ok := ruleDefinition(name); !ok {
		return unknownRuleError(name)
	}
	set.enabled[name] = struct{}{}
	return nil
}

// remove disables one named rule, or every rule for the special name "all".
func (set *RuleSet) remove(name string) error {
	if name == ruleAll {
		clear(set.enabled)
		return nil
	}
	if _, ok := ruleDefinition(name); !ok {
		return unknownRuleError(name)
	}
	delete(set.enabled, name)
	return nil
}

// ruleDefinition looks one rule up by id.
func ruleDefinition(id string) (RuleDefinition, bool) {
	for _, definition := range ruleDefinitions {
		if definition.ID == id {
			return definition, true
		}
	}
	return RuleDefinition{}, false
}

// unknownRuleError names the rule the registry does not know, unprefixed, so
// the CLI renders it exactly as `unknown check rule "foo.bar"` — the rule name
// is the actionable part of the message.
func unknownRuleError(name string) error {
	return fmt.Errorf("unknown check rule %q", name)
}

// Rules returns copies so a query cannot mutate the process-wide defaults.
func Rules(enable, disable []string, explain string) ([]RuleDefinition, error) {
	set, err := NewRuleSet(enable, disable)
	if err != nil {
		return nil, err
	}
	result := []RuleDefinition{}
	for _, d := range ruleDefinitions {
		if explain != "" && d.ID != explain {
			continue
		}
		d.Enabled = set.Enabled(d.ID)
		result = append(result, d)
	}
	if len(result) == 0 {
		return nil, unknownRuleError(explain)
	}
	return result, nil
}
