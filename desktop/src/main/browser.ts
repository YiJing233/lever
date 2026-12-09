import {
  BrowserWindow,
  clipboard,
  Menu,
  session,
  WebContentsView,
  type MenuItemConstructorOptions,
  type Session,
  type WebContents,
} from "electron";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  DEFAULT_BROWSER_PROFILE_ID,
  INCOGNITO_BROWSER_PROFILE_ID,
  type BrowserClearScope,
  type BrowserElement,
  type BrowserImportDomainSummary,
  type BrowserImportInput,
  type BrowserImportResult,
  type BrowserImportSource,
  type BrowserImportSourceId,
  type BrowserState,
  type BrowserViewport,
} from "../shared/contract";
import {
  clippedText,
  isValidBrowserClearScope,
  isValidBrowserProfileId,
  isValidBrowserTab,
  normalizeBrowserProfileId,
  parseBrowserURL,
} from "../shared/validation";
import { BrowserImportService } from "./browser-import";
import { nativeText } from "./locale";
import {
  attachNonDarwinShortcuts,
  type ViewShortcutHandlers,
  type ZoomAction,
} from "./menu";
import { openExternalSafe } from "./util";

const MAX_SCREENSHOT_BYTES = 20 * 1024 * 1024;
const ERR_ABORTED = -3;
const USER_GESTURE_WINDOW_MS = 2_000;
const INPUT_TAGS = new Set(["input", "textarea", "select"]);
const BROWSER_ALLOWED_PERMISSIONS = new Set([
  "clipboard-sanitized-write",
  "fullscreen",
]);
const SUBFRAME_SAFE_SCHEMES = new Set(["about:", "blob:", "data:"]);

const configuredBrowserSessions = new WeakSet<Session>();

interface BrowserTab {
  agent: string;
  profileId: string;
  view: WebContentsView;
  profile: Session;
  detached: BrowserWindow | null;
  viewport: BrowserViewport;
  hostZoom: number;
  visible: boolean;
  lastScreenshot: string;
  state: BrowserState;
  attachedToWindow: boolean;
  debuggerAttached: boolean;
  cancelActivePick: (() => void) | null;
}

function loadPickerScript(): string {
  return readFileSync(join(__dirname, "browser-picker.js"), "utf8");
}

export function partitionNameForProfile(profileId: string): string {
  const resolved = normalizeBrowserProfileId(profileId);
  if (resolved === DEFAULT_BROWSER_PROFILE_ID) {
    return "persist:lever-browser-default";
  }
  if (resolved === INCOGNITO_BROWSER_PROFILE_ID) {
    return "lever-browser-incognito";
  }
  const digest = createHash("sha256")
    .update(resolved)
    .digest("hex")
    .slice(0, 20);
  return `persist:lever-browser-profile-${digest}`;
}

function configureBrowserSession(profile: Session): void {
  if (configuredBrowserSessions.has(profile)) return;
  configuredBrowserSessions.add(profile);

  const rawUA = profile.getUserAgent();
  const cleanUA = rawUA
    .replace(/\s+Electron\/[^\s]+/g, "")
    .replace(/\s+Lever\/[^\s]+/g, "")
    .trim();
  if (cleanUA && cleanUA !== rawUA) {
    profile.setUserAgent(cleanUA);
  }

  profile.setPermissionRequestHandler((_wc, permission, callback) => {
    callback(BROWSER_ALLOWED_PERMISSIONS.has(permission));
  });
  profile.setPermissionCheckHandler((_wc, permission) => {
    return permission === "clipboard-sanitized-write";
  });
  profile.on("will-download", (_event, item) => {
    // Untrusted embedded browser previews never trigger drive-by downloads.
    item.cancel();
  });
}

function isAllowedSubframeURL(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    if (SUBFRAME_SAFE_SCHEMES.has(parsed.protocol)) {
      return true;
    }
    parseBrowserURL(raw);
    return true;
  } catch {
    return false;
  }
}

