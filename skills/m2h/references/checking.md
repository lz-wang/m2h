---
title: 检查与修复
description: 选择检查范围，按规则定位并复查 Markdown 问题。
tags: [markdown, m2h]
create_date: 2026-12-28
update_date: 2026-12-28
---

# 检查与修复

先确认检查范围和规则集。仅在用户要求修复时修改文档。

## 增量检查与修复

以下功能从 0.35.0 起可用。旧版请检查整个文档根目录，按诊断手动处理。

```bash
m2h check --list-rules --format json
m2h check --explain anchor.missing
m2h kb refs guide.md --root docs --incoming
m2h kb refs --root docs --orphans
m2h check docs --changed
m2h check docs --since HEAD~3
m2h check docs --fix --dry-run --format json
```

`refs` 可选 `--outgoing`、`--incoming`、`--impact`。孤立文档仅表示当前范围内没有其他文档指向它。远程分析需要整个根目录的读取权限。

增量模式以 HEAD 或指定提交为基准，比较当前目录，包含未跟踪且未忽略的文件。仍解析整个工作区，只报告变更及受影响的引用方。忽略规则变化时检查整个目录。

JSON 诊断可包含 `target`、`definitionLine` 和 `suggestion`。仅 `edit` 给出可应用的字节区间，起点从 0 开始，终点不包含在内。获得修改授权后去掉 `--dry-run`。当前仅修复文件末尾换行，写入后重新检查。不要在故意构造的错误样例上批量修复。

## 选择命令

```bash
m2h check README.md
m2h check docs --format json
m2h check docs --depth 8 --glob '**/*.md'
m2h check docs --strict
m2h check docs --enable all
m2h check docs --enable section.empty,unicode.mojibake
```

检查软链接时同时核对别名和实际目标的忽略规则。单文件用于独立文档。跨篇引用按实际浏览的目录根检查。诊断格式为 `路径:行:列: 级别 [规则]: 消息`，批量处理用 JSON。默认有错误时退出码为 1。警告默认不导致失败。`--strict` 使警告也导致失败，`--enable all` 才开启全部规则。`--disable` 优先，不能用 `--disable all` 再开启单条规则。

## 默认错误

| 规则 | 处理 |
| --- | --- |
| `document.invalid-utf8` | 保留原件，确认源编码后转为 UTF-8 |
| `document.merge-conflict` | 对照双方内容解决冲突，不能只删除标记 |
| `frontmatter.invalid` | 修复 YAML 缩进、引号和括号 |
| `code-fence.unclosed` | 在代码实际结束位置补匹配的围栏 |
| `html.comment-unclosed` | 核实隐藏范围并闭合注释 |
| `local-target.missing` | 核对文件名、大小写和相对路径 |
| `local-target.not-regular` | 确认目标类型，图片必须指向文件，目录链接要有可见入口 |
| `local-target.outside-root` | 核对输入根和路径，不绕过根目录边界 |
| `markdown-target.not-served` | 文件存在但当前模式不可访问，复核单文件模式和目录过滤条件 |
| `anchor.missing` | 对照目标文档的实际标题和锚点 |
| `reference.undefined` | 补充已核实的链接定义或修正标签 |
| `footnote.undefined` | 对齐脚注标记和定义 |
| `footnote.empty` | 从来源补齐脚注内容 |
| `table.column-mismatch` | 检查多余列及未转义的竖线，防止丢失数据 |
| `link.reversed` | 改为 `[文字](目标)` |

## 默认警告

| 规则 | 处理 |
| --- | --- |
| `document.multiple-h1` | 确认主标题，调整次级章节 |
| `heading.level-skip` | 按上下级关系补齐层级 |
| `heading.duplicate` | 区分同级标题并复查入站锚点 |
| `frontmatter.title-mismatch` | 核对展示标题与首个 H1 |
| `frontmatter.date-invalid` | 核对实际日期和格式 |
| `frontmatter.tags-count` | 检查规范化后是否有 1–5 个标签 |
| `image.alt-empty` | 为有信息的图片补充替代文本 |
| `link.empty-destination` | 核实链接地址，未知时报告 |
| `code-fence.language-missing` | 补语言标识，纯文本用 `text` |
| `footnote.unused` | 核对是否遗漏脚注引用 |
| `reference.unused` | 核对是否遗漏链接引用 |
| `html.block-blank-after` | 在 HTML 块与后续正文之间加空行 |
| `document.trailing-blank-lines` | 文件末尾保留一个换行 |

## 按需启用的警告

| 规则 | 处理 |
| --- | --- |
| `section.empty` | 核对空章节的用途，补充内容或合并 |
| `link.text-nondescriptive` | 用目标名称代替“点击这里” |
| `unicode.mojibake` | 对照原文排查乱码 |
| `unicode.invisible-character` | 检查不可见字符，保留语言和表情所需的字符 |

## 复查

仅检查时报告位置、规则、影响与建议。授权修复后先处理编码、冲突和解析错误，再处理引用与排版。保留故意构造的反例。对不确定的目标或事实列出待确认项。

按相同参数复查，比较修复前后的诊断。区分原有问题和本次新增问题。没有基线时不要推断归因。检查通过不能证明外部链接可用。
