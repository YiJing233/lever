# Lever iOS Works 与 Automations 架构与离线同步设计方案

设计方案 · 2026-11-29

> **设计基线**：延续 [多设备协同架构设计](remote-devices.md) 与 [iOS 原生应用架构方案](ios-app-architecture.md) 的核心原则——**Owner Node 唯一权威、复用 `internal/model` 单一契约、传输与鉴权收口至 `LeverCore`、iOS 端纯原生 SwiftUI + GRDB.swift**；在 Notes 富文本编辑处以**离线精简 TipTap 内核 + 原生 SwiftUI 外壳**换取 100% Schema 双向无损互通；通过 **iOS GRDB Outbox + Hub 错峰暂存信箱** 一步到位解决「手机离线」与「手机/电脑错峰在线」两类离线协同场景。

---

## 0. 落地实现说明（与下文方案的差异）

实现时在不改变用户语义的前提下做了以下简化，后文保留原始方案供对照：

1. **合并只在 Owner 上做一次**：`PUT /tasks/notes/{id}` 新增可选 `base`（编辑起点的标题、项目与正文）。版本落后时 Owner 用 `internal/notes/merge.go` 递归三方合并（列表项、表格单元格、任务完成状态与文字可分别合并），手机直连保存和 Hub 信箱回放共用这一条路径，iOS 端不再实现合并。
2. **Works 路由复用本机 API**：`/peer/v1/tasks/*`、`/peer/v1/settings/task-*`、`/peer/v1/agents/{id}/task-queue` 经 `internal/remote/peer_works.go` 按权限把关后转交桌面同一套 Works handler，没有复制业务实现。新增聚合接口 `GET /tasks/snapshot`、`GET /tasks/automation-snapshot` 和单任务勾选 `PATCH /tasks/notes/{id}/tasks/{taskId}`。
3. **特性名**：`works_v1`、`automations_v1`、`mailbox_v1`（笔记归入 `works_v1`）。
4. **Hub 信箱**：手机提交 `POST /api/spaces/{space}/outbox/{node}`（附件先 `PUT .../outbox/{node}/assets/{sha256}`），Owner 连上 `/ws/sync` 后收到 `mailbox` 帧，以原发送者身份经 peer API 回放，结果写回 `POST /api/spaces/{space}/mailbox/{id}`；Owner 本地 `remote_mailbox` 记录结果，重复投递不会重复执行。只允许笔记、待办、截止时间、视图、流程状态和运行“已处理”等可等待的修改，派发、运行和自动化配置必须在线。
5. **冲突处理**：手机在线保存遇到重叠修改时，在手机上三选一（另存一份 / 用手机版本 / 放弃）；经 Hub 信箱回放时遇到重叠修改，Owner 自动把手机版本另存为“(offline copy)”笔记（任务 ID 重新生成），两端都能在笔记列表看到，没有单独的桌面冲突横幅。
6. **版本号**：待办使用字段级 PATCH，未新增 revision；自动化配置只能在线修改，因此也未新增 revision。Owner 在 `peer_clock.works` 记录 Works 事件计数，作为节点描述的 `worksRevision`，Hub 据此刷新离线副本（看板、自动化、最近 100 篇笔记）。
7. **iOS 存储与通知**：沿用 GRDB 的 `kv` 表保存快照、笔记缓存（含最近活跃笔记后台预热以支撑离线全文检索）、草稿（`note-drafts`）、交接配置（`handover`）与待同步队列（`works-outbox`），没有新增数据表；附件按 SHA-256 存在 `Application Support/NoteAssets`。任务截止时间通过 `UNUserNotificationCenter` 在手机本地注册定时提醒（含推迟 15 分钟 / 1 小时及点击直达任务详情），断网离线同样准点触发。
8. **边界取舍（保留在桌面端）**：外部任务源支持在 iOS（`admin` 档）查看同步状态与报错、启停开关、手动触发立即同步与移除，不重复实现桌面端首次绑定时的多步动态探测向导（`inspect` / `preview` / `lark-preview`）；自动化运行复用现有 Hub 会话级加密 APNs 推送，不另建独立推送通道；笔记中的画板/导图节点在手机端无损透传，不在小屏提供画板编辑。

---

## 1. 已确认设计决策与核心不变量

### 1.1 四项已确认决策

1. **权限档位**：Works 与 Notes 读写归属桌面默认 **`workspace`** 档（受 `readOnlyFs` 与开放 Agent 范围约束）；**Automations 与外部任务源（TaskSources）的创建、编辑、开关、同步与手动运行（Run Now）以及 Agent 队列配置统一收口至 `admin` 档**（`workspace` 档可只读查看 Automations 计划/运行结果、处理待审批与标已处理）。
2. **错峰离线同步一步到位**：除 iOS 本地 GRDB `sync_outbox` 外，同步在 Lever Hub 增加极薄的 **`pending_mutations` + `pending_assets` 错峰暂存信箱**，覆盖「地铁断网编辑 → 出站手机联网交棒 Hub → 手机关机/锁屏 → 电脑稍后唤醒自动拉取合并」的完整闭环；无 Hub 的纯 LAN 模式自动退化为双端同网时由 iOS Outbox 直推。
3. **Notes 富文本编辑路线**：`.xml` 富文本笔记采用**本地离线打包的精简 TipTap 内核（共享桌面 [taskDocument.ts](../web/src/features/tasks/taskDocument.ts) Schema）+ 纯原生 SwiftUI 工具栏/选择器/弹窗外壳**；`.md` 源笔记采用纯原生文本编辑 + 现有 [WorkspaceMarkdownWebView.swift](../mobile/ios/Lever/Views/Workspace/WorkspaceMarkdownWebView.swift) 预览双模。
4. **多设备默认视图策略**：**默认跨设备聚合**展示 Works（收件箱 / 进行中 / 看板）与 Automations（收件箱 / 待处理 / 监控总览），每条跨设备卡片带克制灰阶设备小标，顶部提供设备筛选胶囊（单设备绑定时自动隐藏）；新建任务/笔记/自动化/任务源时默认落到当前选定设备（或主工作机）并支持表单内一键切换目标机。

### 1.2 总体架构

```mermaid
flowchart TB
    subgraph iOS["Lever iOS App（4-Tab · SwiftUI 18+ · GRDB WAL）"]
        Tabs["Chats | Works | Automations | Settings"]
        NoteEd["Notes 编辑器 · 离线 TipTap 内核 + 原生 SwiftUI 键盘栏/选择器"]
        Stores["WorksStore · NotesStore · AutomationsStore"]
        Engine["OfflineSyncEngine · sync_outbox + pending_note_assets + 3-Way Merge"]
        GRDB["AppDatabase (GRDB) · 快照表 / note_docs / Outbox / FTS5"]
        Notify["UNUserNotificationCenter（离线 Deadline 本地定时提醒）"]
    end

    subgraph Core["LeverCore.xcframework（mobile/core + internal/multinode）"]
        Router["NodeRouter · Ed25519 / TLS 1.3 钉扎 / LAN↔Hub 自动择路 / FetchBinary"]
    end

    subgraph Hub["可选 Lever Hub（薄中继 · 零 internal/app 依赖）"]
        HotCache["node_hot_pages 热缓存 · Works / Top-N Notes / Automations"]
        Mailbox["pending_mutations & pending_assets（错峰暂存信箱 · 消费即删）"]
        APNs["APNs 脱敏推送 · 自动化待处理 / 截止提醒"]
    end

    subgraph Owner["Owner Node（桌面 / 云主机 · 唯一权威）"]
        PeerAPI["/peer/v1/tasks/* & /peer/v1/automations/* + SSE"]
        Reconciler["Host Mutation Consumer · 本地权限终审 + 顶层 Block 3-Way Merge"]
        App["internal/app · SQLite + Notes 文件夹 (.xml / .md / .assets)"]
    end

    Tabs --> NoteEd
    Tabs --> Stores
    Stores <--> GRDB
    Stores --> Notify
    Stores --> Engine
    Engine --> Router
    Router <-->|"LAN 直连"| PeerAPI
    Router <-->|"在线隧道 / 热读 / 错峰交棒"| Hub
    Hub <-->|"yamux 隧道 & /ws/sync 唤醒"| PeerAPI
    Hub <-->|"拉取待同步信封与附件"| Reconciler
    PeerAPI --> App
    Reconciler --> App
```