function guardBrowserNavigation(
  wc: WebContents,
  onMouseDown?: () => void,
): void {
  let lastUserInputAt = 0;
  wc.on("input-event", (_event, inputEvent) => {
    const kind = inputEvent.type;
    if (
      kind === "mouseDown" ||
      kind === "mouseUp" ||
      kind === "rawKeyDown" ||
      kind === "keyDown" ||
      kind === "gestureTap"
    ) {
      lastUserInputAt = Date.now();
    }
    if (kind === "mouseDown") {
      onMouseDown?.();
    }
  });

  wc.on("will-navigate", (event, url) => {
    try {
      parseBrowserURL(url);
    } catch {
      event.preventDefault();
    }
  });
  wc.on("will-redirect", (event) => {
    if (event.isMainFrame) {
      try {
        parseBrowserURL(event.url);
      } catch {
        event.preventDefault();
      }
      return;
    }
    if (!isAllowedSubframeURL(event.url)) {
      event.preventDefault();
    }
  });
  wc.on("will-frame-navigate", (event) => {
    if (event.isMainFrame) {
      try {
        parseBrowserURL(event.url);
      } catch {
        event.preventDefault();
      }
      return;
    }
    if (!isAllowedSubframeURL(event.url)) {
      event.preventDefault();
    }
  });
  wc.setWindowOpenHandler((details) => {
    const hasRecentGesture = Date.now() - lastUserInputAt <= USER_GESTURE_WINDOW_MS;
    const allowedDisposition =
      details.disposition === "foreground-tab" ||
      details.disposition === "background-tab" ||
      details.disposition === "new-window";
    if (hasRecentGesture && allowedDisposition) {
      try {
        parseBrowserURL(details.url);
        void wc.loadURL(details.url).catch(() => {});
      } catch {
        // Ignore disallowed schemes.
      }
    }
    return { action: "deny" };
  });
}

function attachBrowserContextMenu(
  wc: WebContents,
  getWindow: () => BrowserWindow | null,
  getLocale: () => string,
  onReload?: () => void,
): void {
  wc.on("context-menu", (_event, params) => {
    if (wc.isDestroyed()) return;
    const win = getWindow();
    if (!win || win.isDestroyed()) return;
    const text = nativeText(getLocale(), process.platform);
    const items: MenuItemConstructorOptions[] = [];

    let validLink = "";
    if (params.linkURL) {
      try {
        parseBrowserURL(params.linkURL);
        validLink = params.linkURL;
      } catch {
        validLink = "";
      }
    }
    if (validLink) {
      items.push(
        {
          label: text.ctxOpenLinkExternal,
          click: () => openExternalSafe(validLink),
        },
        {
          label: text.ctxCopyLink,
          click: () => clipboard.writeText(validLink),
        },
        { type: "separator" },
      );
    }

    const hasSelection = params.selectionText.trim().length > 0;
    if (params.isEditable) {
      items.push(
        { label: text.menuCut, enabled: params.editFlags.canCut, click: () => wc.cut() },
        { label: text.menuCopy, enabled: params.editFlags.canCopy, click: () => wc.copy() },
        { label: text.menuPaste, enabled: params.editFlags.canPaste, click: () => wc.paste() },
        { label: text.menuSelectAll, enabled: params.editFlags.canSelectAll, click: () => wc.selectAll() },
        { type: "separator" },
      );
    } else if (hasSelection) {
      items.push(
        { label: text.menuCopy, click: () => wc.copy() },
        { type: "separator" },
      );
    }

    items.push(
      {
        label: text.ctxBack,
        enabled: wc.navigationHistory.canGoBack(),
        click: () => {
          if (!wc.isDestroyed() && wc.navigationHistory.canGoBack()) {
            wc.navigationHistory.goBack();
          }
        },
      },
      {
        label: text.ctxForward,
        enabled: wc.navigationHistory.canGoForward(),
        click: () => {
          if (!wc.isDestroyed() && wc.navigationHistory.canGoForward()) {
            wc.navigationHistory.goForward();
          }
        },
      },
      {
        label: text.ctxReload,
        click: () => {
          if (wc.isDestroyed()) return;
          if (onReload) onReload();
          else wc.reload();
        },
      },
      { type: "separator" },
      {
        label: text.ctxInspectElement,
        click: () => {
          if (!wc.isDestroyed()) {
            wc.inspectElement(params.x, params.y);
          }
        },
      },
    );

    Menu.buildFromTemplate(items).popup({ window: win });
  });
}

function applyZoom(tab: BrowserTab): void {
  const rawScale = tab.viewport.scale ?? 1;
  const scale =
    Number.isFinite(rawScale) && rawScale > 0 && rawScale <= 1 ? rawScale : 1;
  const target = scale * tab.state.zoom;
  const wc = tab.view.webContents;
  if (wc.isDestroyed()) return;
  if (Math.abs(wc.getZoomFactor() - target) > 0.001) {
    wc.setZoomFactor(target);
  }
}

