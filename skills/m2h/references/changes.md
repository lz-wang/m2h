---
title: m2h 近期能力变化
description: 根据本地 CLI 版本选择 Markdown 语法和 Skill 用法。
tags: [m2h, 兼容性]
create_date: 2026-12-30
update_date: 2026-12-31
---

# m2h 近期能力变化

完整历史见[更新日志](https://github.com/lz-wang/m2h/blob/main/CHANGELOG.md)。检查本地版本和获取指定版本见[安装与更新](installation.md)。

## 0.35.1

- Web 预览和独立 HTML 支持悬停预览脚注。多根预览的侧边栏用书架图标标识根目录。

## 0.35.0

- CLI 和远端服务均以 0.35.0 为基线。所有选项放在对应子命令后。升级后在管理面板重新创建 API 令牌，更新保存令牌的环境变量。
- `m2h --version --format json` 返回本地能力。`m2h remote status wiki` 返回远程版本、语法、权限和范围。连接或授权失败时先处理错误。
- 用 [知识库命令](knowledge.md) 查询本地和远程文档、发布内容并处理标注。服务器默认禁止写入。
- [检查与修复](checking.md)支持规则说明、增量检查和末尾换行修复。导出、发布和修复均可先用 `--dry-run` 预览。
- 文本和 JSON 使用相同退出码。0 表示成功，1 表示检查未通过，2 表示参数错误，3 表示执行失败，4 表示认证或权限错误，5 表示版本冲突。