### 1.3 七条不可破坏的不变量

1. **Owner Node 唯一权威**：Notes 文件库（`.xml` / `.md` / `.assets`）、WorkItems、TaskSources 凭据与插件进程、Automations 调度器与执行历史始终归属各自的 Owner Node；废弃旧版异构 Hub [tasks.go](../internal/hub/tasks.go) 的独立数据模型，不再维护双套 Task Schema。
2. **统一 `(nodeId, resourceId)` 寻址**：跨设备聚合仅作用于 UI 投影层，所有读写请求、GRDB 主键、Outbox 记录、Deep Link 均严格携带 `nodeId`。
3. **Hub 零业务依赖边界**：[dependencies_test.go](../internal/hub/dependencies_test.go) 守卫继续生效——`internal/hub` 不得引入 `internal/app`、`internal/notes`、`internal/provider`、`internal/workspace`；Hub 对 `pending_mutations` 仅做不透明信封存储、权限前置检查与状态追踪，绝不解析 TipTap AST 或执行业务合并。
4. **本地权限终审不可绕过**：Hub 仅做前置拦截避免无效积压，任何直接请求或错峰拉取的变更信封均必须由 Owner Node 本机执行最终 `peerPolicy`、`readOnlyFs`、开放 Agent 可见性与 `draining` 校验。
5. **离线绝不静默积压外部执行副作用**：延续 [remote-devices.md](remote-devices.md) §5.2 纪律——发给 Agent 执行（`dispatch` / `enqueue`）、自动化立即运行（`run`）、审批回答（`answer`）与外部任务源实时拉取必须在线触发，严禁离线排队到数小时后静默执行。
6. **笔记双向无损与零静默覆盖**：手机端保存任何 `.xml` 笔记绝不丢弃桌面端扩展块/属性（Callout、多栏、表格底色与合并、白板、`@Agent`、`@Note`、`taskId`）；并发冲突无法自动安全合并时绝不静默覆盖任何一端，两端均可感知并三选一消解。
7. **黑白灰阶与推送脱敏**：UI 严守 [LeverTheme.swift](../mobile/ios/Lever/Theme/LeverTheme.swift) 中性灰阶规范；APNs 推送与本地锁屏通知不泄露笔记正文或敏感指令细节。

---

## 2. 权限模型与混合版本特性协商

### 2.1 三档权限矩阵（`chat` / `workspace` / `admin`）

| 能力域 | `chat` | `workspace`（桌面默认） | `admin` | 备注 |
| --- | --- | --- | --- | --- |
| Works 聚合读（WorkItems / Views / Deadlines / Workflows / Executions / ExternalTasks / Sources 状态） | 仅可见已开放 Agent 关联的运行态任务摘要与待审批 | 完整只读 + 实时更新 | 完整只读 + 实时更新 | `chat` 档点击完整看板/笔记引导开启 `workspace` |
| WorkItems CRUD / Deadlines & Snooze / SavedViews CRUD / 任务流转（确认/完成/关闭/重开/退回/撤回/删除） | 不可写 | 完整读写 | 完整读写 | 均按 `nodeId` 归属目标机 |
| 任务派发与排队（`dispatch` / `enqueue` / `reorder`） | 不可操作 | 可派发至**已开放 Agent** | 可派发至**已开放 Agent** | 受 `draining` 守卫限制 |
| Notes 浏览 / 编辑 / 新建 / 归档 / 恢复 / `.assets` 存取 / Handover 配置 / 单任务勾选 | 不可访问 | 完整读写（`readOnlyFs=true` 时退化为只读） | 完整读写（受 `readOnlyFs` 约束） | 严禁远程更改本机 `notes-directory` |
| Automations 列表、收件箱、监控总览、Run Reader、标运行已处理（`done`）、Finding 转 WorkItem、处理运行审批 | 不可访问 | **只读查看 + 消费态交互**（标已处理 / 转待办 / 审批 / 跳对话） | 完整读 + 消费态交互 | `workspace` 档点新建/编辑/开关/立即运行提示需开启 `admin` |
| Automations **创建 / 编辑 / 启用暂停 / 归档 / 立即运行（Run Now）** | 禁止 | 禁止 | **完整可控** | 仅允许绑定目标机已开放 Agent；不返回 `sourceSecrets` 明文 |
| 外部任务源（TaskSources）**新增 / 编辑 / 删除 / Inspect / Preview / 手动同步** | 禁止 | 禁止 | **完整可控** | 涉及外部账号凭据与 `task-stdio-v1` 插件子进程执行 |
| Agent 队列策略（并发数 / 间隔 / 暂停）与全局派发设置 | 禁止 | 禁止 | **完整可控** | 修改 Agent Profile 与全局运行配置，与远程改 Agent 同档 |

### 2.2 特性标志协商（`NodeDescriptor.Features`）

在 [internal/remoteproto/types.go](../internal/remoteproto/types.go) 新增 4 个特性名，严格遵循混合版本 Rule 2：
- `works_v1`：Works 快照、WorkItems、Views、Deadlines、Workflows、Executions、Dispatch/Queue、ExternalTasks、TaskSources；
- `notes_v1`：Notes 列表/读写、原子单任务勾选、Note Handover、Note Assets 存取；
- `automations_v1`：Automations 快照、CRUD、Enable/Disable、Run Now、Runs History、Plugin EventSource/TaskSource 贡献元数据；
- `mutations_v1`：支持 Hub 错峰暂存信箱（`pending_mutations` / `pending_assets`）拉取与回执闭环。

iOS 客户端据此准确区分「目标设备版本过旧（请升级桌面端）」「目标设备未开放 `workspace`/`admin` 权限」「目标设备当前处于只读文件模式」三种提示。

---

## 3. 统一 `/peer/v1/*` 业务面、乐观锁与 SSE 扩展

所有路由统一注册在 [internal/remote/peer.go](../internal/remote/peer.go)（按领域拆分为 `peer_works.go`、`peer_notes.go`、`peer_automations.go`），由 LAN TLS 1.3 与 Hub `yamux` 隧道 100% 共享，直接调用 `internal/app` 现有方法。

### 3.1 聚合快照与业务路由