function clampZoom(value: number): number {
  return Math.min(3, Math.max(0.5, Math.round(value * 100) / 100));
}

function isAbortedError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err);
  return msg.includes("ERR_ABORTED");
}

export class BrowserService {
  private mainWindow: BrowserWindow | null = null;
  private tabs = new Map<string, BrowserTab>();
  private pickerSource: string | null = null;
  private getLocale: () => string = () => "en-US";
  private viewShortcuts: ViewShortcutHandlers | null = null;
  private readonly importer = new BrowserImportService();

  private getSessionForProfile(profileId: string): Session {
    const profile = session.fromPartition(partitionNameForProfile(profileId));
    configureBrowserSession(profile);
    return profile;
  }

  listImportSources(): BrowserImportSource[] {
    return this.importer.listSources();
  }

  listImportDomains(
    sourceId: BrowserImportSourceId,
    sourceProfileDirectory: string,
  ): BrowserImportDomainSummary[] {
    return this.importer.listDomains(sourceId, sourceProfileDirectory);
  }

  async importCookies(input: BrowserImportInput): Promise<BrowserImportResult> {
    return this.importer.importCookies(input, (profileId) =>
      this.getSessionForProfile(profileId),
    );
  }

  async clearProfileData(
    profileId: string,
    scope: BrowserClearScope,
  ): Promise<void> {
    if (!isValidBrowserProfileId(profileId)) {
      throw new Error("invalid browser profile");
    }
    if (!isValidBrowserClearScope(scope)) {
      throw new Error("invalid clear scope");
    }
    const profile = this.getSessionForProfile(profileId);
    if (scope === "cookies") {
      await profile.clearStorageData({ storages: ["cookies"] });
      return;
    }
    if (scope === "cache") {
      await profile.clearCache();
      return;
    }
    await profile.clearStorageData();
    await profile.clearCache();
  }

  configure(opts: {
    getLocale: () => string;
    viewShortcuts: ViewShortcutHandlers;
  }): void {
    this.getLocale = opts.getLocale;
    this.viewShortcuts = opts.viewShortcuts;
  }

  attachWindow(win: BrowserWindow | null): void {
    if (this.mainWindow === win) return;
    this.reset();
    this.mainWindow = win;
  }

  reset(): void {
    for (const tab of this.tabs.values()) {
      this.destroyTab(tab);
    }
    this.tabs.clear();
  }

  findTabByWebContents(wc: WebContents): BrowserTab | null {
    for (const tab of this.tabs.values()) {
      if (tab.view.webContents === wc) return tab;
    }
    return null;
  }

  reloadWebContents(wc: WebContents, ignoreCache: boolean): boolean {
    const tab = this.findTabByWebContents(wc);
    if (!tab) return false;
    void this.command(
      tab.state.id,
      ignoreCache ? "hardReload" : "reload",
      "",
    ).catch(() => {});
    return true;
  }

  zoomWebContents(wc: WebContents, action: ZoomAction): boolean {
    const tab = this.findTabByWebContents(wc);
    if (!tab) return false;
    const next =
      action === "reset"
        ? 1
        : clampZoom(tab.state.zoom + (action === "in" ? 0.1 : -0.1));
    tab.state.zoom = next;
    applyZoom(tab);
    this.publish(tab);
    return true;
  }

  toggleDevToolsForWebContents(wc: WebContents): boolean {
    const tab = this.findTabByWebContents(wc);
    if (!tab) return false;
    if (wc.isDevToolsOpened()) {
      wc.closeDevTools();
    } else {
      wc.openDevTools({ mode: "detach" });
    }
    return true;
  }

  relayoutForHostZoom(): void {
    const win = this.mainWindow;
    if (!win || win.isDestroyed() || win.webContents.isDestroyed()) return;
    const hostZoom = win.webContents.getZoomFactor() || 1;
    for (const tab of this.tabs.values()) {
      if (tab.visible && tab.viewport.width > 0 && tab.viewport.height > 0) {
        tab.hostZoom = hostZoom;
        tab.view.setBounds({
          x: Math.round(tab.viewport.x * hostZoom),
          y: Math.round(tab.viewport.y * hostZoom),
          width: Math.round(tab.viewport.width * hostZoom),
          height: Math.round(tab.viewport.height * hostZoom),
        });
      }
    }
  }

