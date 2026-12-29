---
title: Mermaid 图表
description: Mermaid 图表语法参考和使用指南
tags:
  - mermaid
  - diagram
  - docs
create_date: 2026-08-29
update_date: 2026-12-30
---

Mermaid 是一款基于文本的图表生成工具，通过简洁的语法定义各种图表，广泛用于技术文档、架构设计和流程说明。本分类收录常用图表类型的语法参考。

WebUI 默认按需加载内嵌 Mermaid 12.2.0；启动时加 `--cdn` 可切换到同版本的 jsDelivr CDN。
HTML 导出继续使用固定版本的 CDN。

文档有 8 张或更多可渲染图表且浏览器支持 `IntersectionObserver` 时，Web 预览会在图表接近视口时绘制。切换主题后，远处的图表也会在接近视口时更新。打印和 HTML 导出会处理全部图表。

Web 文档服务中，图表可通过右上角按钮进入 Lightbox，以原生 SVG 放大查看；SVG 不显示底部名称、尺寸与格式信息，保留可访问名称与查看工具栏。缩放、旋转适配与拖动使用整个视口，工具栏浮于图表上方。正文图表在 WebUI 与 HTML 导出中均居中显示。

## 版本兼容与迁移

Mermaid 12 要求支持 ES2024 的现代浏览器，Safari 最低为 17.4；旧版浏览器需要升级。
流程图、类图、状态图等未指定布局时默认使用内置 ELK，图形外观也可能与 11.x 不同。
需要保留旧版布局与外观时，在 Mermaid 代码块中显式设置 `layout: dagre` 和
`look: classic`；m2h 仍根据页面明暗模式选择 `default` 或 `dark` 主题：

```mermaid
---
config:
  layout: dagre
  look: classic
---
flowchart LR
  A[开始] --> B[完成]
```

旧配置中的 `flowchart.defaultRenderer`、`class.defaultRenderer` 与
`state.defaultRenderer` 不再选择布局；请改用 `config.layout`。
完整变化见 [Mermaid 12 发布说明](https://github.com/mermaid-js/mermaid/releases/tag/mermaid%4012.0.0)。

## 文档目录

- [流程图 (Flowchart)](01-flowchart.md)
- [时序图 (Sequence Diagram)](02-sequence-diagram.md)
- [类图 (Class Diagram)](03-class-diagram.md)
- [状态图 (State Diagram)](04-state-diagram.md)
- [实体关系图 (Entity Relationship Diagram)](05-entity-relationship-diagram.md)
- [甘特图 (Gantt Chart)](06-gantt.md)
- [饼图 (Pie Chart)](07-pie-chart.md)
- [架构图 (Architecture Diagram)](08-architecture.md)
- [C4 架构图 (C4 Architecture Diagram)](09-c4-diagram.md)
- [Git 图 (GitGraph)](10-gitgraph.md)
- [思维导图 (Mindmap)](11-mindmap.md)
- [时间线 (Timeline)](12-timeline.md)
- [桑基图 (Sankey Diagram)](13-sankey.md)
- [块图 (Block Diagram)](14-block-diagram.md)
- [数据包图 (Packet Diagram)](15-packet.md)
- [需求图 (Requirement Diagram)](16-requirement-diagram.md)
- [石川图 (Ishikawa Diagram)](17-ishikawa.md)
- [用户旅程图 (User Journey)](18-user-journey.md)
- [矩形树图 (Treemap)](19-treemap.md)
- [象限图 (Quadrant Chart)](20-quadrant-chart.md)
- [雷达图 (Radar Chart)](21-radar.md)
- [XY 图表 (XY Chart)](22-xy-chart.md)
- [韦恩图 (Venn Diagram)](23-venn.md)
- [树视图 (TreeView)](24-treeview.md)
- [看板 (Kanban)](25-kanban.md)
