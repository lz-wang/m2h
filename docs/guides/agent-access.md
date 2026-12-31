---
title: Agent 知识库接入
description: 使用 CLI 和 HTTP API 查询、检查、发布 Markdown 并处理读者反馈。
tags:
  - agent
  - api
create_date: 2026-11-18
update_date: 2027-01-01
---

# Agent 知识库接入

认证模式（`--auth local` 或 `--auth ldap`）下的 m2h 提供两步式只读知识库接口：先全文搜索定位文档，再取原始 Markdown。凭据为 API Token（在 WebUI 的「设置 → 管理面板 → 凭据管理」中创建，或在标注面板一键生成临时分享）。默认无认证模式下这些接口同样工作，只是不需要 `Authorization` 头。

## CLI 接入

从 0.35.0 起可使用 [知识库命令](https://github.com/lz-wang/m2h/blob/main/skills/m2h/references/knowledge.md)。本地默认使用当前目录。远程地址包含部署子路径。`remote add` 默认匿名访问。对启用认证的站点，用 `--token-env` 指定存有 Token 的环境变量名。配置位于系统用户配置目录的 `m2h/remotes.json`。可用 `M2H_CONFIG_DIR` 指定配置目录。将配置保存在文档根之外。使用 `m2h remote remove wiki` 移除配置，服务端凭据仍然有效。

`GET /api/capabilities` 返回版本、语法、功能、权限和凭据范围。长期令牌可通过 `roots` 查看有权访问的目录及持久标识。服务端不支持该接口或拒绝访问时，命令直接返回错误。

选项放在具体操作后。`--format json` 将结果写入标准输出，调用失败时将错误对象写入标准错误。退出码 0 表示成功，1 表示检查未通过，2 表示参数无效，3 表示执行失败，4 表示认证或权限错误，5 表示版本冲突。仅在确认有重试条件时重试。

```bash
m2h remote add wiki https://docs.example.com --token-env M2H_WIKI_TOKEN
m2h kb list --remote wiki --recent updated
m2h kb search "安装" --remote wiki --format json
m2h kb inspect guide.md --remote wiki --fields headings,links,assets
m2h kb read guide.md --remote wiki --section 安装
m2h kb refs guide.md --remote wiki --impact
```

## 1. 搜索相关文档

```bash
curl -fsS \
  -H "Authorization: Bearer $M2H_TOKEN" \
  --get \
  --data-urlencode "q=LDAP认证" \
  "https://docs.example.com/api/search"
```

- 关键词检索（非语义检索）；中文按字符分词，英文不区分大小写。
- 单次最多返回 50 条，按相关性排序；结果包含路径、标题、摘要和可选的标题锚点（`heading`）。
- 索引有约 30 秒 TTL 的增量刷新：刚修改的文档可能短暂搜不到，读取原文时始终以当前文件为准。
- Token 的范围（全部文档 / 单个根 / 单篇文档）在检索过程中生效——越范围的文档不会出现在结果里。

## 2. 获取 Markdown 原文

```bash
curl -fsS \
  -H "Authorization: Bearer $M2H_TOKEN" \
  "https://docs.example.com/raw/design.md"
```

- 原文即源文件字节（含 Frontmatter）；文档路径与搜索结果的 `path` 一致，多根工作区带 `r0/`、`r1/` 前缀。
- 标注的 Markdown 和 JSON 复制按钮会生成绑定当前文档版本的 30 分钟临时 Token，并将授权信息放入剪贴板。文档修改后读取返回 `409 Conflict`，请重新复制。
- 临时令牌只适用于指定文档，不能搜索、读取附件或查看反馈。

## 3. 基于检索结果回答并提供来源

回答时保留文档路径、标题与标题锚点（拼成 `https://docs.example.com/doc/<path>#<heading.id>` 即可让人类回到 m2h 原文位置），不要只给结论。

对 Agent 侧 Skill 的工具语义建议：

```text
search_documents(query)   → GET /api/search?q=…
read_document(path)       → GET /raw/<path>
list_documents()          → GET /api/files
```

`GET /api/refs` 提供授权根内的文档和引用边。单篇凭据无权获取整个目录的引用关系。

## 边界与限制

- 第一版不提供 MCP Server、Embedding、向量数据库或独立 RAG 服务。
- 令牌由服务端签发。`POST /api/tokens` 的 `scope.permission` 接受 `read`、`write` 或 `manage`。已有读写令牌保留原权限。所有令牌均不能管理凭据或登录。
- 长期 `read` 令牌允许读取范围内的文档、标注和附件。单篇授权只包含该文档直接引用的附件。`write` 还允许更新反馈状态和发布内容。仅信任的账号可使用该权限。
- 临时 Token 最长有效 24 小时。长期 Token 可设置有效期或选择永久有效。撤销立即生效；明文只在创建时展示一次。
- `POST /api/tokens` 的长期 Token 可使用 `permanent: true` 创建永久凭证，不能同时提供 `expiresInDays`；响应中 `expiresAt: 0` 表示永久有效。默认有效期仍为 180 天。
- 临时 Token 仅支持单篇文档的 `read` 权限。令牌列表只显示未过期且未撤销的 Token；过期超过 7 天的临时 Token 和撤销超过 7 天的 Token 会定期清理。
- 反向代理部署下请使用对外地址；`Authorization` 头不要放进 URL 查询参数。

## 远程维护

CLI 与服务端均需 0.36.0 或更高版本。详见[远程维护命令](https://github.com/lz-wang/m2h/blob/main/skills/m2h/references/maintenance.md)。`POST /api/kb` 接受 JSON。传入 `action` 和可选的持久 `rootId`。读操作支持 `rules`、`check`、`inspect`、`log`、`revision`、`current`、`preview`、`assets`、`download` 和 `trash`。路径参数为 `path`。单篇令牌只能在指定路径执行授权的写入。临时令牌不能访问此接口。

写入使用 `action: "apply"` 和 `changes` 数组。可选 `dryRun`、`strict`、`id`、`plan`。服务端按最终目录状态检查受影响文档。错误阻止写入，`strict` 同时阻止警告。预演返回变更摘要和 `plan`。正式执行检查版本，返回 `operation` 和 `verified`。同一根、同一账号的请求 ID 必须唯一。预演不创建版本。多文件操作不对外部文件系统读取提供事务隔离。

长期令牌可用 `scope.actions` 限定操作。用 `remote status` 的 `actions` 核实实际授权。`write` 支持 `create`、`update`、`upload` 和 `feedback`。单篇令牌不能单独上传附件。`manage` 另支持 `move`、`delete` 和 `restore`。省略列表表示使用默认权限，空数组无效。永久清理需单独授权，详见[可信写入账号](deployment.md#可信写入账号)。

`apply` 还接受 `edit` 和 `upload`。上传使用 `asset: true` 和 Base64 编码的 `data`。目录操作使用 `recursive: true`。`action: "purge"` 只清理选中快照，可指定 `revision`、`olderThan` 或 `keepBytes`。目录操作和永久清理必须先预演，再提供相同的 `plan`。

## 在浏览器中编辑

有写入权限的登录账号可在目录中打开文档，点击工具栏的「编辑文档」。编辑器读取当前原文和对应的 Hash。「预览」使用服务端渲染，不写文件，也不生成版本。预览中的链接和交互控件不可操作。

点击「保存」或按 Ctrl+S（macOS 使用 Command+S）。保存前会检查受影响文档，成功后刷新阅读页。如果原文已变化，服务端拒绝覆盖。先复制草稿，再重新打开编辑器并合并修改。关闭编辑器时可取消放弃草稿。

「历史」显示每次变更前的可用原文。管理账号可点击「载入为草稿」。确认后保存才生效。若版本来自移动前的其他路径，按当前文档的全文更新处理。仅在当前页面中暂存草稿。

## 增量发布

需要 0.35.0 或更高版本的 CLI 和服务端。先配置[可信写入账号](deployment.md#可信写入账号)，在管理面板创建 `write` 令牌。远程目标必须是目录。单文件服务不能接收发布。

```bash
m2h remote status wiki --format json
m2h check docs
m2h publish guide.md --root docs --remote wiki --dry-run --format json
m2h publish guide.md --root docs --remote wiki --format json
```

省略文档路径会选择整个本地文档根，也可指定相对目录。远端有多个可见根时，用 `--root-id` 指定 `roots[].rootId`。使用持久标识，避免调整启动顺序后写入错误的目录。命令按本地根的相对路径发布。

1. CLI 检查选中的文档和直接引用的本地附件。文档间链接不会触发递归上传。需要一起上线的文档应在同一选择范围内。隐藏路径、符号链接和主动内容附件不能发布。
2. CLI 通过 `POST /api/publish` 发送清单。字段包括 `rootId`、`apply` 和 `files`。每项包含 `path`、`hash`、可选的上次校验值 `base` 和附件来源 `source`。清单比对使用 `apply: false`。新版预演还会发送 `validate: true` 和变化内容，供服务端检查最终引用关系。只上传变化文件的 Base64 数据，单个文件及一批变更的原始数据各不超过 64 MiB。清单最多包含 20000 项。
3. 远端已有不同内容且没有匹配的基准时，命令返回冲突。先取回原文对比。经确认覆盖单篇文档时，指定该文档路径和 `--expect sha256:…`，填入审阅过的远端版本。附件冲突需先核对并合并文件，或更换附件路径。命令没有强制覆盖和远程删除选项。
4. 服务端检查拟写入内容和受影响的文档，将原文存入 SQLite，再逐文件替换并核对结果。安装失败时回滚。服务重启时先恢复未完成的操作。若检测到外部冲突，服务停止恢复，保留记录供管理员核对。
5. CLI 再次核对哈希，将校验基准保存在用户配置目录，并返回 `verified: true` 和文档阅读链接。基准由本地目录、服务地址和远端根标识共同确定。预览不更新基准。

## 反馈

`GET /api/feedback` 接受可选的 `path` 和 `status`。用 `GET /api/feedback/{id}` 获取最新版本。向同一路径发送 PATCH，提供 `status`（`open` 或 `resolved`）和当前 `updatedAt`。并发修改返回 409。接口仅更新解决状态，保留原评论、选区和文档版本。

## 按文档日期浏览

`GET /api/recent` 返回 `created` 和 `updated` 两组结果，各最多 10 条。每条包含 `path`、`title`、`date` 和 `dateSource`。多根工作区的 `path` 带 `r0/` 等根前缀。认证模式下，结果仅包含其范围内可读取的文档。

日期为 `YYYY-MM-DD`。有效 Frontmatter 日期的 `dateSource` 为 `frontmatter`。使用文件修改日期时为 `mtime`，此时创建日期为估算值。同一天的条目按文件修改时间倒序排列，再按路径升序排列。

`updated` 只包含计算后的更新日期与创建日期不同的文档。此规则也适用于单篇文档令牌。

单篇文档令牌直接读取该文档的元数据。绑定文档版本的令牌仅在内容哈希匹配时返回条目。其他请求默认使用 30 秒的共享元数据缓存。使用 `GET /api/recent?refresh=true` 可立即重新扫描。该接口只接受 `refresh=true` 作为查询参数。

扫描时，服务端复用文件路径、目标路径、大小和修改时间均未变化的元数据。原地改写时若保留大小和修改时间，缓存可能继续显示旧元数据。