  private async applyAppearance(
    tab: BrowserTab,
    appearance: "system" | "dark" | "light",
  ): Promise<void> {
    const wc = tab.view.webContents;
    if (wc.isDestroyed()) return;
    const dbg = wc.debugger;
    if (appearance === "system") {
      if (tab.debuggerAttached && dbg.isAttached()) {
        try {
          await dbg.sendCommand("Emulation.setEmulatedMedia", {
            features: [{ name: "prefers-color-scheme", value: "" }],
          });
        } finally {
          try {
            dbg.detach();
          } catch {
            // Ignore detach error during teardown.
          }
          tab.debuggerAttached = false;
        }
      }
      return;
    }

    const attachedNow = !dbg.isAttached();
    if (attachedNow) {
      dbg.attach("1.3");
      tab.debuggerAttached = true;
      dbg.once("detach", () => {
        tab.debuggerAttached = false;
        // If detached outside DevTools (and not destroyed), keep UI state honest.
        if (
          this.tabs.get(tab.state.id) === tab &&
          !wc.isDestroyed() &&
          !wc.isDevToolsOpened() &&
          tab.state.appearance !== "system"
        ) {
          tab.state.appearance = "system";
          this.publish(tab);
        }
      });
    }
    try {
      await dbg.sendCommand("Emulation.setEmulatedMedia", {
        features: [{ name: "prefers-color-scheme", value: appearance }],
      });
    } catch (err) {
      if (attachedNow && dbg.isAttached()) {
        try {
          dbg.detach();
        } catch {
          // Ignore.
        }
        tab.debuggerAttached = false;
      }
      throw err;
    }
  }

  private destroyTab(tab: BrowserTab): void {
    tab.cancelActivePick?.();
    tab.cancelActivePick = null;
    if (tab.detached && !tab.detached.isDestroyed()) {
      tab.detached.destroy();
    }
    tab.detached = null;
    const win = this.mainWindow;
    if (tab.attachedToWindow && win && !win.isDestroyed()) {
      try {
        win.contentView.removeChildView(tab.view);
      } catch {
        // Already removed.
      }
    }
    tab.attachedToWindow = false;
    tab.visible = false;
    const wc = tab.view.webContents;
    if (!wc.isDestroyed()) {
      if (tab.debuggerAttached && wc.debugger.isAttached()) {
        try {
          wc.debugger.detach();
        } catch {
          // Ignore.
        }
      }
      wc.close();
    }
    tab.debuggerAttached = false;
  }

  private publish(tab: BrowserTab): void {
    if (this.tabs.get(tab.state.id) !== tab) return;
    const win = this.mainWindow;
    const wc = tab.view.webContents;
    if (!wc.isDestroyed()) {
      tab.state.back = wc.navigationHistory.canGoBack();
      tab.state.forward = wc.navigationHistory.canGoForward();
    }
    if (win && !win.isDestroyed() && !win.webContents.isDestroyed()) {
      win.webContents.send("lever:browser-changed", { ...tab.state });
    }
  }

  private requireTab(id: string): BrowserTab {
    const tab = this.tabs.get(id);
    if (!tab) {
      throw new Error("browser tab closed");
    }
    return tab;
  }

