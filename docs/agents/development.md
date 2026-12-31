---
title: 开发验证与交付
description: 按变更范围选择本地检查并确认发布前提。
tags:
  - 开发
  - 验证
create_date: 2026-12-27
update_date: 2027-01-01
---

# 开发验证与交付

先核对[仓库协作约定](../../AGENTS.md)。用户操作见[浏览与导出](../guides/browsing.md)。修改文档检查器时参照[规则样例](../demos/checkers/00-index.md)。

## Go

- 使用 `gofmt` 与 `goimports-reviser`，遵循标准库优先的导入顺序。
- 除入口装配外，业务逻辑放在 `internal/`。
- 错误应包含操作与目标上下文，并保留底层错误以支持 `errors.Is/As`。
- 文件遍历、符号链接、监听和 HTTP handler 必须覆盖成功与失败路径测试。

## Web

- 使用严格 TypeScript，不以 `any` 或非空断言绕过边界校验。
- 使用仓库根目录 `.node-version` 指定的 Node.js 版本和 `web/package.json` 指定的 pnpm 版本。运行 `make web-ci-install` 安装锁定依赖。
- 使用 Oxlint 和 Oxfmt 检查与格式化。运行 `make web-check` 检查代码、类型与格式。Vitest 覆盖状态和交互行为。
- 优先复用 shadcn/base-ui 组件和 lucide 图标，保留键盘操作与可访问名称。
- Markdown 正文使用 `github-markdown-css`；用户可见的主题与正文宽度选项必须与 README 保持一致。
- 准备、加载和就绪时保持对话框外框尺寸稳定。为提示、异步选项和结果预留空间。长内容在框内滚动，窄屏换行不得撑大外框。新增或修改此流程时，用 Playwright 延迟响应，比较各状态的实际宽高，覆盖改变内容的返回分支。

## 验证与交付

- 文档或配置变更至少检查 diff、格式和目标语法。
- Go 变更运行相关单测；Web 变更运行相关 lint、测试和构建。
- 后端（Go）测试覆盖率不得低于 90%，前端测试覆盖率不得低于 70%。
- 用 `make ci-install` 安装固定版本的工具和锁定依赖。用 `make fmt` 格式化源码，保留 `make format` 别名。
- `make check` 只执行 Go 和 Web 静态检查。用 `make test` 运行两端测试。跨层或发布相关变更应执行两者。发布前运行完整 CI 和六平台构建。
- `make ci` 依次安装依赖、检查、测试和构建。用 `make ci GO_COVERAGE=1` 在同一轮 Go 测试中生成覆盖率。也可单独执行 `make coverage`。
- 构建工作流复用本次运行的 Web 产物。浏览器和 Nginx 检查使用同一份 Linux 二进制。仅当本次构建已提供可执行的 `build/e2e/m2h` 时设置 `M2H_E2E_PREBUILT=1`。
- PR 执行验证，不发送通知或上传到外部服务。其他构建的 Codecov 上传失败不阻断构建。构建和发布分别汇总阶段结果、北京时间和本次任务耗时。
- 用 `python3 -B -m unittest discover -s .github/scripts` 离线测试工作流脚本。WebDAV 上传只读取环境变量 `WEBDAV_SERVER`、`WEBDAV_USERNAME` 和 `WEBDAV_PASSWORD`。通知单独列出 WebDAV 结果。任一平台上传失败时显示 `FAILURE`，构建或发布仍可继续。
- 用 `python3 scripts/check-skill.py` 检查 Skill 与 CHANGELOG 最新发行版本，并在临时项目中验证发现和安装。需要 Node.js、npx 和 npm 仓库访问。CI 使用固定版本的 Skills CLI，禁用遥测。发布准备阶段传入目标版本，例如 `python3 scripts/check-skill.py 0.34.1`。归档烟测单独核对同一版本的 CLI 输出。
- 发布前同步 `skills/m2h/SKILL.md` 的版本和受影响的参考文档。用最低兼容版本及候选版本执行示例。公开后在独立临时目录执行 `npx skills add lz-wang/m2h --list` 并验证 README 的安装命令，记录实际版本。
- 推送标签前，核对同一提交由 `main` 推送触发的成功构建。就绪检查、测试、六个平台的构建、Linux 和 Windows 烟测及浏览器回归都必须成功。必要任务缺失或跳过时停止发布。
- 手动补跑时指定现有标签 `vX.Y.Z`。同一标签的发布串行执行。校验和发布工具取自工作流提交。源码和发布说明取自标签提交。发布前再次核对标签指向。
- 在 Linux 和 Windows 上解包正式归档并执行烟测。发布前核对六个归档及对应的六份 SHA-256 文件。已有附件须逐个下载比对，只补传缺失文件。若同名文件内容不同或发布说明不符，停止发布。
- GitHub Release 通过下载复验后，才上传正式镜像到 WebDAV 的 `Shares/github/<所有者>/<仓库>/<版本>`。开发快照使用同一仓库下的 `snapshots/<版本>`。
- Ubuntu 交叉编译六个平台的发行包。Homebrew 使用发布验收通过的摘要生成配方，并通过配方中的四个链接下载核验 macOS 和 Linux 归档。
- 更新配方前，再次核对最新正式版与现有配方版本。旧标签跳过更新，通知显示 `SKIPPED`。仅在内容变化时推送 `Formula/m2h.rb`，随后回读核对。发布任务不安装或测试配方。
- 推送代码到远程仓库前，必须确保 `make test` 通过且 `make build` 成功；任一命令失败时不得推送。
- 若某项验证无法运行，交付说明必须写明未验证项、原因和建议命令。
