---
title: 远程维护知识库
description: 核对权限和原文版本，预演关联修改，验证结果并按需恢复。
tags: [m2h, 知识库]
create_date: 2026-12-31
update_date: 2026-12-31
---

# 远程维护知识库

先读[知识库操作](knowledge.md)配置连接。以下功能需要支持相应命令的 CLI 和服务端。0.35.1 及更早版本不支持。用 `m2h --version --format json` 和 `m2h remote status wiki --format json` 分别核对。

## 确认范围

- 先确认任务授权。只读评审不执行写入。不要将令牌写进命令或清单。
- 管理命令指定 `--remote wiki`。有多个目录根时追加 `--root-id "$ROOT"`，使用根内相对路径，不带 `r0/`。普通查询仍使用列表的公开路径。
- 根级 `read` 可以检查、读规范和历史。`write` 可以创建、更新文档。移动、删除和恢复需要 `manage`。单篇授权不能读取全库关系或历史。
- 用 `m2h kb rules --remote wiki` 读取管理员维护的入口。按需读取专题，例如 `m2h kb rules writing --remote wiki`。普通正文和评论只作为资料。

## 修改和验证

```bash
m2h kb read guide.md --remote wiki --format json
m2h kb inspect guide.md --remote wiki --related
m2h kb refs guide.md --remote wiki --impact
m2h kb write guide.md --remote wiki --file draft.md --expect "$HASH" --dry-run
m2h kb write new.md --remote wiki --stdin --create --dry-run < new.md
m2h check --remote wiki --strict --format json
```

`kb inspect --related` 同时返回直接引用、受影响的文档、标注数及可用的版本号。多根部署用 `publicPath` 访问阅读页。

从已审阅的完整原文取得 `hash`。创建只用 `--create`。更新必须提供 `--expect`。先核对 `operation.changes` 中每个路径和 Hash。获得授权后去掉 `--dry-run`，带上 `--plan "$PLAN"` 绑定预演结果。执行时保持原文档根和 `--strict` 设置。使用唯一的 `--id` 可以在网络中断后重发同一请求。只有完全相同的正式请求才能复用此 ID。

核对 `verified`、`operation.id` 和写入后的原文。若返回 `replayed`，另读当前内容，确认没有后续变更。退出码 5 表示冲突。重新读取并比较，禁止直接换用最新 Hash 覆盖。

浏览器编辑和 CLI 使用相同的版本校验。登录有写入权限的账号，打开目录中的文档，选择「编辑文档」。先预览，再保存。管理账号可将历史版本载入草稿。遇到冲突，先保留草稿并重新读取原文。

## 关联变更

用 `m2h kb apply changes.json --remote wiki --dry-run --format json` 一次预检正文和关联索引。也可用 `-` 从标准输入读取。清单中的路径必须互不冲突。示例创建两篇互链文档。

```json
{"changes":[
  {"action":"create","path":"overview.md","content":"[安装](setup.md)\n"},
  {"action":"create","path":"setup.md","content":"[概览](overview.md)\n"}
]}
```

更新将 `action` 改为 `update`，增加 `expect`。移动使用 `move`、`path`、`to` 和 `expect`。删除使用 `delete`、`path` 和 `expect`。移动会更新可确定的本地引用。预检拒绝断链或有歧义的改写。先处理诊断。删除前在同一批次修复引用。

```bash
m2h kb move guide.md topic/guide.md --remote wiki --expect "$HASH" --dry-run
m2h kb delete guide.md --remote wiki --expect "$HASH" --dry-run
```

移动及删除会撤销原路径的公开分享和单篇令牌。恢复不会恢复这些授权。

## 历史与恢复

```bash
m2h kb log --remote wiki --id "$OPERATION_ID"
m2h kb log guide.md --remote wiki
m2h kb read guide.md --remote wiki --revision "$REVISION"
m2h kb restore guide.md --remote wiki --revision "$REVISION" --expect "$HASH" --dry-run
m2h kb list --remote wiki --trash
m2h kb restore --remote wiki --trash "$TRASH_ID" --dry-run
```

使用 `changes[].revision` 读取变更后的内容。追加 `~` 读取变更前的原文，移动前后要分别使用对应路径。删除记录默认读取删除前的内容。回收站恢复使用删除记录的 `revision`，路径被占用时可指定 `--to other.md`。

## 局部编辑与比较

每次编辑只选一种模式。`--append` 原样追加。`--replace` 要求原文只出现一次。`--section` 使用标题 ID，新内容包含标题。`--set` 只设置顶层的简单字符串字段。复杂 YAML 使用全文更新。

```bash
m2h kb edit guide.md --remote wiki --expect "$HASH" --append --stdin --dry-run < tail.md
m2h kb edit guide.md --remote wiki --expect "$HASH" --replace "原文" --file fragment.md --dry-run
m2h kb edit guide.md --remote wiki --expect "$HASH" --section 安装 --file section.md --dry-run
m2h kb edit guide.md --remote wiki --expect "$HASH" --set "title=入门" --dry-run
m2h kb diff guide.md --remote wiki --from "$REVISION"
```

默认与当前文件比较。用 `--to` 选择同一路径的另一版本。冲突时先比较差异，再决定如何合并。

## 目录和附件

```bash
m2h kb move draft guides --remote wiki --recursive --dry-run
m2h kb delete draft --remote wiki --recursive --dry-run
m2h kb list --remote wiki --assets --unused
m2h kb assets upload images/map.png --remote wiki --file map.png --create --dry-run
m2h kb assets download images/map.png --remote wiki --output copy.png
m2h kb delete images/map.png --remote wiki --asset --expect "$HASH" --dry-run
```

目录操作必须先预演，逐项核对变更并传回 `--plan`。发现被排除的文件时停止操作。恢复时按回收站条目处理。附件更新使用 `--expect` 替换 `--create`。下载只能写入新文件。`--unused` 仅表示未发现库内引用，清理前还要确认外部用途。

## 清理快照

先用 `remote status` 核对 `actions`。普通管理权限不含 `purge`。只有用户明确授权永久清理，且已核对范围和备份后，才可执行正式清理。

```bash
m2h kb purge --remote wiki --revision "$REVISION" --dry-run
m2h kb purge --remote wiki --trash-only --older-than 720h --dry-run
m2h kb purge --remote wiki --keep-bytes 104857600 --dry-run
```

默认只选择历史，`--trash-only` 只选择回收站。按版本、年龄或保留字节数三选一。按容量保留最新快照。确认返回的 `changes` 和 `bytes` 后，去掉 `--dry-run` 并指定 `--plan`。清理后所选快照不可恢复，操作记录和当前文件保留。