  private attachViewListeners(tab: BrowserTab, win: BrowserWindow): void {
    const id = tab.state.id;
    const view = tab.view;
    const wc = view.webContents;
    const isCurrentView = () =>
      this.tabs.get(id) === tab && tab.view === view && !wc.isDestroyed();

    const emitPressed = () => {
      if (!isCurrentView()) return;
      if (win && !win.isDestroyed() && !win.webContents.isDestroyed()) {
        win.webContents.send("lever:browser-pressed", id);
      }
    };
    guardBrowserNavigation(wc, emitPressed);
    attachBrowserContextMenu(
      wc,
      () => this.mainWindow,
      this.getLocale,
      () => {
        void this.command(id, "reload", "").catch(() => {});
      },
    );
    if (this.viewShortcuts) {
      attachNonDarwinShortcuts(wc, this.viewShortcuts);
    }

    wc.on("focus", emitPressed);
    wc.on("did-start-loading", () => {
      if (!isCurrentView()) return;
      if (!tab.state.loading) {
        tab.state.loading = true;
        this.publish(tab);
      }
    });
    wc.on("did-stop-loading", () => {
      if (!isCurrentView()) return;
      if (tab.state.loading) {
        tab.state.loading = false;
        this.publish(tab);
      }
    });
    wc.on("did-navigate", (_event, url) => {
      if (!isCurrentView()) return;
      tab.state.url = url;
      tab.state.title = "";
      tab.state.error = "";
      tab.state.loading = true;
      tab.lastScreenshot = "";
      applyZoom(tab);
      this.publish(tab);
    });
    wc.on("did-navigate-in-page", (_event, url, isMainFrame) => {
      if (!isMainFrame || !isCurrentView()) return;
      tab.state.url = url;
      tab.state.error = "";
      this.publish(tab);
    });
    wc.on("page-title-updated", (event, title) => {
      if (!isCurrentView()) return;
      event.preventDefault();
      tab.state.title = clippedText(title, 180);
      this.publish(tab);
    });
    wc.on("did-finish-load", () => {
      if (!isCurrentView()) return;
      tab.state.loading = false;
      applyZoom(tab);
      const appearance = tab.state.appearance;
      if (
        (appearance === "dark" || appearance === "light") &&
        !tab.debuggerAttached &&
        !wc.isDevToolsOpened()
      ) {
        void this.applyAppearance(tab, appearance).catch(() => {});
      }
      this.publish(tab);
    });
    wc.on("devtools-closed", () => {
      if (!isCurrentView()) return;
      const appearance = tab.state.appearance;
      if (
        (appearance === "dark" || appearance === "light") &&
        !tab.debuggerAttached
      ) {
        void this.applyAppearance(tab, appearance).catch(() => {
          tab.state.appearance = "system";
          this.publish(tab);
        });
      }
    });
    wc.on(
      "did-fail-load",
      (_event, errorCode, errorDescription, validatedURL, isMainFrame) => {
        if (!isMainFrame || !isCurrentView()) return;
        tab.state.loading = false;
        if (errorCode !== ERR_ABORTED && errorDescription) {
          try {
            parseBrowserURL(validatedURL);
            tab.state.url = validatedURL;
            tab.state.title = "";
          } catch {
            // Keep prior valid URL.
          }
          tab.state.error = clippedText(errorDescription, 300);
        }
        this.publish(tab);
      },
    );
    wc.on("render-process-gone", (_event, details) => {
      if (!isCurrentView()) return;
      tab.debuggerAttached = false;
      tab.state.error = details.reason || "render process gone";
      tab.state.loading = false;
      tab.lastScreenshot = "";
      this.publish(tab);
    });
  }

  private switchTabProfile(tab: BrowserTab, nextProfileId: string): void {
    const resolved = normalizeBrowserProfileId(nextProfileId);
    if (tab.profileId === resolved) return;
    const win = this.mainWindow;
    if (!win || win.isDestroyed()) {
      throw new Error("browser workbench closed");
    }

    tab.cancelActivePick?.();
    tab.cancelActivePick = null;
    if (tab.detached && !tab.detached.isDestroyed()) {
      tab.detached.destroy();
    }
    tab.detached = null;

    const oldView = tab.view;
    const oldWc = oldView.webContents;
    const wasVisible = tab.visible;
    const prevUrl = tab.state.url;
    const hostZoom = !win.webContents.isDestroyed()
      ? win.webContents.getZoomFactor() || 1
      : 1;

    const nextSession = this.getSessionForProfile(resolved);
    const nextView = new WebContentsView({
      webPreferences: {
        session: nextSession,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        webSecurity: true,
        devTools: true,
      },
    });
    if (wasVisible && tab.viewport.width > 0 && tab.viewport.height > 0) {
      nextView.setBounds({
        x: Math.round(tab.viewport.x * hostZoom),
        y: Math.round(tab.viewport.y * hostZoom),
        width: Math.round(tab.viewport.width * hostZoom),
        height: Math.round(tab.viewport.height * hostZoom),
      });
      nextView.setVisible(true);
    } else {
      nextView.setVisible(false);
    }
    win.contentView.addChildView(nextView);

    tab.view = nextView;
    tab.profile = nextSession;
    tab.profileId = resolved;
    tab.hostZoom = hostZoom;
    tab.lastScreenshot = "";
    tab.debuggerAttached = false;
    tab.state.profileId = resolved;
    tab.state.error = "";
    tab.state.back = false;
    tab.state.forward = false;
    tab.state.loading = Boolean(prevUrl);

    if (tab.attachedToWindow) {
      try {
        win.contentView.removeChildView(oldView);
      } catch {
        // Already removed.
      }
    }
    tab.attachedToWindow = true;
    if (!oldWc.isDestroyed()) {
      if (oldWc.debugger.isAttached()) {
        try {
          oldWc.debugger.detach();
        } catch {
          // Ignore.
        }
      }
      oldWc.close();
    }

    this.attachViewListeners(tab, win);
    applyZoom(tab);
    this.publish(tab);

    if (prevUrl) {
      const id = tab.state.id;
      void nextView.webContents.loadURL(prevUrl).catch((err: unknown) => {
        if (
          this.tabs.get(id) !== tab ||
          tab.view !== nextView ||
          isAbortedError(err)
        ) {
          return;
        }
        tab.state.loading = false;
        if (!tab.state.error) {
          const msg = err instanceof Error ? err.message : String(err);
          tab.state.error = clippedText(msg, 300);
        }
        this.publish(tab);
      });
    }
  }

