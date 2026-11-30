export type Locale = "en" | "zh";

export type RuntimeId = "codex" | "claude" | "pi" | "antigravity" | "dsh" | "acp";

export interface ShowcaseTab {
  id: "topics" | "review" | "works" | "automations";
  label: string;
  caption: string;
  specs: { label: string; detail: string }[];
  imageAlt: string;
}

export interface ArchitectureChapter {
  index: string;
  title: string;
  summary: string;
  diagram: "idea" | "delegation";
  imageAlt: string;
  specs: { label: string; detail: string }[];
}

export interface CapabilityCell {
  icon: "accounts" | "worktree" | "devices" | "local";
  eyebrow: string;
  title: string;
  body: string;
}

export interface RuntimeCell {
  id: RuntimeId;
  name: string;
  protocol: string;
  capability: string;
  nativeResume: boolean;
}

export interface SiteCopy {
  lang: Locale;
  htmlLang: string;
  meta: {
    title: string;
    description: string;
    ogImage: string;
  };
  nav: {
    workbench: string;
    architecture: string;
    capabilities: string;
    install: string;
    download: string;
    github: string;
    switchLangLabel: string;
    switchLangShort: string;
    themeToggle: string;
  };
  hero: {
    badgeText: string;
    headlineLine1: string;
    headlineLine2: string;
    subtitle: string;
    primaryCtaDefault: string;
    primaryCtaMac: string;
    primaryCtaWin: string;
    primaryCtaAndroid: string;
    secondaryCta: string;
    copiedCta: string;
    platformsPrefix: string;
    allReleases: string;
    heroImageAlt: string;
    runtimeCaption: string;
  };
  workbench: {
    eyebrow: string;
    title: string;
    subtitle: string;
    tabs: ShowcaseTab[];
  };
  architecture: {
    eyebrow: string;
    chapters: ArchitectureChapter[];
  };
  capabilities: {
    eyebrow: string;
    title: string;
    subtitle: string;
    cells: CapabilityCell[];
    runtimesLabel: string;
    runtimesSub: string;
    matrixLink: string;
    runtimes: RuntimeCell[];
  };
  quickStart: {
    eyebrow: string;
    title: string;
    subtitle: string;
    terminalLabel: string;
    tabInstall: string;
    tabMigrate: string;
    copyBtn: string;
    copiedBtn: string;
    installHint: string;
    migrateHint: string;
    installPrompt: string;
    migratePrompt: string;
    downloadHeading: string;
    platforms: {
      key: "macos" | "windows" | "android" | "hub";
      name: string;
      spec: string;
      action: string;
    }[];
    footnoteUpdate: string;
    footnoteChecksums: string;
    footnoteSource: string;
  };
  footer: {
    tagline: string;
    links: { label: string; kind: "design" | "matrix" | "plugins" | "releases" | "changelog" | "github" | "license" }[];
  };
}

