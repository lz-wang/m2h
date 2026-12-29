---
title: 浏览与导出 Markdown
description: 浏览选项、局域网访问与 HTML 导出用法。
tags:
  - 使用指南
create_date: 2026-11-18
update_date: 2026-12-30
---

# 浏览与导出 Markdown

## 打开文档

```console
m2h README.md
m2h docs
m2h docs wiki notes.md
m2h docs,wiki
```

默认监听 `127.0.0.1:8793` 并自动打开浏览器。打开目录或多根工作区时显示文档首页。单文件模式直接打开文档。
文档地址为 `/doc/<路径>`，打开该地址可直接阅读文档。部署在 `--base-path /docs` 时，首页地址为 `/docs/`。

浏览服务扫描文档时会跳过无权列出的子目录，并在日志中记录路径。文件列表和搜索仍可显示其他文档。此规则不适用于输入根目录或 `.gitignore` 读取错误。

选择左侧栏筛选框下方的「文档首页」图标可返回首页。滚动文件树时，图标固定在侧栏顶部。首页的「最新创建」和「最近更新」各显示最多 10 篇文档。选择任意一行可打开对应文档。概览栏的「文档源」统计纳入工作区的目录和单独的 Markdown 文件。

打开首页时，文件树的一级目录默认折叠。直接打开文档时，文件树会展开该文档所在的路径。

首页优先使用 [Frontmatter 日期字段](../demos/frontmatter/00-index.md)。缺少有效日期时使用文件修改日期，创建日期会标为「估算」。单独的 `date` 字段不参与排序。

「最近更新」只列出更新日期与创建日期不同的文档。两个日期都缺失时，文件修改日期用于「最新创建」。

链接中的路径只解码一次。例如，文件 `100%.md` 使用 `100%25.md`，文件 `A%20B.md` 使用 `A%2520B.md`。直接在命令行传入文件名时保留原名。

修改文件后重新打开文档即可读取最新内容。点击首页右上角的「刷新文档首页」可立即更新文件树和最近文档列表。

首页自动加载时，服务端复用 30 秒内缓存的元数据，并校验返回的文档仍可读取。缓存过期后的下一次首页数据请求会触发重新扫描。

## 公开分享

使用本地账号或 LDAP 登录后，打开文档并点击「分享文档」。选择有效期，创建并复制链接。已有有效链接时，弹窗直接显示该链接。按 Esc 可关闭弹窗。持链接者可匿名阅读该文档的当前内容。打开「设置 → 管理面板 → 分享管理」可查看、复制或撤销自己创建的有效链接。部署和访问范围见[公开分享](deployment.md#公开分享)。

## 浏览选项

| 选项 | 说明 |
| --- | --- |
| `--host` | 监听地址 |
| `--base-path` | HTTP 部署路径，默认 `/`；支持 `/docs`、`/apps/docs`，详见 [子路径部署](deployment.md#子路径部署) |
| `--port`, `-p` | 监听端口，默认 `8793` |
| `--mode` | `light`、`dark` 或 `auto` |
| `--width` | `standard`、`wide` 或 `full` |
| `--glob` | Markdown 文件过滤规则 |
| `--depth`, `-d` | 目录最大递归深度，默认 `4` |
| `--open` / `--no-open` | 是否自动打开浏览器 |
| `--cdn` / `--no-cdn` | 是否从 jsDelivr CDN 按需加载 WebUI 富内容依赖，默认关闭 |
| `--toc` / `--no-toc` | 是否显示文档目录，默认开启（`true`）；只接受开关形式，不接受 `=值` |
| `--gitignore` / `--no-gitignore` | 是否遵循目录内的 `.gitignore` 规则，默认开启（`true`） |
| `--hidden` / `--no-hidden` | 是否包含隐藏文件和目录，默认关闭（`false`）；`.git`、`.ssh`、`.env` 等保护路径始终排除 |

如果图表、公式或表格排序的脚本无法加载，页面会显示提示。其余组件可继续使用。登录后仍可标注普通段落。

更多选项：

```console
m2h --help
```

## 局域网访问

```console
m2h docs --host 0.0.0.0 --no-open
```

通过反向代理发布时，参见 [VPS 部署指南](deployment.md)。
富内容依赖默认使用内嵌资源，需要从 CDN 加载时，参见 [可选 CDN 加载](deployment.md#可选-cdn-加载)。

## 导出 HTML

```console
m2h export README.md
```

导出的页面标题依次取 Frontmatter 的有效 `title`、首个非空 H1 和文件名。正文不包含 Frontmatter。Frontmatter 解析失败时，命令报错并保留已有输出。

默认在 Markdown 文件旁生成同名 `.html`：

```text
README.md
README.html
```

指定输出文件名：

```console
m2h export README.md -o index.html
```

覆盖已有文件：

```console
m2h export README.md --force
```

导出的 HTML 内联 Markdown 页面样式；数学公式、Mermaid 和表格排序等
增强功能按需加载网络资源；只有包含可渲染 Mermaid 代码块时才加载 Mermaid。

查看全部选项：

```console
m2h export --help
```