  async open(
    agent: string,
    id: string,
    raw: string,
    profileId?: string,
  ): Promise<BrowserState> {
    if (!isValidBrowserTab(agent, id)) {
      throw new Error("invalid browser tab");
    }
    if (raw) {
      parseBrowserURL(raw);
    }
    const win = this.mainWindow;
    if (!win || win.isDestroyed()) {
      throw new Error("browser workbench closed");
    }
    const resolvedProfileId = normalizeBrowserProfileId(profileId);
    const existing = this.tabs.get(id);
    if (existing) {
      if (existing.agent !== agent) {
        throw new Error("browser tab belongs to a different Agent");
      }
      if (profileId && existing.profileId !== resolvedProfileId) {
        this.switchTabProfile(existing, resolvedProfileId);
      }
      return { ...existing.state };
    }

    const profile = this.getSessionForProfile(resolvedProfileId);

    const view = new WebContentsView({
      webPreferences: {
        session: profile,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        webSecurity: true,
        devTools: true,
      },
    });
    view.setVisible(false);
    win.contentView.addChildView(view);

    const tab: BrowserTab = {
      agent,
      profileId: resolvedProfileId,
      view,
      profile,
      detached: null,
      viewport: { x: 0, y: 0, width: 0, height: 0 },
      hostZoom: win.webContents.getZoomFactor() || 1,
      visible: false,
      lastScreenshot: "",
      state: {
        id,
        url: raw,
        title: "",
        error: "",
        back: false,
        forward: false,
        loading: false,
        zoom: 1,
        appearance: "system",
        profileId: resolvedProfileId,
      },
      attachedToWindow: true,
      debuggerAttached: false,
      cancelActivePick: null,
    };
    this.tabs.set(id, tab);
    this.attachViewListeners(tab, win);

    if (raw) {
      tab.state.loading = true;
      void view.webContents.loadURL(raw).catch((err: unknown) => {
        if (this.tabs.get(id) !== tab || tab.view !== view || isAbortedError(err)) {
          return;
        }
        tab.state.loading = false;
        // Preserve the cleaner errorDescription already captured by did-fail-load.
        if (!tab.state.error) {
          const msg = err instanceof Error ? err.message : String(err);
          tab.state.error = clippedText(msg, 300);
        }
        this.publish(tab);
      });
    }
    return { ...tab.state };
  }

  close(id: string): void {
    const tab = this.tabs.get(id);
    if (!tab) return;
    this.tabs.delete(id);
    this.destroyTab(tab);
  }