| 分组 | 方法与路径 | 最低权限 | 说明 |
| --- | --- | --- | --- |
| **聚合快照** | `GET /peer/v1/works/snapshot` | `workspace` | 单次往返返回 `workItems`、`noteSummaries`、`externalTasks`、`executions`、`workflows`、`views`、`deadlines`、`sources`、`reminderSettings`、`dispatchSettings`、`worksRevision`、`cursor` |
| **聚合快照** | `GET /peer/v1/automations/snapshot` | `workspace` | 单次往返返回 `plans`（过滤不可见 Agent 目标或标为受限，屏蔽密钥明文）、`runs`（最近 120 条）、`eventSources`（已启用插件贡献 schema）、`workingCopies`（按开放 Agent 分组）、`automationsRevision`、`cursor` |
| **Works 任务** | `POST /peer/v1/tasks/work-items`、`PATCH /peer/v1/tasks/work-items/{id}` | `workspace` | 支持客户端预生成 UUID（幂等创建）；`PATCH` 支持 `If-Revision` 乐观锁与字段级局部更新 |
| **Works 流转** | `PATCH /peer/v1/tasks/workflows/{id}`、`PUT /peer/v1/tasks/external/{id}` | `workspace` | `accept` / `close` / `reopen` / `withdraw` / `todo` / `delete` 与外部任务完成态 |
| **派发与队列** | `POST /peer/v1/tasks/dispatch`、`POST /peer/v1/tasks/{work-items\|external}/{id}/dispatch`、`POST /peer/v1/tasks/queue`、`PUT /peer/v1/tasks/queue/order` | `workspace` | 必须在线；校验 `commandId` 幂等与 Agent 开放可见性 |
| **视图与截止** | `PUT/DELETE /peer/v1/tasks/views/{id}`、`PUT/DELETE /peer/v1/tasks/deadlines/{id}`、`POST /peer/v1/tasks/deadlines/{id}/snooze`、`PUT /peer/v1/settings/task-reminders` | `workspace` | `TaskView` 沿用现有 `revision` 乐观锁 |
| **Notes 文档** | `GET/POST /peer/v1/tasks/notes`、`GET/PUT/PATCH /peer/v1/tasks/notes/{id}`、`GET/PUT /peer/v1/tasks/notes/{id}/handover` | `workspace`（写需 `!readOnlyFs`） | `PUT` 沿用 SHA-256 `version` 乐观锁，冲突返回 `409 task_note_version`；`POST` 支持客户端预生成 UUID |
| **Notes 单任务原子改** | `PATCH /peer/v1/tasks/notes/{id}/tasks/{taskId}` | `workspace`（需 `!readOnlyFs`） | **新增轻量原子接口**：服务端在 `notesMu` 下定位 `taskId` 直接修改 `done`（或 `title`）并回写磁盘，返回新 `version`；让看板左滑勾选与离线语义操作零整篇冲突 |
| **Notes 附件** | `POST /peer/v1/tasks/notes/{id}/assets`、`POST /peer/v1/tasks/note-assets`、`GET /peer/v1/tasks/note-assets/{asset}` | `workspace`（写需 `!readOnlyFs`） | 上传支持按内容寻址去重（已存在直接返回）；下载经 `LeverCore_FetchBinary` 原始字节直出，返回 `Cache-Control: immutable` |
| **外部源管理** | `GET /peer/v1/tasks/sources/schema`、`POST /peer/v1/tasks/sources/{inspect\|preview}`、`GET /peer/v1/tasks/sources/lark-preview`、`POST/PUT/DELETE /peer/v1/tasks/sources[/{id}]`、`POST /peer/v1/tasks/sources/{id}/sync` | `admin` | `schema` 仅暴露已启用插件的 `taskSources` 贡献清单，不暴露任何插件内部密钥或路径 |
| **队列与全局派发配置** | `PATCH /peer/v1/agents/{id}/task-queue`、`PUT /peer/v1/settings/task-dispatch` | `admin` | 修改 Agent 并发槽/启动间隔/暂停与默认派发会话模式 |
| **Automations 控制与配置** | `POST/PUT/PATCH/DELETE /peer/v1/tasks/automations[/{id}]`、`POST /peer/v1/tasks/automations/{id}/run`、`GET /peer/v1/tasks/automations/{id}/history` | 读 `workspace` / 写与运行 `admin` | `PUT` 增加 `revision` 乐观锁；`PATCH /peer/v1/tasks/automation-runs/{id}`（标已处理）归属 `workspace` |

### 3.2 乐观锁补齐与 SSE 实时事件打通

1. **后端轻量版本补齐**：
   - 在 [internal/store/store.go](../internal/store/store.go) 与 [internal/model/tasks.go](../internal/model/tasks.go) / [automations.go](../internal/model/automations.go) 中为 `WorkItem` 与 `Automation` 增加单调 `revision int64`（兼容旧数据默认为 `1`）；仅当请求携带 `expectedRevision > 0` 且不匹配时返回 `409`，不破坏现有桌面调用。
   - 在 `peer_clock` 增加 `works_revision` 与 `automations_revision`，任一相关表写事务同步递增，用于 Hub 热缓存增量判定。
2. **扩展 `GET /peer/v1/events`**：
   - 支持查询参数 `?scope=all`（旧客户端不带参数仍保持只收 Chat 事件，100% 向后兼容）；
   - 当 `scope=all` 且调用方拥有 `workspace` 及以上权限时，放行 `task-note`、`note-handover`、`work-items`、`external-tasks`、`task-workflow`、`task-views`、`task-deadlines`、`task-reminder-settings`、`task-dispatch-settings`、`task-sources`、`automations`、`automation-runs` 事件（均打上 `nodeId`），使桌面 ↔ 手机两端任何改动在 200ms 内实时同步。

---

## 4. 双层离线同步引擎：iOS Outbox + Hub 错峰暂存信箱

### 4.1 三级操作一致性分级

| 一致性级别 | 涵盖操作 | 手机断网 / 目标机离线时行为 | 恢复在线后处理 |
| --- | --- | --- | --- |
| **Tier 1：本地优先可离线读写** | Notes 新建/编辑/归档/恢复、离线插图、单任务勾选、WorkItem CRUD、Deadline 设/清/Snooze、TaskView CRUD、Workflow 轻流转（`close`/`reopen`/`todo`/`delete`/`accept`）、Automation 配置草稿（`admin`） | 立即更新 GRDB 与 UI，写入 `sync_outbox`（按实体合并压缩）；若手机有网且绑定 Hub 而电脑离线，立即交棒至 Hub `pending_mutations` | 电脑在线直推 `/peer/v1/*`；若已交棒 Hub，由电脑唤醒后自动拉取应用并回写回执 |
| **Tier 2：离线本地降级能力** | Deadline 定时提醒、FTS5 全文检索笔记与待办、已缓存图片/附件查看 | 未完成任务 Deadline 注册至 iOS `UNUserNotificationCenter` 本地通知；本地 GRDB 支撑全量离线搜索与浏览 | 上线后根据最新 `done`/`snoozedUntil` 自动对齐增删本地通知 |
| **Tier 3：仅限在线（禁离线盲发）** | 派发任务给 Agent（`dispatch`/`enqueue`）、Automation 立即运行（`run`）、审批/回答 Request、外部任务源 `inspect`/`preview`/`sync` | 按钮显式置灰并提示「设备离线，恢复连接后可执行」；允许离线预设 WorkItem 的 `assigneeAgentId` 与派发附言草稿 | 恢复在线后由用户主动一键确认触发 |

### 4.2 Hub 热缓存扩展（离线秒读最新数据）

