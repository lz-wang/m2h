<p align="center">
  <img src="web/public/favicon.svg" alt="m2h Logo" width="120" height="120">
</p>

# m2h

[![codecov](https://codecov.io/gh/lz-wang/m2h/graph/badge.svg?token=iNo6LuOlzm)](https://codecov.io/gh/lz-wang/m2h)
[![skills.sh](https://skills.sh/b/lz-wang/m2h)](https://skills.sh/lz-wang/m2h)

`m2h` 是一个支持知识库检索、远程编辑、版本恢复、标注、检查、HTML 导出和增量发布的 Markdown 工具。

## 特性

- 浏览单个 Markdown 文件、目录或多个文档目录。
- 文档首页、文件树筛选、全文搜索与匹配章节跳转。
- 文档目录、明暗主题与正文宽度切换。
- GFM、语法高亮、数学公式、Mermaid、Frontmatter 与扩展语法。
- 可排序表格、代码复制、行号与长代码块折叠。
- 图片与图表全屏查看，支持缩放、拖动和旋转。
- 单个 Markdown 文件导出为 HTML。
- 登录后高亮、评论、定位与导出标注，支持分享给 Agent。
- 检查 Frontmatter、本地引用、锚点与文档结构。

## 安装

### Homebrew

macOS 和 Linux：

```console
brew install lz-wang/tap/m2h
```

升级：

```console
brew upgrade m2h
```

### GitHub Releases

也可以从 [GitHub Releases](https://github.com/lz-wang/m2h/releases/latest)
下载对应平台的预编译版本。

支持：

* Linux amd64 / arm64
* macOS amd64 / arm64
* Windows amd64 / arm64

### 安装 m2h Skill

[m2h Skill](skills/m2h/SKILL.md) 可帮助 Agent 编写 Markdown、选择扩展语法、检索资料、检查文档、导出 HTML、发布文档和处理反馈。执行检查、预览或导出时需另行安装上面的 m2h CLI。

有 Node.js 和 npx 时，使用 [Skills CLI](https://github.com/vercel-labs/skills) 安装。后两条命令用于检查更新和单独更新 m2h Skill。

```sh
npx skills add lz-wang/m2h --skill m2h
npx skills check m2h
npx skills update m2h
```

安装后请核对 [CLI 版本和更新方式](skills/m2h/references/installation.md)。需要固定版本时，选择对应的 Git 标签，复制完整的 `skills/m2h/` 目录。

也可从 [m2h 源码](https://github.com/lz-wang/m2h) 根目录运行对应命令。以下命令适用于 macOS 和 Linux，安装到当前用户目录。目标已存在时先核对本地修改，再决定是否替换。

[Codex](https://developers.openai.com/codex/skills/) 安装后在新会话中输入 `$m2h 检查 docs 目录`。

```bash
mkdir -p "$HOME/.agents/skills"
test -e "$HOME/.agents/skills/m2h" || cp -R skills/m2h "$HOME/.agents/skills/"
```

[Claude Code](https://code.claude.com/docs/en/skills) 安装后在新会话中输入 `/m2h 将 README.md 导出为 HTML`。

```bash
mkdir -p "$HOME/.claude/skills"
test -e "$HOME/.claude/skills/m2h" || cp -R skills/m2h "$HOME/.claude/skills/"
```

## 使用

### 浏览 Markdown

打开文件、目录或多个文档目录：

```console
m2h README.md
m2h docs
m2h docs wiki notes.md
```

默认在 `127.0.0.1:8793` 启动并打开浏览器。按 **Ctrl/Cmd + K** 打开全局搜索。

导出时，HTML 页面标题优先使用 Frontmatter 的 `title`。正文不包含 Frontmatter。以下命令生成同名 HTML。

```console
m2h export README.md
```

在 `export` 后追加 `--dry-run --format json` 可预览输出路径。所有子命令的选项都放在命令名后。

更多用法见 [浏览与导出 Markdown](docs/guides/browsing.md)，全部选项见 `m2h --help`。

### 标注 Markdown

启动时启用本地认证。

```console
M2H_LOCAL_USERS_JSON='{"alice":"请替换为你的密码"}' m2h docs --auth local
```

登录后，选中正文并点击「标注」。可选琥珀、绿、红、紫、蓝五色，浏览器按账号记住上次新建标注的颜色。首次使用默认选中琥珀色。可在「偏好设置」中隐藏失效标注。复制标注时仅包含可定位的内容。
LDAP 默认使用 LDAPS 或 StartTLS。明文连接需显式启用，配置见 [内置认证](docs/guides/deployment.md#内置认证可选v0270-起)。

从 0.35.0 之前的版本升级时，请在管理面板重新创建 API 令牌并更新环境变量。`read` 可读取授权范围内的文档、附件和反馈。服务端默认禁止令牌写入。使用 `--allow-write alice` 授权可信账号签发 `write` 令牌。详见[部署指南](docs/guides/deployment.md#可信写入账号)。

### 分享文档

在顶部工具栏或侧边栏的右键菜单中选择「分享给 Agent」，可复制 m2h CLI 指令，让 Agent 从当前站点读取云端文档或定位文件夹中的文档。指令默认不附带标注。详见[分享给 Agent](docs/guides/browsing.md#分享给-agent)。

使用本地账号或 LDAP 登录后，打开文档，点击右上角的「分享文档」。菜单提供公开分享链接、复制 Markdown 原文、下载 Markdown 文件，以及打印或另存为 PDF。

公开链接默认有效 30 分钟。持链接者无需登录，可阅读、打印或另存为 PDF，也可复制和下载完整的 Markdown 原文（含 Frontmatter、注释和原始链接）。打印使用浏览器预览，默认隐藏 Frontmatter，并在支持的浏览器中显示底部居中的页码。

公开范围及部署说明见 [公开分享](docs/guides/deployment.md#公开分享)。

### 知识库查询

```console
m2h kb list --root docs --tree
m2h kb search "认证" --root docs --format json
m2h kb read guides/deployment.md --root docs --section 安全模型
m2h kb inspect guides/deployment.md --root docs
```

用 `m2h remote add wiki https://docs.example.com --token-env M2H_WIKI_TOKEN` 保存远程配置。设置环境变量后，用 `--remote wiki` 代替本地查询的 `--root docs`。详见 [Agent 知识库接入](docs/guides/agent-access.md)。

使用服务端签发的读写令牌发布前，先检查授权范围和预计改动。确认后去掉 `--dry-run`。此操作只上传所选文档及其直接引用的本地附件，保留远端其他文件。

```bash
m2h remote status wiki --format json
m2h kb refs guides/deployment.md --root docs --impact
m2h publish guides/deployment.md --root docs --remote wiki --dry-run
m2h kb annotations list --remote wiki --status open
```

### 远程维护

从 0.36.0 起，启用内置认证并显式授权后，可以直接维护远程目录。升级前请备份数据库和文档。登录后点击阅读页的「编辑文档」，即可编辑、预览和保存 Markdown。用 `m2h kb rules --remote wiki` 读取维护规范，用 `m2h check --remote wiki --strict` 检查远程文档。创建、更新和批量变更分别使用 `kb write --create`、`kb write --expect` 和 `kb apply`。局部编辑和比较使用 `kb edit` 和 `kb diff`。附件使用 `kb assets upload/download`。写入前用 `--dry-run` 预检。详见[远程维护](skills/m2h/references/maintenance.md)和[权限设置](docs/guides/deployment.md#可信写入账号)。

### 检查 Markdown

检查文件或目录：

```console
m2h check README.md
m2h check docs
```

用 `m2h check --list-rules` 查看规则，`m2h check --explain anchor.missing` 查看示例。用 `m2h check docs --changed` 检查 Git 变更及引用方。用 `m2h check docs --fix --dry-run` 预览文件末尾换行修复。

输出问题位置与规则名称，发现错误时退出码为 `1`。
高级选项与 32 条规则见 [检查指南与规则演示](docs/demos/checkers/00-index.md)。

### 高级主题

- [VPS 部署](docs/guides/deployment.md)
- [.gitignore 过滤](docs/guides/gitignore.md)
- [隐藏文件发布](docs/guides/hidden.md)
- [全文搜索一致性](docs/guides/search.md)
- [Agent 知识库接入](docs/guides/agent-access.md)

## Markdown 支持

[Markdown 语法综合示例](docs/demos/markdown.md)

| 类别 | 支持内容与演示 |
| --- | --- |
| GitHub 风格 | GFM、[语法高亮](docs/demos/syntax-highlight/00-index.md)、标题锚点、[脚注悬停预览](docs/demos/markdown.md#13-脚注github-支持)、Emoji、GitHub Alerts（含公开分享图标）、[单行表头与表格三态排序](docs/demos/table-layout.md) |
| 富内容 | [时间轴与进度标记](docs/demos/timeline.md)、[数学公式](docs/demos/math.md)、[Mermaid 图表、按需绘制与浏览器兼容要求](docs/demos/mermaid/00-index.md) |
| 元数据 | [Frontmatter 标题、日期与描述](docs/demos/frontmatter/00-index.md) |
| 本地引用 | [文档、图片与目录链接](docs/demos/checkers/02-local-target-missing.md) |
| 行内扩展 | `==高亮==`、`^^插入^^`、[上标 `m^2^` 与徽章 `:badge[草稿]`](docs/demos/markup.md)、[键盘按键](docs/demos/pymarkdown/keyboards.md) |
| 术语与释义 | [定义列表](docs/demos/markup.md#定义列表)，一个术语可有多条释义 |
| 标签与协作 | [标签分组](docs/demos/pymarkdown/tabbed.md)、[Critic Markup](docs/demos/pymarkdown/critic.md) |
| 图片 | 图片居中、延迟加载、全屏查看与 [SVG 文字选择](docs/demos/svg-images.md) |

## 许可证

[MITNC-1.0](LICENSE)（MIT + NO CLAUDE License）