  place(id: string, box: BrowserViewport): void {
    const tab = this.tabs.get(id);
    if (!tab) return;
    if (
      !Number.isFinite(box.x) ||
      !Number.isFinite(box.y) ||
      !Number.isFinite(box.width) ||
      !Number.isFinite(box.height)
    ) {
      return;
    }
    const win = this.mainWindow;
    const hostZoom =
      win && !win.isDestroyed() && !win.webContents.isDestroyed()
        ? win.webContents.getZoomFactor() || 1
        : 1;
    const prev = tab.viewport;
    const next: BrowserViewport = {
      x: Math.round(box.x),
      y: Math.round(box.y),
      width: Math.round(box.width),
      height: Math.round(box.height),
      scale: box.scale,
    };
    const nextVisible = next.width > 0 && next.height > 0;
    if (
      prev.x === next.x &&
      prev.y === next.y &&
      prev.width === next.width &&
      prev.height === next.height &&
      prev.scale === next.scale &&
      tab.hostZoom === hostZoom &&
      tab.visible === nextVisible
    ) {
      return;
    }
    tab.viewport = next;
    tab.hostZoom = hostZoom;
    if (nextVisible) {
      tab.view.setBounds({
        x: Math.round(next.x * hostZoom),
        y: Math.round(next.y * hostZoom),
        width: Math.round(next.width * hostZoom),
        height: Math.round(next.height * hostZoom),
      });
      tab.view.setVisible(true);
      tab.visible = true;
      // Re-apply per-tab zoom when shown to mitigate Chromium's same-origin HostZoomMap sharing.
      applyZoom(tab);
    } else {
      tab.view.setVisible(false);
      tab.visible = false;
    }
  }

  async command(id: string, action: string, value: string): Promise<void> {
    const tab = this.requireTab(id);
    const wc = tab.view.webContents;

    if (action === "clearCookies") {
      await tab.profile.clearStorageData({ storages: ["cookies"] });
      return;
    }
    if (action === "clearCache") {
      await tab.profile.clearCache();
      return;
    }
    if (action === "setProfile") {
      if (!isValidBrowserProfileId(value)) {
        throw new Error("invalid browser profile");
      }
      this.switchTabProfile(tab, value);
      return;
    }

    if (wc.isDestroyed()) {
      throw new Error("browser tab closed");
    }

    switch (action) {
      case "navigate": {
        parseBrowserURL(value);
        tab.cancelActivePick?.();
        tab.state.url = value;
        tab.state.title = "";
        tab.state.error = "";
        tab.state.loading = true;
        tab.lastScreenshot = "";
        this.publish(tab);
        void wc.loadURL(value).catch((err: unknown) => {
          if (this.tabs.get(id) !== tab || isAbortedError(err)) return;
          tab.state.loading = false;
          if (!tab.state.error) {
            const msg = err instanceof Error ? err.message : String(err);
            tab.state.error = clippedText(msg, 300);
          }
          this.publish(tab);
        });
        return;
      }
      case "back":
        if (wc.navigationHistory.canGoBack()) {
          tab.cancelActivePick?.();
          wc.navigationHistory.goBack();
        }
        break;
      case "forward":
        if (wc.navigationHistory.canGoForward()) {
          tab.cancelActivePick?.();
          wc.navigationHistory.goForward();
        }
        break;
      case "reload":
      case "hardReload": {
        tab.cancelActivePick?.();
        const hadError = tab.state.error !== "";
        tab.state.loading = true;
        tab.state.error = "";
        this.publish(tab);
        if (hadError && tab.state.url) {
          void wc.loadURL(tab.state.url).catch((err: unknown) => {
            if (this.tabs.get(id) !== tab || isAbortedError(err)) return;
            tab.state.loading = false;
            if (!tab.state.error) {
              const msg = err instanceof Error ? err.message : String(err);
              tab.state.error = clippedText(msg, 300);
            }
            this.publish(tab);
          });
        } else if (action === "hardReload") {
          wc.reloadIgnoringCache();
        } else {
          wc.reload();
        }
        return;
      }
      case "stop":
        wc.stop();
        tab.state.loading = false;
        break;
      case "inspect":
        wc.openDevTools({ mode: "detach" });
        break;
      case "appearance": {
        if (value !== "system" && value !== "dark" && value !== "light") {
          throw new Error("invalid appearance");
        }
        await this.applyAppearance(tab, value);
        tab.state.appearance = value;
        break;
      }
      case "zoom": {
        const zoom = Number(value);
        if (!Number.isFinite(zoom) || zoom < 0.5 || zoom > 3) {
          throw new Error("invalid zoom");
        }
        tab.state.zoom = zoom;
        applyZoom(tab);
        break;
      }
      case "window": {
        if (tab.detached && !tab.detached.isDestroyed()) {
          tab.detached.focus();
          return;
        }
        parseBrowserURL(tab.state.url);
        const detached = new BrowserWindow({
          title: tab.state.title || "Lever",
          width: 960,
          height: 700,
          webPreferences: {
            session: tab.profile,
            contextIsolation: true,
            nodeIntegration: false,
            sandbox: true,
            webSecurity: true,
            devTools: true,
            zoomFactor: tab.state.zoom,
          },
        });
        tab.detached = detached;
        detached.on("closed", () => {
          if (tab.detached === detached) {
            tab.detached = null;
          }
        });
        guardBrowserNavigation(detached.webContents);
        attachBrowserContextMenu(
          detached.webContents,
          () => (detached.isDestroyed() ? null : detached),
          this.getLocale,
        );
        if (this.viewShortcuts) {
          attachNonDarwinShortcuts(detached.webContents, this.viewShortcuts);
        }
        void detached.loadURL(tab.state.url).catch(() => {});
        break;
      }
      default:
        throw new Error(`unknown browser action "${action}"`);
    }
    this.publish(tab);
  }

