import { BrowserWindow, Notification, type WebContents } from "electron";
import type { NotificationTarget } from "../shared/contract";

const MAX_ACTIVE_NOTIFICATIONS = 200;

export class NotificationsService {
  private clicked: NotificationTarget | null = null;
  private seen = new Set<string>();
  private active = new Set<Notification>();
  private getMainWindow: () => BrowserWindow | null = () => null;
  private showMainWindow: (onShown?: () => void) => void = () => {};

  setWindowHooks(
    getMainWindow: () => BrowserWindow | null,
    showMainWindow: (onShown?: () => void) => void,
  ): void {
    this.getMainWindow = getMainWindow;
    this.showMainWindow = showMainWindow;
  }

  supported(): boolean {
    return Notification.isSupported();
  }

  private markSeen(id: string): boolean {
    if (!id) return false;
    if (this.seen.has(id)) return true;
    if (this.seen.size > 2000) {
      this.seen.clear();
    }
    this.seen.add(id);
    return false;
  }

  private isWindowActive(win: BrowserWindow | null): boolean {
    return Boolean(
      win && !win.isDestroyed() && win.isVisible() && win.isFocused(),
    );
  }

  show(
    sender: WebContents,
    id: string,
    target: NotificationTarget,
    title: string,
    body: string,
  ): void {
    if (!Notification.isSupported()) return;
    const win = BrowserWindow.fromWebContents(sender);
    if (!win || this.isWindowActive(win)) return;
    if (this.markSeen(id)) return;
    this.deliver(target, title, body);
  }

  showBackground(
    id: string,
    target: NotificationTarget,
    title: string,
    body: string,
  ): void {
    if (!Notification.isSupported()) return;
    if (this.isWindowActive(this.getMainWindow())) return;
    if (this.markSeen(id)) return;
    this.deliver(target, title, body);
  }

  private deliver(
    target: NotificationTarget,
    title: string,
    body: string,
  ): void {
    if (this.active.size >= MAX_ACTIVE_NOTIFICATIONS) {
      const oldest = this.active.values().next().value;
      if (oldest) this.active.delete(oldest);
    }
    const notice = new Notification({ title, body });
    this.active.add(notice);
    const cleanup = () => {
      this.active.delete(notice);
    };
    notice.on("click", () => {
      cleanup();
      try {
        notice.close();
      } catch {
        // Non-fatal.
      }
      this.openTarget(target);
    });
    notice.on("close", cleanup);
    notice.on("failed", cleanup);
    notice.show();
  }

  queueTarget(target: NotificationTarget): void {
    this.clicked = { ...target };
  }

  takeClick(): NotificationTarget | null {
    const target = this.clicked;
    this.clicked = null;
    return target;
  }

  openTarget(target: NotificationTarget): void {
    this.queueTarget(target);
    this.showMainWindow(() => {
      const win = this.getMainWindow();
      if (win && !win.isDestroyed() && !win.webContents.isDestroyed()) {
        win.webContents.send("lever:agent-notification-clicked", {});
      }
    });
  }
}
