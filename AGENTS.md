# m2h 协作约定

开发前读[开发与验证](docs/agents/development.md)。修改命令、示例或用户可见行为前，核对 [README](README.md) 与 [CHANGELOG](CHANGELOG.md) 中的未发布变更。
写文档、更新日志或发布前读[文档与发布](docs/agents/documentation.md)。部署与鉴权见[部署指南](docs/guides/deployment.md)。

## 代码探索

- 优先用 CodeGraph 理解代码结构、定位符号和追踪调用关系。`rg` 和直接阅读源码仅用于补充或核实。
- 缺少索引时可直接建索引。索引过期或结果不完整时可强制同步。
- 若 CodeGraph 的 MCP 工具和 CLI 均不可用，先询问用户是否安装并使用，获同意后再安装。
- MCP 用 `codegraph_explore` 或 `codegraph_node`。CLI 用 `codegraph explore "<问题或符号>"` 或 `codegraph node <符号或文件>`。

## 实现边界

- HTML 导出和 Web 服务都通过 `internal/markdown` 解析 GFM、改写链接和渲染 HTML。
- CLI 参数校验在执行文件或网络操作前完成；未知参数和非法组合必须返回错误。
- Go 后端负责文件系统、Markdown 渲染和 HTTP API；React 只负责目录预览 UI。
- Web 构建产物由 Go 嵌入；前后端 API 契约变更必须同时更新两端实现与测试。
- 文件路径统一以输入根目录为边界，面向 API 和 glob 的相对路径使用 `/` 分隔。
- Markdown 中的 raw HTML 按原样渲染。禁止越过输入根目录或递归跟随目录内的符号链接。
- React 不重新解析服务端已返回的 HTML 来推导标题；标题由 API 明确提供。
- `docs/demos/` 包含错误示例。不要把刻意构造的检查器反例当作普通文档修复。

## m2h Skill 维护

- 新增、变更或移除用户可见特性时，必须在同一变更中同步更新 [m2h Skill](skills/m2h/SKILL.md) 的相关指引。核对语法、适用场景、兼容性、检查规则、CLI 参数和示例。
- 入口只保留任务路由、必要约束和交付要求。专题细节放在 `skills/m2h/references/`，按需加载。确保单独复制技能目录后仍可使用。

## 验证与交付

- 仅改文档时检查差异、格式和语法。跨层或发布变更运行 `make check`。推送前 `make test` 和 `make build` 必须通过。
- 用户可见的新特性和修复在同一变更中更新 `CHANGELOG.md` 的 `[Unreleased]`。纯文档维护不写发布条目，除非行为改变。
- 一个提交只包含一个逻辑变更；提交信息使用中文 Conventional Commits。
- 提交只能署名为仓库所有者；禁止添加任何其他协作者或署名（包括但不限于 Claude、Codex 等），不得在提交信息中加入 `Co-authored-by`、`Signed-off-by` 等协作者 trailer。
- 不提交密钥、令牌、个人环境配置、构建产物或覆盖率文件。