复用 [internal/hub/hot_cache.go](../internal/hub/hot_cache.go) 的 `node_hot_pages` 增量拉取机制：
- `GET /peer/v1/cache/index` 扩展返回 `worksRevision`、`automationsRevision` 与 `noteVersions: map[noteId]sha256`（仅含 `state == active` 且大小 ≤ 1 MiB 的最近活跃笔记，上限如 50 篇，按修改时间排序）；
- Hub `refreshHot` 仅在 revision 或单篇 SHA-256 变化时，通过 `yamux` 拉取并更新：
  - `works/snapshot`
  - `automations/snapshot`
  - `tasks/notes/{id}`（单篇精确按哈希增量更新，避免无关编辑触发整库重拉）
- 当 Owner Node 离线时，`GET /api/spaces/{space}/nodes/{node}/{route}` 命中上述热页直接返回并携带 `X-Lever-Source: cache` 头，iOS 与本地 GRDB 合并展示。

### 4.3 Hub 错峰暂存信箱（`pending_mutations` + `pending_assets`）

解决核心痛点：**用户在无网环境（地铁/飞机）用 iPhone 改完笔记或新建待办 → 出站手机恢复联网但家里的 Mac 正合盖休眠 → 手机锁屏甚至关机 → 回家打开 Mac 立刻看到手机上的全部修改**。

```mermaid
sequenceDiagram
    participant iPhone as iPhone (OfflineSyncEngine)
    participant Hub as Lever Hub (Mailbox)
    participant Mac as Mac Owner Node (Reconciler)

    Note over iPhone: 1. 地铁离线编辑 Note + 插入相册图片
    iPhone->>iPhone: 算图片 SHA-256，写 GRDB note_docs + sync_outbox + pending_note_assets
    Note over iPhone: 2. 出站恢复蜂窝网，此时 Mac 合盖离线
    iPhone->>Hub: PUT /api/spaces/{s}/nodes/{mac}/mutations/assets/{sha256}
    Hub-->>iPhone: 200 OK (暂存至 pending_assets, TTL 7d)
    iPhone->>Hub: POST /api/spaces/{s}/nodes/{mac}/mutations (opId, entity, baseVersion, baseContent, payload, requiredAssets)
    Hub->>Hub: 校验目标 Node 缓存 AccessLevel & 配额，落盘 status='queued'
    Hub-->>iPhone: 200 OK (status='queued', seq=42)
    Note over iPhone: iPhone 可随时退出/锁屏，数据已安全交棒

    Note over Mac: 3. 3 小时后用户打开 Mac，连上 /ws/sync
    Hub-->>Mac: WS Frame {"type":"pending_mutations"}
    Mac->>Hub: GET /api/spaces/{s}/nodes/{mac}/mutations/pending
    Hub-->>Mac: [op_42 (requiredAssets=[sha256])]
    Mac->>Hub: GET /api/spaces/{s}/nodes/{mac}/mutations/assets/{sha256}
    Mac->>Mac: 校验字节 SHA-256 一致 → 原子写入本地 Notes/.assets/{sha256}
    Mac->>Mac: 本地二次校验 peerPolicy + readOnlyFs + 乐观锁 / 顶层 Block 3-Way Merge
    alt 无冲突或 3-Way 自动合并成功
        Mac->>Mac: 原子落盘 Notes/*.xml → 触发本地 SSE task-note（桌面 UI 即刻刷新）
        Mac->>Hub: POST /mutations/{opId}/result (status='applied', newVersion)
        Hub->>Hub: 更新状态 + 立即删除已消费的 pending_assets 与大正文
        Hub-->>iPhone: SSE / 下次刷新收到 applied(newVersion) → 推进本地 baseVersion
    else 同块重叠冲突
        Mac->>Mac: 写入本机 pending_remote_conflicts 表（桌面端弹出冲突提示条）
        Mac->>Hub: POST /mutations/{opId}/result (status='conflict', remoteVersion, remoteSnapshot)
        Hub-->>iPhone: SSE / 下次刷新收到 conflict → iPhone 也可弹出冲突解决 Sheet
    end
```

#### Hub 侧新增表结构（[internal/hub/store.go](../internal/hub/store.go) 增量迁移）
```sql
CREATE TABLE IF NOT EXISTS pending_mutations (
    space_id       TEXT NOT NULL,
    target_node_id TEXT NOT NULL,
    op_id          TEXT NOT NULL,
    seq            INTEGER NOT NULL,
    actor_user_id  TEXT NOT NULL,
    origin_device  TEXT NOT NULL,
    entity_kind    TEXT NOT NULL, -- note | note_task | work_item | deadline | view | workflow | automation
    entity_id      TEXT NOT NULL,
    op_type        TEXT NOT NULL, -- create | update | patch | delete | state
    required_level TEXT NOT NULL, -- workspace | admin
    base_version   TEXT NOT NULL DEFAULT '',
    required_assets TEXT NOT NULL DEFAULT '[]', -- JSON array of sha256
    payload        BLOB NOT NULL, -- 不透明 JSON（Note 含 baseContent + localContent，便于 Mac 端 3-Way 合并）
    status         TEXT NOT NULL DEFAULT 'queued', -- queued | claimed | applied | conflict | rejected
    result         BLOB,          -- Mac 回写的 {newVersion, error, remoteVersion, remoteSnapshot}
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL,
    PRIMARY KEY (space_id, target_node_id, op_id),
    FOREIGN KEY (space_id, target_node_id) REFERENCES devices(space_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_pending_mutations_order
    ON pending_mutations(space_id, target_node_id, status, seq);

CREATE TABLE IF NOT EXISTS pending_assets (
    space_id       TEXT NOT NULL,
    target_node_id TEXT NOT NULL,
    sha256         TEXT NOT NULL,
    filename       TEXT NOT NULL,
    size           INTEGER NOT NULL,
    data_path      TEXT NOT NULL, -- 落盘到 Hub dataDir/pending-assets/<sha256>，不撑爆 hub.db
    expires_at     INTEGER NOT NULL,
    PRIMARY KEY (space_id, target_node_id, sha256),
    FOREIGN KEY (space_id, target_node_id) REFERENCES devices(space_id, id) ON DELETE CASCADE
);
```

#### 关键工程守卫
1. **配额与自动清理**：单附件 ≤ 20 MiB（与 `app.MaxNoteAssetBytes` 对齐），单节点 `pending_assets` 总量上限 100 MiB，`pending_mutations` 队列上限 500 条；TTL 7 天定期清理；Mac 回写 `applied` 后立即删除已不再被引用的 `pending_assets` 文件并清空 `payload` 仅保留轻量回执供手机确认（保留 7 天或待手机显式 `DELETE /mutations/{opId}/ack`）。
2. **竞态与同实体保序**：
   - iOS 本地对同一实体离线连续编辑先做本地合并压缩（Coalescing）；
   - 若 `op_1` 已交棒 Hub 且处于 `queued`（尚未被 Mac `claimed`），手机继续修改同一 Note 可提交 `supersedes: op_1` 原子替换 `op_1` 的 `localContent`（保留原始 `baseVersion`/`baseContent`）；若 `op_1` 已被 Mac `claimed`，新编辑生成 `op_2` 顺延排队，Mac 严格按 `seq` 串行消费。
3. **纯 LAN 无 Hub 模式兼容**：若节点仅通过直连 Peer 配对且无 Hub，`OfflineSyncEngine` 跳过交棒步骤，将变更保留在 iOS GRDB `sync_outbox`；一旦检测到节点 LAN 上线即直连 `/peer/v1/*` 按相同依赖序冲刷并执行同等 3-Way 合并逻辑。

---

## 5. Notes 双向无损编辑与 3-Way 合并方案

