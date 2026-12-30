---
title: 安装与更新 m2h
description: 获取 m2h Skill 和 CLI，检查版本并选择兼容的操作。
tags: [m2h, 安装]
create_date: 2026-12-30
update_date: 2026-12-30
---

# 安装与更新 m2h

写作和语法咨询只需 Skill。执行检查、预览或导出还需要 m2h CLI。两者分别安装和更新。

## 获取 Skill

使用 Node.js 和 npx，在目标项目中运行第一条命令。选择需要的 Agent 和安装范围。第二条命令检查更新。确认授权后，第三条命令只更新 m2h Skill。

```sh
npx skills add lz-wang/m2h --skill m2h
npx skills check m2h
npx skills update m2h
```

需要固定版本时，从[官方仓库](https://github.com/lz-wang/m2h)选择对应标签（如 `v0.34.1`），复制完整的 `skills/m2h/`。Codex 用户可放到 `~/.agents/skills/m2h/`，Claude Code 用户可放到 `~/.claude/skills/m2h/`。检查 `SKILL.md` 和 `references/` 是否齐全。打开新会话，要求 Agent 用 m2h Skill 解释如何检查 Markdown。

## 获取 CLI

macOS 和 Linux 推荐使用 Homebrew。首次运行 `brew install lz-wang/tap/m2h`。升级时运行 `brew upgrade m2h`。

Windows 或手工安装用户从 [GitHub Releases](https://github.com/lz-wang/m2h/releases) 下载匹配操作系统和架构的归档。对照同版本的校验文件核对 SHA-256。解压后将可执行文件放入 PATH 中的目录。更新时按相同步骤替换原程序。

运行 `m2h --version` 和 `m2h check --help`。在临时目录中创建只含一级标题的 `sample.md`，运行 `m2h check sample.md`，确认没有诊断。

## 判断兼容性

- 基本检查、预览和导出的最低版本为 0.33.0。时间轴、徽章、上标和定义列表需要 0.34.0 或更高版本。旧版替代写法见[近期变化](changes.md)。
- 首次执行或参数不兼容时，先查本地版本和子命令帮助。版本过低时说明受影响的步骤，保留仍能完成的工作。CLI 较新时核对帮助和变化记录。日常使用不例行访问远端。
- 用户要求查询新功能或更新，或本地信息不足时再查官方来源。检查更新不授权安装。更新前确认范围和来源，备份本地修改及旧版本。手动复制的目录按原方式更新，遇到符号链接先查源仓库。更新后重新验证。验证失败时保留诊断，按授权恢复备份。
