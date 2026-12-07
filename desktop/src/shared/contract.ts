// Shared desktop IPC contract between Electron main process and preload.
// Mirrors web/src/api/desktop.ts exactly.

export interface BrowserElement {
  url: string;
  tag: string;
  text: string;
  selector: string;
}

export interface BrowserState {
  id: string;
  url: string;
  title: string;
  error: string;
  back: boolean;
  forward: boolean;
  loading: boolean;
  zoom: number;
  appearance?: string;
}

export interface BrowserViewport {
  x: number;
  y: number;
  width: number;
  height: number;
  scale?: number;
}

export interface ContextMenuItem {
  id: string;
  label: string;
  disabled?: boolean;
}

export interface DesktopFrame {
  height: number;
  left: number;
  right: number;
}

export interface NotificationTarget {
  kind?: string;
  chatId?: string;
  topicId?: string;
  runId?: string;
  taskId?: string;
  section?: string;
}

export interface TrayPreferences {
  enabled: boolean;
  closeToTray: boolean;
  hideDockClosed: boolean;
  statusTextMode: string;
  globalShortcut: string;
}

export interface TrayStatusSummary {
  pendingCount: number;
  runningCount: number;
  unreadCount: number;
  lowestQuotaPercent: number;
  todayCostUsd: number;
  todayTokens: number;
  updateStatus?: string;
  updateVersion?: string;
}

export interface TrayState {
  supported: boolean;
  platform: string;
  preferences: TrayPreferences;
  openAtLogin: boolean;
  openAtLoginSupported: boolean;
  openAtLoginError?: string;
  keepAwake: boolean;
  globalShortcutError?: string;
  summary: TrayStatusSummary;
}

export interface TrayVisibilityEvent {
  visible: boolean;
  focusComposer: boolean;
}

export interface TrayNotice {
  id: string;
  kind: "approval" | "input" | "completed" | "failed" | "unknown" | string;
  agentName: string;
  target: NotificationTarget;
}

export interface UpdatePreferences {
  automaticChecks: boolean;
  automaticDownloads: boolean;
  prereleases: boolean;
}

export interface UpdateState {
  supported: boolean;
  disabledReason?: string;
  currentVersion: string;
  status: string;
  version?: string;
  notes?: string;
  publishedAt?: string;
  downloaded?: number;
  total?: number;
  error?: string;
  lastCheckedAt?: string;
  automaticChecks: boolean;
  automaticDownloads: boolean;
  prereleases: boolean;
  skippedVersion?: string;
}

export const IPC_INVOKE_CHANNEL = "lever:invoke";

export const ALLOWED_METHODS = new Set<string>([
  "Window.ToggleFullScreen",
  "Appearance.SetLanguage",
  "Appearance.SetWindowButtonsTheme",
  "Dialogs.NotePDF",
  "Dialogs.OpenDirectory",
  "Dialogs.OpenPath",
  "Dialogs.OpenPreviewInBrowser",
  "Dialogs.PickDirectories",
  "Dialogs.ReadClipboardText",
  "Dialogs.ShowAbout",
  "Dialogs.ShowContextMenu",
  "Dialogs.ShowItemInFolder",
  "Dialogs.WriteClipboard",
  "Notifications.Show",
  "Notifications.Supported",
  "Notifications.TakeClick",
  "Browser.CancelPick",
  "Browser.Close",
  "Browser.Command",
  "Browser.Open",
  "Browser.Pick",
  "Browser.Place",
  "Browser.Screenshot",
  "Updates.CancelDownload",
  "Updates.Check",
  "Updates.Download",
  "Updates.RestartToUpdate",
  "Updates.SetPreferences",
  "Updates.SkipVersion",
  "Updates.State",
  "Updates.TakeOpenRequest",
  "Tray.HidePanel",
  "Tray.OpenTarget",
  "Tray.Quit",
  "Tray.SetDesktopNotifications",
  "Tray.SetKeepAwake",
  "Tray.SetOpenAtLogin",
  "Tray.SetPreferences",
  "Tray.ShowMainWindow",
  "Tray.State",
  "Tray.TogglePanel",
]);

export const ALLOWED_EVENTS = new Set<string>([
  "lever:browser-changed",
  "lever:browser-pressed",
  "lever:desktop-frame",
  "lever:agent-notification-clicked",
  "lever:tray-state",
  "lever:tray-visibility",
  "lever:update-state",
  "lever:open-updates",
]);