export const SITE_COPY: Record<Locale, SiteCopy> = {
  en: {
    lang: "en",
    htmlLang: "en",
    meta: {
      title: "Lever — One local workbench. Every Agent, in parallel.",
      description:
        "Orchestrate local Codex, Claude Code, Pi, Antigravity, DeepSeek Harness, and ACP CLIs with parallel Topics, cross-provider delegation, built-in review tools, Works, and Automations.",
      ogImage: "og-en.png",
    },
    nav: {
      workbench: "Workbench",
      architecture: "Architecture",
      capabilities: "Capabilities",
      install: "Install",
      download: "Download",
      github: "GitHub",
      switchLangLabel: "切换到简体中文",
      switchLangShort: "中文",
      themeToggle: "Toggle color theme",
    },
    hero: {
      badgeText: "Open Source · Apache 2.0 · Local-First",
      headlineLine1: "One local workbench.",
      headlineLine2: "Every Agent, in parallel.",
      subtitle:
        "Orchestrate the Codex, Claude Code, Pi, Antigravity, DeepSeek Harness, and ACP CLIs already on your machine—with parallel Topics, cross-provider delegation, and built-in review tools.",
      primaryCtaDefault: "Download Lever",
      primaryCtaMac: "Download for macOS",
      primaryCtaWin: "Download for Windows",
      primaryCtaAndroid: "Download Android APK",
      secondaryCta: "Install via your Agent",
      copiedCta: "Install prompt copied",
      platformsPrefix: "Also for",
      allReleases: "All releases",
      heroImageAlt:
        "Lever desktop workbench running parallel Topics with an inline Diff pane alongside the synced iOS companion app",
      runtimeCaption: "Reuses your existing local CLIs & subscriptions · Never touches global config",
    },
    workbench: {
      eyebrow: "Workbench",
      title: "Built to steer, verify, and ship.",
      subtitle:
        "Every surface lives side by side in one local-first desktop app—synced with Web, iOS, and Android.",
      tabs: [
        {
          id: "topics",
          label: "Parallel Topics",
          caption:
            "Keep main Chat for alignment while running independent Topics concurrently in process-isolated sessions.",
          specs: [
            { label: "Live Steer & Queue", detail: "Guide turns in flight (Enter) or queue follow-ups (⌘+Enter) and promote them into Topics." },
            { label: "Uninterrupted background", detail: "Close the desktop window anytime; reconnect straight to live output and approvals." },
            { label: "Synced mobile companion", detail: "Track Live Activities on iOS, approve runs, inspect diffs, and continue away from desk." },
          ],
          imageAlt: "Lever Agents view showing parallel Topics, side Diff review, and paired iPhone companion",
        },
        {
          id: "review",
          label: "Browser & Diff",
          caption:
            "Inspect live local web apps, pick DOM elements into your prompt, and send inline Diff feedback back to the Topic.",
          specs: [
            { label: "DOM element picker", detail: "Click any element in Workspace Browser to insert its selector, text, and screenshot." },
            { label: "Inline Diff line feedback", detail: "Drag-select lines in Diff to send precise code review straight to the originating Topic." },
            { label: "25+ previews & terminals", detail: "Edit files, preview Mermaid, PDF, Office, and SQLite beside persistent split terminals." },
          ],
          imageAlt: "Lever Built-in Review Workbench showing Workspace Browser element picker, inline Diff feedback, and persistent split terminal",
        },
        {
          id: "works",
          label: "Works",
          caption:
            "Capture specs in block Notes and Drawnix whiteboards, sync GitHub & Lark, and drop cards onto Agents to queue.",
          specs: [
            { label: "Notes & Drawnix boards", detail: "Block notes with inline tasks, native Markdown editing, and embedded whiteboards." },
            { label: "GitHub & Lark sync", detail: "Pull Issues, PRs, and Lark Todos into one unified Kanban Board." },
            { label: "Drag onto Agent to queue", detail: "Drop any card directly onto an Agent pill to dispatch and track through review." },
          ],
          imageAlt: "Lever Works view showing Kanban columns, GitHub sync, and drag-to-queue Agent bar",
        },
        {
          id: "automations",
          label: "Automations",
          caption:
            "Put recurring PR triage, dependency audits, and webhook patrols on autopilot with one actionable inbox.",
          specs: [
            { label: "Schedules, Mail & Webhooks", detail: "Trigger Agents via cron schedules, incoming IMAP Mail, or custom Webhooks." },
            { label: "Structured output inbox", detail: "Inspect PR diffs, changed file counts, and summaries—then continue any run in place." },
            { label: "Import from Codex App", detail: "Preview and migrate existing scheduled tasks with a single CLI command." },
          ],
          imageAlt: "Lever Automations view showing Morning PR & CI Triage runs, PR diff actions, and inline follow-up pane",
        },
      ],
    },
    architecture: {
      eyebrow: "Architecture",
      chapters: [
        {
          index: "01",
          title: "Independent Topics first. Continuous Chat as support.",
          summary:
            "Stop stuffing unrelated tasks into one polluted thread—or losing visibility across ten throwaway windows. Lever keeps every Topic isolated in its own session while streaming live summaries into one shared timeline.",
          diagram: "idea",
          imageAlt:
            "Lever workflow model showing Persistent Agent, One Chat Timeline with parallel Topic summaries, and Isolated Sessions",
          specs: [
            { label: "Weak coupling across Topics", detail: "Shared Agent config and one live overview—zero context bleed between tasks." },
            { label: "Strong continuity per Topic", detail: "Dedicated side pane with its own runtime, model, worktree group, draft, and queue." },
            { label: "Process-isolated execution", detail: "Background runs survive window closes and desktop updates without losing state." },
          ],
        },
        {
          index: "02",
          title: "Cross-provider, cross-model delegation.",
          summary:
            "Let Claude Code plan, Codex refactor in a worktree, Antigravity verify the browser UI, and Pi benchmark on a paired Mac Mini—all coordinated in parallel with bounded permissions and automatic wakeup.",
          diagram: "delegation",
          imageAlt:
            "Lever cross-provider multi-Agent delegation showing Claude Code delegating to Codex, Antigravity, and Pi across worktrees and paired devices",
          specs: [
            { label: "Permission ceiling enforced", detail: "Subtasks inherit strict upper bounds from the parent and never escalate silently." },
            { label: "Worktrees & paired devices", detail: "Run in shared checkouts, isolated Git worktrees, or remote computers over LAN / Hub." },
            { label: "Multi-turn & auto-wake", detail: "Each collaborator retains context for follow-ups while waking the parent on completion." },
          ],
        },
      ],
    },
    capabilities: {
      eyebrow: "Engineered for Depth",
      title: "Local-first speed. Zero vendor lock-in.",
      subtitle:
        "Keep your existing subscriptions, switch models mid-flight, and extend every layer without surrendering your data.",
      cells: [
        {
          icon: "accounts",
          eyebrow: "Multi-Runtime",
          title: "Multi-account, hot-switch & /compare",
          body: "Sign in to personal and work accounts side by side, switch runtimes mid-session with automatic history handoff, /compare multiple models on one prompt, or resume Codex App & Claude Code sessions.",
        },
        {
          icon: "worktree",
          eyebrow: "Configure Once",
          title: "Persistent Scopes & worktree groups",
          body: "Define multi-repo directories, reusable Git worktree groups, Skills, and unified permission policies per Agent—every new Topic starts isolated and ready.",
        },
        {
          icon: "devices",
          eyebrow: "Everywhere",
          title: "iOS, Android, Remote Macs & Lark",
          body: "Pair phones and extra computers over LAN or a self-hosted Hub with SPKI TLS pinning. Monitor iOS Live Activities, edit Works offline, or invoke Agents via Lark Bot and Larkx.",
        },
        {
          icon: "local",
          eyebrow: "Open & Local",
          title: "Local-First SQLite & sandboxed plugins",
          body: "Everything stays on your machine in SQLite with signed delta auto-updates on desktop. Extend Lever with custom ACP runtimes, sources, channels, or sandboxed UI views.",
        },
      ],
      runtimesLabel: "Native Runtime Protocols",
      runtimesSub: "No lowest-common-denominator hacks—every runtime declares its exact native capabilities.",
      matrixLink: "Full capability matrix",
      runtimes: [
        { id: "codex", name: "Codex", protocol: "app-server", capability: "Steer · Pause/Resume", nativeResume: true },
        { id: "claude", name: "Claude Code", protocol: "stream-json", capability: "Safe-point · Resume", nativeResume: true },
        { id: "pi", name: "Pi", protocol: "Native RPC", capability: "RPC Steer · Skills", nativeResume: false },
        { id: "antigravity", name: "Antigravity", protocol: "agy / ACP", capability: "Steer 1.5+ · Skills", nativeResume: false },
        { id: "dsh", name: "DeepSeek", protocol: "Built-in ACP", capability: "Auto-detect · Queue", nativeResume: false },
        { id: "acp", name: "Custom ACP", protocol: "ACP v1", capability: "Any CLI or plugin", nativeResume: false },
      ],
    },
    quickStart: {
      eyebrow: "Get Started",
      title: "Up and running in two minutes.",
      subtitle:
        "Paste this prompt into Codex, Claude Code, Pi, or Antigravity to install Lever automatically—or download an installer below.",
      terminalLabel: "Paste into your current local Agent",
      tabInstall: "Install Lever",
      tabMigrate: "Migrate Projects & Schedules",
      copyBtn: "Copy prompt",
      copiedBtn: "Copied",
      installHint: "Detects your OS, installs the desktop release, and verifies local CLIs.",
      migrateHint: "Maps existing Codex App / Claude projects to Agents and schedules to Automations (dry-run first).",
      installPrompt: `Install Lever (https://github.com/alfredxw/lever) on this machine.
Check the README and GitHub Releases first. Install the desktop package for my OS if available. Otherwise clone the repo, verify Go 1.27.3, Node.js 24, and pnpm 11, and build the Desktop app (\`make desktop\`, or \`make build\` for the Web UI).
Launch Lever and confirm which local runtime CLIs (such as Codex, Claude Code, Pi, or Antigravity) are detected.`,
      migratePrompt: `Find the projects and scheduled tasks configured in other local Agent apps on this machine (such as Codex App, Claude, or similar tools) and migrate them into Lever.
Use Lever's local CLI (the Desktop binary or \`lever\`) to create Lever Agents with matching directory Scopes (\`agent create\`) and migrate scheduled tasks to Automations (\`automations import-codex --dry-run\` for Codex App, \`automations create\` for other tools).
Show me the migration plan first and wait for my confirmation before creating anything or disabling the original schedules.`,
      downloadHeading: "Or download directly",
      platforms: [
        { key: "macos", name: "macOS", spec: "Apple Silicon (.dmg)", action: "Download" },
        { key: "windows", name: "Windows", spec: "x64 Installer (.exe)", action: "Download" },
        { key: "android", name: "Android", spec: "Companion (.apk)", action: "Download" },
        { key: "hub", name: "Linux Hub", spec: "amd64 · arm64 · Compose", action: "Deploy kit" },
      ],
      footnoteUpdate: "Signed in-app delta auto-updates on macOS & Windows",
      footnoteChecksums: "SHA256SUMS",
      footnoteSource: "Build from source: make desktop",
    },
    footer: {
      tagline: "Local-first AI workbench · Apache License 2.0",
      links: [
        { label: "Design", kind: "design" },
        { label: "Runtimes", kind: "matrix" },
        { label: "Plugins", kind: "plugins" },
        { label: "Releases", kind: "releases" },
        { label: "Changelog", kind: "changelog" },
        { label: "GitHub", kind: "github" },
        { label: "Apache 2.0", kind: "license" },
      ],
    },
  },

  zh: {
    lang: "zh",
    htmlLang: "zh-CN",
    meta: {
      title: "Lever — 为高并发协作而生的本机 AI 工作台",
      description:
        "统一编排本机 Codex、Claude Code、Pi、Antigravity、DeepSeek Harness 与 ACP 运行时；融合并行 Topic、跨 Provider 委派协作、内置审阅工具、Works 看板与自动化。",
      ogImage: "og-zh.png",
    },
    nav: {
      workbench: "工作台",
      architecture: "架构",
      capabilities: "能力",
      install: "安装",
      download: "下载",
      github: "GitHub",
      switchLangLabel: "Switch to English",
      switchLangShort: "EN",
      themeToggle: "切换浅色/深色主题",
    },
    hero: {
      badgeText: "开源 · Apache 2.0 · 本机优先 SQLite",
      headlineLine1: "为高并发协作而生的",
      headlineLine2: "本机 AI 工作台。",
      subtitle:
        "统一编排你电脑上已有的 Codex、Claude Code、Pi、Antigravity、DeepSeek Harness 与 ACP 运行时——在一个本地应用里融合并行 Topic、跨模型委派与内置审阅。",
      primaryCtaDefault: "下载 Lever",
      primaryCtaMac: "下载 macOS 版",
      primaryCtaWin: "下载 Windows 版",
      primaryCtaAndroid: "下载 Android APK",
      secondaryCta: "让现有 Agent 帮你装",
      copiedCta: "已复制安装提示词",
      platformsPrefix: "同时提供",
      allReleases: "全部版本",
      heroImageAlt:
        "Lever 桌面端并行 Topic 与侧栏 Diff 审阅界面，以及右下角实时同步的 iPhone 移动端界面",
      runtimeCaption: "沿用本机已有 CLI 登录态与订阅额度 · 不修改全局配置",
    },
    workbench: {
      eyebrow: "工作台",
      title: "把推进、审阅与交付闭环在同一处。",
      subtitle: "桌面端原生一体化体验，并实时同步至 Web、iOS 与 Android。",
      tabs: [
        {
          id: "topics",
          label: "并行 Topic",
          caption: "主聊天对齐背景，独立任务随时拆成并行 Topic 在独立进程中推进。",
          specs: [
            { label: "Steer、Queue 与续接", detail: "运行中按 Enter 实时纠偏，⌘+Enter 排队并可一键升格为独立 Topic。" },
            { label: "后台隔离不中断", detail: "关闭桌面窗口不中止运行中的 Agent，重新打开立刻接回实时日志与审批。" },
            { label: "多端实时协同", detail: "iOS 锁屏实时活动、远程审批与 Diff 查看，离开工位也能继续推进。" },
          ],
          imageAlt: "Lever Agents 工作台：并行 Topic 时间线、右侧 Diff 审阅与同步的 iPhone 移动端",
        },
        {
          id: "review",
          label: "审阅工作台",
          caption: "在对话旁直接预览本地网页、点选 DOM 元素、划行提 Diff 反馈并跑通终端测试。",
          specs: [
            { label: "工作区浏览器拾取 DOM", detail: "按 Agent 隔离登录态，点击元素即可把选择器、文本与截图带入输入框。" },
            { label: "Diff 拖选行号反馈", detail: "在变更视图划选代码行，把精确评审意见直接发回原 Topic。" },
            { label: "25+ 预览与持久终端", detail: "原地编辑并预览 Mermaid、PDF、Office、SQLite，搭配记忆布局的持久终端。" },
          ],
          imageAlt: "Lever 内置审阅工作台：右侧工作区浏览器选中 DOM 元素、底部持久终端与左侧 Diff 划行反馈",
        },
        {
          id: "works",
          label: "Works 看板",
          caption: "用块笔记与 Drawnix 画板沉淀方案，同步 GitHub 与飞书待办，拖给 Agent 直接入队。",
          specs: [
            { label: "块笔记 + Drawnix 画板", detail: "内嵌待办、Markdown 原地编辑与架构画板，电脑和 iPhone 离线可写。" },
            { label: "GitHub 与飞书同步", detail: "自动汇总 Issues、PR 与飞书待办到统一看板，一处排期验收。" },
            { label: "拖拽至 Agent 入队", detail: "将任意卡片拖到目标 Agent 头像即可排队执行，完成后进入待验收。" },
          ],
          imageAlt: "Lever Works 看板视图：待办、排队、进行中与待验收列及顶部拖拽入队栏",
        },
        {
          id: "automations",
          label: "自动化",
          caption: "按定时、邮件或 Webhook 主动巡检 PR 与告警，所有产物汇聚一处可随时续聊。",
          specs: [
            { label: "定时 · 邮件 · Webhook", detail: "覆盖早间 PR 巡检、安全审计与线上告警排查等例行工作流。" },
            { label: "结构化产物收件箱", detail: "直出关联 PR 差异审阅入口与文件改动统计，点开即可继续追问。" },
            { label: "存量定时任务迁移", detail: "一行 CLI 命令即可预览并从 Codex App 迁移已有定时任务。" },
          ],
          imageAlt: "Lever 自动化界面：早间 PR 与 CI 巡检记录、PR 差异审阅入口及右侧详情续聊面板",
        },
      ],
    },
    architecture: {
      eyebrow: "核心架构",
      chapters: [
        {
          index: "01",
          title: "独立 Topic 为主，连续 Chat 为辅。",
          summary:
            "不再把无关任务塞进一条越聊越脏的长对话，也不再在十几个临时窗口间反复切换。每个 Topic 独立隔离运行，同时以实时摘要汇入同一条时间线。",
          diagram: "idea",
          imageAlt: "Lever 协作模型图：一次配置持久化 Agent、同一条 Chat 时间线与侧栏强连续独立会话",
          specs: [
            { label: "Topic 间弱联系", detail: "共享同一 Agent 配置与全局进度流，任务之间互不污染上下文。" },
            { label: "Topic 内强连续", detail: "侧栏专属会话拥有独立运行时、模型、Worktree 目录组、草稿与队列。" },
            { label: "进程隔离持久运行", detail: "关窗口或重启更新均不中断任务，重开即可无缝接回。" },
          ],
        },
        {
          index: "02",
          title: "跨 Provider、跨模型多 Agent 委派。",
          summary:
            "让 Claude Code 统筹、Codex 在独立 Worktree 写代码、Antigravity 验收页面、Pi 在局域网 Mac Mini 跑基准——并行派单、权限自动封顶、完工自动唤醒汇总。",
          diagram: "delegation",
          imageAlt: "Lever 跨模型委派协作架构图：Claude Code 并行委派给 Codex、Antigravity 与配对 Mac Mini 上的 Pi",
          specs: [
            { label: "子任务权限自动封顶", detail: "协作者严格受限于发起方权限上限，敏感操作可在本机或手机就地审批。" },
            { label: "Worktree 与跨设备协同", detail: "支持共享代码目录、隔离 Worktree，以及经局域网或 Hub 委派远程电脑。" },
            { label: "保留上下文与自动唤醒", detail: "协作者保留独立多轮上下文可继续追问，完工自动唤醒主会话汇总。" },
          ],
        },
      ],
    },
    capabilities: {
      eyebrow: "工程深度",
      title: "本机优先的响应，零厂商绑定。",
      subtitle: "保留你已有的订阅与工作流，按需切换模型与扩展插件，数据始终掌握在自己手中。",
      cells: [
        {
          icon: "accounts",
          eyebrow: "多运行时",
          title: "多账号并行、热切与 /compare",
          body: "同一 CLI 同时维护个人与工作账号；会话中途换运行时自动携带历史交接；用 /compare 同题并发对比多模型，或直接续聊 Codex App 与 Claude Code 原生会话。",
        },
        {
          icon: "worktree",
          eyebrow: "一次配置",
          title: "持久化 Scope 与 Worktree 目录组",
          body: "按 Agent 沉淀多仓库目录、可复用 Git worktree、Skills 与通用权限策略，每次新建 Topic 自动继承、隔离即跑。",
        },
        {
          icon: "devices",
          eyebrow: "随时随地",
          title: "iOS、Android、多电脑与飞书渠道",
          body: "经局域网或自托管 Hub（支持 SPKI 证书固定）配对手机与多台电脑；支持 iPhone 锁屏进度、离线编辑 Works，以及 Lark Bot / Larkx 飞书调用。",
        },
        {
          icon: "local",
          eyebrow: "开源本地",
          title: "Local-First SQLite 与沙箱插件",
          body: "全部数据存放在本机 SQLite，桌面端支持签名增量热更新；开放插件清单支持自定义 ACP、外部数据源、消息渠道与隔离沙箱 UI 视图。",
        },
      ],
      runtimesLabel: "原生协议直连",
      runtimesSub: "优先原生协议接入，能力与边界如实声明，不拿取消重发冒充 Steer。",
      matrixLink: "查看完整能力差异表",
      runtimes: [
        { id: "codex", name: "Codex", protocol: "app-server", capability: "原生 Steer · 暂停继续", nativeResume: true },
        { id: "claude", name: "Claude Code", protocol: "stream-json", capability: "安全点追加 · 续接", nativeResume: true },
        { id: "pi", name: "Pi", protocol: "原生 RPC", capability: "RPC Steer · Skills", nativeResume: false },
        { id: "antigravity", name: "Antigravity", protocol: "agy / ACP", capability: "Steer 1.5+ · Skills", nativeResume: false },
        { id: "dsh", name: "DeepSeek", protocol: "内置 ACP", capability: "自动识别 · Queue", nativeResume: false },
        { id: "acp", name: "自定义 ACP", protocol: "ACP v1", capability: "任意 CLI 或插件包", nativeResume: false },
      ],
    },
    quickStart: {
      eyebrow: "快速开始",
      title: "两分钟启动，零痛点迁移。",
      subtitle: "把下方提示词直接贴给 Codex、Claude Code、Pi 或 Antigravity 自动安装，或在下方手动下载。",
      terminalLabel: "粘贴给你当前正在用的本机 Agent",
      tabInstall: "安装并启动",
      tabMigrate: "迁移项目与定时任务",
      copyBtn: "复制提示词",
      copiedBtn: "已复制",
      installHint: "自动识别当前系统、安装对应桌面端，并核对本机已登录的运行时 CLI。",
      migrateHint: "将 Codex App / Claude 等工具中的项目映射为 Agent、定时任务映射为自动化（改动前先预览确认）。",
      installPrompt: `帮我在这台电脑上安装 Lever（https://github.com/alfredxw/lever）。
先查看仓库 README 和 GitHub Releases：如果已有适配当前系统的桌面安装包就直接安装；否则克隆仓库，检查 Go 1.27.3、Node.js 24 和 pnpm 11 后编译桌面应用（\`make desktop\`，或用 \`make build\` 构建 Web 版）。
安装完成后启动 Lever，并确认本机已登录的运行时 CLI（如 Codex、Claude Code、Pi、Antigravity）可以正常识别。`,
      migratePrompt: `帮我检查这台电脑上其他 Agent 应用（如 Codex App、Claude 或其他本机 Agent 工具）里现有的项目（Projects）和定时任务，并迁移到 Lever。
通过 Lever 本机 CLI（桌面端或 \`lever\` 可执行文件）把项目创建为带对应目录 Scope 的 Agent（\`agent create\`），把定时任务迁移为 Automations（Codex App 可先用 \`automations import-codex --dry-run\` 预览，其他工具用 \`automations create\`）。
在正式创建或停用原应用的定时任务前，先给我看一份迁移清单，等我确认后再执行。`,
      downloadHeading: "或直接下载安装包",
      platforms: [
        { key: "macos", name: "macOS", spec: "Apple Silicon (.dmg)", action: "下载" },
        { key: "windows", name: "Windows", spec: "x64 安装器 (.exe)", action: "下载" },
        { key: "android", name: "Android", spec: "移动端 (.apk)", action: "下载" },
        { key: "hub", name: "Linux Hub", spec: "amd64 · arm64 · Compose", action: "部署包" },
      ],
      footnoteUpdate: "macOS 与 Windows 桌面端内置签名增量自动更新",
      footnoteChecksums: "SHA256SUMS 校验",
      footnoteSource: "源码构建：make desktop",
    },
    footer: {
      tagline: "本机优先 AI 工作台 · Apache License 2.0",
      links: [
        { label: "设计文档", kind: "design" },
        { label: "能力差异表", kind: "matrix" },
        { label: "插件规范", kind: "plugins" },
        { label: "Releases", kind: "releases" },
        { label: "更新日志", kind: "changelog" },
        { label: "GitHub", kind: "github" },
        { label: "Apache 2.0", kind: "license" },
      ],
    },
  },
};