### 5.1 离线精简 TipTap 内核与 SwiftUI 桥接

1. **共享 Schema 构建（零代码复制）**：
   - 在 [web/vite.config.ts](../web/vite.config.ts) 新增 `--mode mobile-note`（入口 `web/mobile-note.html` + `web/src/mobile-note/main.tsx`），直接 import [taskDocument.ts](../web/src/features/tasks/taskDocument.ts) 的 `taskNoteExtensions`、`taskBlocks`、`noteTaskIndex` 与新增的块级 3-Way 合并模块，剔除 Monaco、Drawnix 画布、侧栏等桌面重组件；
   - 打包产物输出至 `mobile/ios/Lever/Resources/NoteEditor/`（单目录静态文件，由 [generate-xcodeproj.py](../mobile/ios/generate-xcodeproj.py) 编入主 App Bundle，并在 [Makefile](../Makefile) 的 `mobile-ios` / `mobile-ios-simulator` 流程中自动构建）；
   - 零外网请求、纯本地 `lever-note://editor/index.html` 加载，冷启动 < 80ms，完全支持断网启动与编辑。
2. **自定义 `WKURLSchemeHandler`（`lever-note://`）**：
   - `lever-note://editor/*` → 读取 App Bundle 内置编辑器静态资源；
   - `lever-note://asset/{sha256}` → 优先查本地 `pending_note_assets` 沙盒 → 再查 `Nuke` 磁盘缓存 → 未命中且在线时走 `LeverCore_FetchBinary` 拉取 `/api/nodes/{nodeId}/tasks/note-assets/{sha256}` 并写入磁盘缓存；
   - **安全不变量**：遵循 [ios-app-architecture.md](ios-app-architecture.md) §1.1，严禁自动请求文档中任意外部 `http(s)` 图片 URL，外链图展示安全占位，点击才用外部浏览器打开。
3. **双向 JS ↔ Swift 桥接协议（`WKScriptMessageHandler: leverNote`）**：
   - **Swift → JS**：`loadDoc(docJSON, agents, noteSummaries, theme)`、`applyRemoteDoc(docJSON)`（走增量 `taskDocumentChange` 保留光标与撤销栈）、`execCommand(cmd, args)`（加粗/高亮/切换标题/插待办/插表格/插 `@Agent`/`@Note`/插 `noteAsset`）、`scrollToTask(taskId)`、`findText(query)`；
   - **JS → Swift**：`docChanged(docJSON, dirty)`（节流 300ms 写 GRDB，500ms–2s 触发在线保存或 Outbox 落盘）、`selectionState(activeMarks, blockType, canUndo, canRedo)`（驱动原生键盘工具栏高亮）、`openMentionPicker(kind: "agent"|"note", query)`、`tapTaskAction(taskId, kind: "detail"|"dispatch"|"chat")`、`tapNoteLink(noteId)`、`tapAsset(sha256, isImage)`、`tapWhiteboardPreview(previewPath, title)`。
4. **纯原生 SwiftUI 外壳**：
   - 顶部导航栏：返回、同步状态微标（已同步 / 本地待同步 / 冲突警示）、大纲、反链、Handover 设置、更多菜单（项目归属 / 归档 / 删除 / 导出 Markdown / 分享）；
   - 标题栏与项目标签行：原生 `TextField` 直接置顶于编辑器上方；
   - 键盘上方原生工具栏：横向可滚动极简黑白灰胶囊——`待办 [ ]`、`@提及`、`图片/拍照`、`标题`、`列表`、`粗体/高亮/行内代码`、`引用/代码块/高亮块`、`撤销/重做`、`收起键盘`；
   - `.md` 源笔记：不启动 TipTap，直接复用原生多行等宽编辑 + 现有 `WorkspaceMarkdownPreview` 一键切换阅读/编辑。

### 5.2 顶层 Block 级 3-Way 自动合并与双端冲突闭环

