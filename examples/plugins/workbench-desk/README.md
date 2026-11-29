# Workbench Desk（Lever 自定义视图参考插件）

该示例展示了如何为 Lever 编写一个同时提供**左侧一级菜单**和**Agent 工作区标签页**的自定义 UI 插件。

## 包含能力

- `desk`（`surface: "primary"`）：自动固定在左侧一级菜单，使用自定义单色 SVG 图标，演示 `storage:plugin`、`agents:read`、`chat:compose`、`ui:navigate` 与 `action-stdio-v1` 本机后端调用。
- `prompts`（`surface: "workspaceTab"`）：出现在 Agent 工作区工具菜单中，可与 Chat 左右分栏并行使用，实时同步当前 Agent 与工作目录上下文。

## 安装方式

1. 确保 `bin/handler` 具有可执行权限：`chmod +x bin/handler`
2. 在 Lever 中打开 **插件 → 安装插件 → 本地目录**，选择当前目录即可。
3. 左侧导航会自动出现「工作台示例」入口，支持拖拽排序或右键取消固定 / 刷新视图。
