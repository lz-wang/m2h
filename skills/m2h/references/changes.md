---
title: m2h 近期能力变化
description: 根据本地 CLI 版本选择 Markdown 语法和 Skill 用法。
tags: [m2h, 兼容性]
create_date: 2026-12-30
update_date: 2026-12-30
---

# m2h 近期能力变化

完整历史见[更新日志](https://github.com/lz-wang/m2h/blob/main/CHANGELOG.md)。检查本地版本和获取指定版本见[安装与更新](installation.md)。

## 0.34.1

Skill 增加安装、单独更新和兼容性检查说明。此版本的指南也适用于使用旧版 CLI 的项目。

## 0.34.0

- 预览和导出支持 [timeline 时间轴](diagrams.md)、[徽章、上标和定义列表](features.md)。面向 0.33.0 时改用有序列表、粗体状态、`m<sup>2</sup>` 和普通列表。
- HTML 导出读取 Frontmatter 标题。无效的 Frontmatter 会中止导出。先运行 `m2h check` 检查目标文件，再修复文档头部。
- 路径中的字面百分号在本地链接中写成 `%25`，例如文件名 `100%.md` 对应 `100%25.md`。

## 0.33.0

项目开始提供 m2h Skill。可在 Codex 和 Claude Code 中编写、检查、预览 Markdown 并导出 HTML。