桌面端现有 `mergeTaskDocuments`（[taskDocument.ts](../web/src/features/tasks/taskDocument.ts#L259-L277)）仅通过 `findDiffStart` / `findDiffEnd` 计算单个 `ReplaceStep`：离线期间若手机同时改了文档第 1 段和第 20 段，单区间会覆盖整篇文档导致误判冲突。

升级为**顶层 Block 级 3-Way Merge**（在 Go 端 `internal/notes/merge.go` 实现，供 Owner Node 消费 Hub 信封与 iOS 端共享同等语义；前端可同步复用）：
1. **元信息字段合并**：`title`、`project` 各自独立做 3-Way 标量合并（如手机改标题、电脑改正文 → 自动合并）。
2. **顶层 Block 对齐与合并**：
   - 为每个顶层 `notes.Node` 提取稳定锚点：优先使用 `paragraph.attrs.taskId`（或 `listItem` 首段 `taskId`），普通块使用规范 JSON 哈希做 LCS（最长公共子序列）对齐 `base` / `local` / `remote`；
   - 对齐后的每一段区间：
     - 仅 `local` 改动 → 采用 `local`；
     - 仅 `remote` 改动 → 采用 `remote`；
     - 两端做出完全相同改动 → 采用其一；
     - 对同一 `listItem` 仅一端改 `done` 状态、另一端改子段落文本 → 合并属性与内容；
     - **两端均修改了同一个非任务块或同一任务标题且结果不同** → 判定为冲突（标记冲突块索引供对比展示）。
   - 合并结果统一过 `notes.Markers(merged)` 校验（杜绝重复 `taskId` 或非法节点）。
3. **双端都能消解的冲突闭环**：
   - 无论是手机直连遇到 `409` 且 3-Way 失败，还是 Mac 从 Hub 错峰拉取后 3-Way 失败，**均不覆盖原文件**，保存冲突快照并标记 `status = conflict`；
   - **在 iPhone 端**：笔记列表与笔记顶部显示琥珀色「同步冲突」提示，点击弹出原生对比 Sheet（高亮差异块），提供三选一：
     - **保留两份（默认推荐）**：将手机修改另存为新笔记副本（标题附 `（来自 iPhone 冲突副本）`，自动重置副本内全部 `taskId`），原笔记同步为桌面最新；
     - **以手机版本覆盖桌面**：基于最新 `remoteVersion` 重新提交；
     - **放弃手机修改，采用桌面版本**。
   - **在桌面端**：若用户先回到电脑打开该笔记，顶部同步展示非破坏性冲突横幅「收到来自 iPhone 的离线修改，与当前内容存在冲突」，提供同等三选一处理；任一端解决后自动清除另一端冲突态。

---

## 6. Works 移动端详细设计（90%+ 核心能力）

### 6.1 信息架构与跨设备聚合

底部 Tab 栏为 **「工作」**（角标展示跨设备总 Inbox 待处理数）：
- **顶部固定区**：标题「工作」+ 设备切换胶囊（`全部` / `MacBook Pro` / `云主机 D`，单设备自动隐藏）+ 同步队列徽章（存在离线待同步或冲突项时显示，点击查看 `SyncOutboxSheet`）+ `＋` 快速新建菜单（`新建待办` / `新建笔记` / `新建视图` / `添加任务源（admin）`）。
- **四段二级切换栏**：`聚焦` | `看板` | `笔记` | `源`（全部支持顶部搜索过滤）。

### 6.2 各子视图能力明细

1. **聚焦（Focus）**：
   - **收件箱（Inbox）**：按 [taskBoardModel.ts](../web/src/features/tasks/taskBoardModel.ts#L108-L135) 同款优先级聚合全部设备的 `request` → `attention` → `deadline` → `review` → `unconfirmed` 任务；
     - 待审批项直接在卡片内展示审批内容与「允许 / 拒绝 / 回答」按钮；
     - 支持右滑一键完成/验收、左滑推迟明天或派发给 Agent。
   - **进行中（Active）**：顶部横向滑动展示各 Agent 的消费槽位卡片（`运行中/并发上限`、排队数、冷却倒计时、暂停态；`admin` 档点击可调并发/间隔/暂停），下方列出全部 `running` / `attention` / `queued` 任务，支持排队顺序调整（`ReorderTaskQueue`）与一键跳对话。
2. **看板与保存视图（Board & Saved Views）**：
   - 视图栏：左侧下拉切换「全部任务」与各设备已保存的 `TaskView`（支持新建、重命名、保存修改、删除）；右侧提供「状态分段列表 / 可横滑紧凑列」视图切换与「筛选与排序」Sheet（完整支持 `status` / `project` / `agent` / `note` / `source` / `kind` / `remote` / `due` 8 维筛选 + 按状态/项目/Agent 分组 + 按截止日期/优先级排序）。
   - **统一任务详情页（`BoardTaskDetailSheet`）**：
     - 完整覆盖 `workItem`、`note`、`external`、`automation` 四类任务；
     - WorkItem 支持全字段编辑（标题、Markdown 正文、项目、优先级 `urgent/high/medium/low`、指派 Agent、完成态）与跳转来源 Run（`origin`）；
     - 通用 Deadline 选择器：快速预设（今天/明天/下周一/具体日期时刻）、提醒提前量多选（`remindOffsets` / 静音）、一键推迟到明天、Snooze 稍后提醒；
     - 全生命周期按钮：确认提议（`accept`）、完成、关闭、重开、退回待办、撤回队列、删除；
     - 派发面板（`TaskDispatchSheet`）：选定目标机与开放 Agent、Worktree（WorkingCopy）、模型/推理强度/权限覆盖（`Selection`）、附言，支持「立即派发」或「加入队列」。
3. **笔记（Notes）**：
   - 跨设备聚合浏览与 FTS5 离线全文搜索（每条带设备小标、项目标、Markdown 标、未同步/冲突状态点），支持筛选活跃 / 归档 / 废纸篓恢复；
   - 点击进入第 5 节的笔记编辑页，完整支持 Handover 设置（默认 Agent、目标 Chat、一键派发开关）、大纲跳转、反链查看与笔记内任务行一键派发。
4. **外部任务源（Sources）**：
   - 展示各节点已接入的 `TaskSource` 列表（启用状态、上次同步时间、异常提示）；
   - `workspace` 档只读查看；**`admin` 档**支持启用/停用、手动同步、删除、编辑与新增——通过**通用 8 字段动态表单渲染器**（覆盖 [internal/model/tasks.go](../internal/model/tasks.go#L312-L328) 中 `toggle` / `multiToggle` / `switch` / `text` / `textarea` / `select` / `multiSelect` / `code`），驱动 `inspect` / `preview` / `lark-preview`，零硬编码支持 GitHub、飞书任务及所有未来插件源。
5. **明确排除边界（<10% 桌面专属）**：Drawnix 矢量白板画布绘制编辑（手机端支持高清 `previewPath` 缩放查看并无损透传原始 JSON）、修改本机 `notes-directory` 路径、桌面宽屏 5 列跨列拖拽、表格列宽与多栏比例拖拽。

---

## 7. Automations 移动端详细设计（95%+ 核心能力）

底部 Tab 栏为 **「自动化」**（角标展示跨设备待处理异常与审批数）：
- **顶部固定区**：标题「自动化」+ 设备切换胶囊（`全部` / 设备 A / 设备 B）+ `＋` 新建计划按钮（目标机未开 `admin` 档时点击弹出清晰权限引导，告知去对应电脑「设置 → 远程与设备」切至 `admin`）。
- **三段二级切换栏**：`收件箱` | `待处理` | `计划与监控`。

### 7.1 工作台三视图与 Run Reader

1. **收件箱（Inbox）**：跨设备按天分组的自动化运行卡片流（顶部提供「显示静默运行」开关），展示计划名、设备标签、Agent 头像、触发方式、状态胶囊、摘要、PR 列表、代码变更统计（`+N / -M`）、关联 WorkItems 与审批提醒。
2. **待处理（Attention）**：聚焦所有需要人工介入的运行（待审批、失败/异常、存在未完成关联任务）以及配置报错或插件停用的计划。
3. **计划与监控（Monitor & Plans）**：
   - 顶部紧凑态势条（活跃计划数、多目标计划数、待处理数、静默数）；
   - 按「推送交付」「静默巡检」「已暂停」分组展示所有计划，每行包含近 14 次运行迷你 Sparkline（纯 SwiftUI `Canvas` 绘制）、下次运行时间、启用开关（`admin`）与一键运行按钮（`admin`）。
4. **运行详情阅读器（`AutomationRunReaderView`）**：
   - 多目标计划支持顶部 Target 筛选胶囊；
   - 完整展示触发元信息、事件原始 Payload（可展开复制）、Summary（走现有 `MarkdownContentView`）、ReportItems（每条支持一键**「转为 Works 待办」**）、PR 链接、变更文件与原生 Diff（直接复用 [RunChangesSheetView.swift](../mobile/ios/Lever/Views/Chat/RunChangesSheetView.swift) 与 [UnifiedDiffView.swift](../mobile/ios/Lever/Views/Workspace/UnifiedDiffView.swift)）；
   - 底部操作栏：跳转对应 Chat/Topic 对话、原地审批待处理 Request、标为已处理（`done`，`workspace` 可用）、停止/暂停运行中的 Run。

### 7.2 计划创建与全量配置（`admin` 档可写，`workspace` 档只读）

点进单个计划切换「运行记录」与「配置」两栏；新建与配置表单 100% 对齐 [AutomationEditor.tsx](../web/src/features/automations/AutomationEditor.tsx) 与 [AutomationConfigView.tsx](../web/src/features/automations/AutomationConfigView.tsx)：
1. **基础与指令**：目标运行设备（新建时可选，仅列开放 `admin` 且支持 `automations_v1` 的在线/已绑定节点）、名称（≤80 字）、全局 Prompt（≤32 KiB）。
2. **触发器（Trigger）**：
   - **定时调度（Schedule）**：完整支持全部 5 种频率——一次性（原生 `DatePicker` 日期+时间）、每天、每周（7 天多选胶囊）、每月（1–31 日）、固定间隔（分钟/小时）+ 可搜索 IANA 时区选择器 + 下次运行时间实时预览；
   - **事件驱动（Event）**：自定义 Webhook（展示并一键复制 `eventUrl` 与 `eventToken`、显示 `pendingEvents` 计数）+ 目标机已启用插件的 Event Sources（动态渲染普通字段与密码掩码 `secret` 字段，已存密钥展示「已保存」占位不回显明文）+ `batchSize`（1–50）。
3. **执行目标与运行时（Targets & Runtime）**：
   - 支持单目标与最多 20 个多目标无缝增删；
   - 每个 Target 独立配置：Agent、可选工作目录/Worktree（`workingCopyId`）、运行时覆写（Provider / Model / Effort / Speed / Permission，复用现有 `ModelPickerSheetView` 交互）、补充提示词（`target.prompt`）、独立启用开关、单独试跑（`runTarget`）。
4. **会话去向（Destination）**：模式选择（`topic` 新话题 / `chat` 复用会话 / `newChat` 每次新对话）；单目标复用模式支持「专属对话」与「已有对话（可搜索选择该 Agent 的 Chat）」。
5. **交付与降噪策略**：交付模式（`deliver` / `audit` / `propose` / `curate`）、通知策略（`always` / `actionable` / `silent`）、自动创建 Works 待办（`workItem` Switch）；底部提供「立即运行」与「归档计划」。
6. **离线编辑行为**：`admin` 档节点离线时允许修改配置草稿并入 `sync_outbox`（或交棒 Hub），上线提交时校验 `revision` 乐观锁；若桌面端同时改过该计划，弹出字段级差异对比供用户确认，不静默覆盖。

---

## 8. iOS 导航、GRDB 存储与模块拆分

### 8.1 底部 4-Tab 与跨端路由

改造 [LeverApp.swift](../mobile/ios/Lever/App/LeverApp.swift#L100-L240)：
- `RootTab` 扩展为 `.chats`（聊天）、`.works`（工作，带 Inbox 角标）、`.automations`（自动化，带 Attention 角标）、`.settings`（设置，增加「Works 默认提醒与派发设置」与「离线同步队列诊断」入口）；
- 扩展 `leverdevice://open` Deep Link 协议支持：
  - `leverdevice://open?device={nodeId}&tab=works&task={taskId}&record={record}&note={noteId}`
  - `leverdevice://open?device={nodeId}&tab=notes&note={noteId}`
  - `leverdevice://open?device={nodeId}&tab=automations&plan={planId}&run={runId}`
- Hub APNs 推送（[push_providers.go](../internal/hub/push_providers.go)）扩展两类脱敏提醒：自动化待处理/可操作交付、任务临期提醒，严格沿用「桌面端活跃时静默」策略。

### 8.2 GRDB 增量 Schema 迁移（[AppDatabase.swift](../mobile/ios/Lever/Core/Database/AppDatabase.swift)）

新增 migration `works-automations-v1`（不改动现有 `kv` / `records` / `run_steps` 表）：

| 表名 | 核心列与主键 | 用途 |
| --- | --- | --- |
| `works_snapshots` | `node_id TEXT PRIMARY KEY`, `revision INTEGER`, `cursor INTEGER`, `payload BLOB`, `updated_at INTEGER` | 每节点最新 Works 聚合快照（WorkItems / Views / Deadlines / Workflows / Executions / ExternalTasks / Sources / Settings） |
| `note_docs` | `node_id TEXT`, `note_id TEXT`, `path TEXT`, `title TEXT`, `project TEXT`, `state TEXT`, `is_markdown INTEGER`, `base_version TEXT`, `base_content BLOB`, `local_content BLOB`, `dirty INTEGER`, `conflict_remote BLOB`, `updated_at INTEGER`, `PRIMARY KEY(node_id, note_id)` | 笔记全文本地缓存 + 离线三元组 `(base_version, base_content, local_content)` + 冲突远端快照 |
| `works_search` | `FTS5(entity_key UNINDEXED, node_id UNINDEXED, kind UNINDEXED, title, body, tokenize='unicode61')` | 索引全部缓存的 Notes 纯文本与 WorkItems/ExternalTasks，复用 `AppDatabase.searchTerms` 中文分词实现离线 50ms 内秒搜 |
| `automations_snapshots` | `node_id TEXT PRIMARY KEY`, `revision INTEGER`, `cursor INTEGER`, `payload BLOB`, `updated_at INTEGER` | 每节点最新 Automations 计划、运行记录与插件贡献元数据 |
| `sync_outbox` | `op_id TEXT PRIMARY KEY`, `node_id TEXT`, `entity_kind TEXT`, `entity_id TEXT`, `op_type TEXT`, `required_level TEXT`, `base_version TEXT`, `required_assets TEXT`, `payload BLOB`, `hub_seq INTEGER`, `status TEXT`, `last_error TEXT`, `retry_count INTEGER`, `created_at INTEGER`, `updated_at INTEGER` | 持久化离线变更队列（`local_pending` / `hub_queued` / `applied` / `conflict` / `failed`） |
| `pending_note_assets` | `node_id TEXT`, `sha256 TEXT`, `filename TEXT`, `local_path TEXT`, `status TEXT`, `created_at INTEGER`, `PRIMARY KEY(node_id, sha256)` | 离线插入图片的本地内容寻址暂存表，确保资产先于文档上传 |

解绑设备时，`retainDeviceScopes` 同步级联清理以上 6 张表对应 `node_id` 的全部数据及沙盒临时图片文件。

### 8.3 iOS 模块目录规划

遵循 [ios-app-architecture.md](ios-app-architecture.md) §3.2 领域拆分原则，不继续膨胀 `LeverStore.swift`：

```text
mobile/ios/Lever/
├── Store/
│   ├── WorksStore.swift                # 跨设备 Works 投影、Inbox/Active/Board、SavedViews、Deadlines 本地通知
│   ├── NotesStore.swift                # Notes 缓存、离线草稿、内容寻址资产暂存、冲突消解
│   ├── AutomationsStore.swift          # 跨设备 Automations 投影、Monitor、配置编辑与 Run Reader
│   └── OfflineSyncEngine.swift         # 统一网络/节点状态监听、Outbox 合并冲刷、Hub 错峰交棒与回执对账
├── Views/
│   ├── Works/
│   │   ├── WorksHomeView.swift         # Works Tab 容器（设备胶囊 / Outbox 状态 / 4 段切换）
│   │   ├── WorksFocusView.swift        # 收件箱 + 进行中 + Agent 并发槽条
│   │   ├── WorksBoardView.swift        # 状态分段列表 / 紧凑列 / 视图切换 / 8 维筛选 Sheet
│   │   ├── BoardTaskDetailSheet.swift  # 4 类任务统一详情、Deadline 选择器、WorkItem 编辑
│   │   ├── TaskDispatchSheet.swift     # 派发 / 入队面板（Agent / Worktree / Selection / 附言）
│   │   ├── TaskSourcesView.swift       # 任务源列表、详情与通用 8 字段动态表单渲染器（admin）
│   │   └── SyncOutboxSheet.swift       # 待同步队列与冲突集中处理面板
│   ├── Notes/
│   │   ├── NotesListView.swift         # 跨设备笔记列表、归档/废纸篓、离线同步徽标
│   │   ├── NoteEditorView.swift        # 笔记页（原生标题/导航/键盘工具栏 + TipTap WebView 或 .md 原生）
│   │   ├── NoteTipTapWebView.swift     # 离线 WKWebView + lever-note:// scheme handler + JS Bridge
│   │   ├── NoteHandoverSheet.swift     # 笔记交接设置（Agent / Chat / 一键派发）
│   │   └── NoteConflictSheet.swift     # 块级差异对比与三选一冲突消解 Sheet
│   └── Automations/
│       ├── AutomationsHomeView.swift   # Automations Tab 容器（收件箱 / 待处理 / 计划与监控）
│       ├── AutomationMonitorView.swift # 监控总览 + 14 天 Sparkline + 快捷控制
│       ├── AutomationPlanDetailView.swift # 单计划「运行记录 / 配置」双栏页
│       ├── AutomationEditorSheet.swift # 95%+ 全量配置与新建表单（admin）
│       └── AutomationRunReaderView.swift # Run 详情阅读器、Finding 转待办、Diff 复用
└── Resources/
    └── NoteEditor/                     # Vite --mode mobile-note 离线打包产物
```

---

## 9. 改动总览、分阶段路线与验收标准

### 9.1 涉及改动模块清单

| 层级 | 模块 / 文件 | 改动摘要 |
| --- | --- | --- |
| **共享模型与笔记核心** | [internal/model/tasks.go](../internal/model/tasks.go)、[automations.go](../internal/model/automations.go)、`internal/notes/merge.go`（新增）、[internal/app/task_notes.go](../internal/app/task_notes.go) | 为 `WorkItem`/`Automation` 增加 `revision`；新增顶层 Block 级 3-Way 合并与 `PatchTaskNoteTask` 原子单任务修改接口 |
| **Peer 协议与 Host 消费端** | `internal/remote/peer_works.go`、`peer_notes.go`、`peer_automations.go`、`mutation_consumer.go`（新增）、[peer.go](../internal/remote/peer.go)、[remoteproto/types.go](../internal/remoteproto/types.go) | 暴露 Works/Notes/Automations `/peer/v1/*` 与聚合快照；扩展 SSE 非 Chat 事件；实现 Owner Node 拉取 Hub 错峰信封并执行本地终审与 3-Way 合并；桌面端提示远端冲突横幅 |
| **Hub 热缓存与错峰信箱** | [internal/hub/store.go](../internal/hub/store.go)、[hot_cache.go](../internal/hub/hot_cache.go)、[sync.go](../internal/hub/sync.go)、`internal/hub/mutations.go`（新增）、[push_providers.go](../internal/hub/push_providers.go) | 扩展 `node_hot_pages` 缓存 Works/Top-N Notes/Automations；落地 `pending_mutations` & `pending_assets` 错峰信箱与 `/ws/sync` 唤醒；扩展自动化/截止 APNs 推送；保持 `TestHubHasNoExecutorDependencies` 通过 |
| **Mobile Core & Web 内核** | [mobile/core/main.go](../mobile/core/main.go)、[internal/multinode/mobile.go](../internal/multinode/mobile.go)、[web/vite.config.ts](../web/vite.config.ts)、`web/src/mobile-note/*`（新增）、[Makefile](../Makefile) | 支持二进制拉取 Note Assets 与 Hub Mailbox 请求路由；新增 `vite --mode mobile-note` 构建离线精简 TipTap 内核包 |
| **iOS 客户端** | [generate-xcodeproj.py](../mobile/ios/generate-xcodeproj.py)、[LeverApp.swift](../mobile/ios/Lever/App/LeverApp.swift)、[AppDatabase.swift](../mobile/ios/Lever/Core/Database/AppDatabase.swift)、`Store/*`、`Views/Works/*`、`Views/Notes/*`、`Views/Automations/*` | 4-Tab 导航、GRDB 迁移与 FTS5、离线同步引擎、Works/Notes/Automations 完整原生界面与离线 TipTap 桥接 |

### 9.2 分阶段实施路线

1. **Phase 1：Go 协议层、Hub 热缓存与错峰暂存信箱**
   - 补齐 `WorkItem`/`Automation` `revision`、`internal/notes/merge.go` 顶层 Block 3-Way Merge、`PatchTaskNoteTask` 原子接口；
   - 落地 `/peer/v1/*`（`works_v1` / `notes_v1` / `automations_v1` / `mutations_v1`）、严格按 `chat` / `workspace` / `admin` 鉴权、打通 SSE 非 Chat 事件；
   - 落地 Hub 热缓存扩展与 `pending_mutations` / `pending_assets` 错峰闭环 + Owner Node 消费端与桌面冲突提示；全量补齐 `go test -race ./internal/...` 与权限/依赖守卫单测。
2. **Phase 2：iOS 离线引擎 + Works 核心与跨设备聚合**
   - 升级 GRDB Schema 与 FTS5、实现 `OfflineSyncEngine`、将主导航升级为 4-Tab；
   - 交付 Works 聚焦（Inbox / Active）、看板与 SavedViews、4 类任务统一详情、WorkItem CRUD、Deadline 与本地定时通知、派发与队列管理、`admin` 档动态表单 TaskSources。
3. **Phase 3：iOS Notes 双向无损编辑与冲突闭环**
   - 打通 `vite --mode mobile-note` 构建链与 `NoteTipTapWebView` + `lever-note://` scheme handler；
   - 交付原生键盘工具栏、`@Agent`/`@Note` 原生选择器、离线内容寻址插图、Handover 设置、大纲/反链、块级 3-Way 合并与原生冲突消解 Sheet、`.md` 源笔记双模编辑。
4. **Phase 4：iOS Automations 全量配置与 APNs 闭环**
   - 交付 Automations 收件箱 / 待处理 / 监控总览（含 Sparkline）、`admin` 档 95%+ 全量配置与多目标管理、`workspace` 档只读降级提示、Run Reader（Diff / Finding 转待办 / 审批 / 跳对话）；
   - 接入自动化待处理与截止提醒的 Hub APNs 推送与 Deep Link 直达。

### 9.3 核心验收标准

1. **双向无损 Notes 互通**：在桌面新建包含标题折叠、表格（带单元格底色）、Callout、多栏、代码块、`@Agent`、`@Note`、待办行、图片附件与 Drawnix 白板的 `.xml` 笔记 → 在 iPhone 打开编辑正文、新增待办并插入相册照片保存 → 桌面端 1 秒内实时刷新，所有原有复杂块与属性 100% 完好无损且可继续编辑。
2. **离线与错峰同步闭环**：
   - **纯离线场景**：iPhone 开飞行模式新建 WorkItem、编辑已有 Note 第 10 段并插入本地照片、修改 Deadline → 退出重开 App 数据完整保留 → 关闭飞行模式后自动先传 `.assets` 再保存文档，桌面实时同步；
   - **错峰在线场景**：Mac 合盖离线期间，iPhone 联网改完 Note 并插图，确认交棒 Hub 后关闭 iPhone App → 打开 Mac 唤醒连上 Hub，5 秒内自动拉取图片与笔记完成合入；
   - **双端并发冲突**：Mac 改第 2 段、iPhone 离线改第 10 段 → 恢复后 100% 自动无损合并零弹窗；Mac 与 iPhone 均改第 3 段 → 不覆盖任一方，桌面端与手机端均可看到冲突提示并支持「保留两份（自动重置 `taskId`）/ 覆盖 / 放弃」。
3. **权限边界严格生效**：
   - `workspace` 档下：Works 与 Notes 完整可用，Automations 可查看收件箱/运行详情/标已处理/转待办，但新建/编辑/开关/立即运行自动化与管理任务源均被服务端与客户端双重拦截并给出清晰 `admin` 引导；`readOnlyFs=true` 时 Notes 写入被拦截；
   - `admin` 档下：可从 iPhone 完整配置 5 种定时/事件多目标 Automation、调整 Agent 队列并发并新增/同步飞书或 GitHub 任务源；
   - `TestHubHasNoExecutorDependencies` 与安全红线测试全部通过，Hub 无法替低权限节点越权写盘。
4. **跨设备聚合清晰无串数据**：同时连接 2 台节点（如 Mac + 云主机）时，Works 看板/收件箱与 Automations 运行流默认聚合展示并清晰标注来源设备；筛选单设备或新建资源时严格路由至目标 `(nodeId, resourceId)`，解绑任一设备后本地 GRDB 与媒体缓存彻底清理。