  async screenshot(id: string): Promise<string> {
    const tab = this.requireTab(id);
    const wc = tab.view.webContents;
    if (wc.isDestroyed()) {
      throw new Error("browser tab closed");
    }
    if (!tab.visible && tab.lastScreenshot) {
      return tab.lastScreenshot;
    }
    const image = await wc.capturePage();
    const png = image.toPNG();
    if (png.length === 0) {
      if (tab.lastScreenshot) {
        return tab.lastScreenshot;
      }
      throw new Error("screenshot unavailable or larger than 20 MiB");
    }
    if (png.length > MAX_SCREENSHOT_BYTES) {
      throw new Error("screenshot unavailable or larger than 20 MiB");
    }
    const b64 = png.toString("base64");
    tab.lastScreenshot = b64;
    return b64;
  }

  async pick(id: string): Promise<BrowserElement | null> {
    const tab = this.requireTab(id);
    const wc = tab.view.webContents;
    if (wc.isDestroyed()) {
      throw new Error("browser tab closed");
    }
    tab.cancelActivePick?.();
    if (this.pickerSource === null) {
      this.pickerSource = loadPickerScript();
    }
    wc.focus();

    let cancelled = false;
    const result = await new Promise<unknown>((resolvePick, rejectPick) => {
      let settled = false;
      const cleanup = () => {
        if (tab.cancelActivePick === cancel) {
          tab.cancelActivePick = null;
        }
        if (!wc.isDestroyed()) {
          wc.removeListener("did-navigate", cancel);
          wc.removeListener("render-process-gone", cancel);
          wc.removeListener("destroyed", cancel);
        }
      };
      const cancel = () => {
        if (settled) return;
        settled = true;
        cancelled = true;
        cleanup();
        resolvePick(null);
      };
      tab.cancelActivePick = cancel;
      wc.once("did-navigate", cancel);
      wc.once("render-process-gone", cancel);
      wc.once("destroyed", cancel);

      void wc.executeJavaScript(this.pickerSource!, true).then(
        (value) => {
          if (settled) return;
          settled = true;
          cleanup();
          resolvePick(value);
        },
        (err: unknown) => {
          if (settled) return;
          settled = true;
          cleanup();
          if (wc.isDestroyed() || this.tabs.get(id) !== tab) {
            resolvePick(null);
            return;
          }
          rejectPick(err);
        },
      );
    });

    if (cancelled || result === null || result === undefined || wc.isDestroyed()) {
      return null;
    }
    if (typeof result !== "object") {
      throw new Error("invalid element");
    }
    const fields = result as Record<string, unknown>;
    const parsedUrl = parseBrowserURL(wc.getURL());
    parsedUrl.search = "";
    parsedUrl.hash = "";

    const tag = fields.tag;
    const text = fields.text;
    const selector = fields.selector;
    if (
      typeof tag !== "string" ||
      typeof text !== "string" ||
      typeof selector !== "string" ||
      tag.length > 4096 ||
      text.length > 4096 ||
      selector.length > 4096
    ) {
      throw new Error("invalid element description");
    }
    if (!tag || !selector) {
      throw new Error("missing element description");
    }
    return {
      url: parsedUrl.toString(),
      tag,
      text: INPUT_TAGS.has(tag) ? "" : text,
      selector,
    };
  }

  cancelPick(id: string): void {
    const tab = this.tabs.get(id);
    if (!tab) return;
    tab.cancelActivePick?.();
    if (tab.view.webContents.isDestroyed()) return;
    void tab.view.webContents
      .executeJavaScript(
        'window.dispatchEvent(new Event("lever:cancel-element-pick"))',
      )
      .catch(() => {});
  }
}
