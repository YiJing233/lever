import {
  app,
  BrowserWindow,
  clipboard,
  dialog,
  Menu,
  shell,
  type MenuItemConstructorOptions,
  type WebContents,
} from "electron";
import { statSync } from "node:fs";
import { realpath, stat } from "node:fs/promises";
import { resolve } from "node:path";
import type { ContextMenuItem } from "../shared/contract";
import { nativeText } from "./locale";
import { openPreviewInSystemBrowser } from "./sidecar";
import { expandHomePath } from "./util";

function escapeMenuLabel(label: string): string {
  if (process.platform === "darwin") return label;
  return label.replace(/&/g, "&&");
}

function resolveExistingDirectory(rawPath: string): string | undefined {
  const expanded = expandHomePath(rawPath);
  if (!expanded) return undefined;
  try {
    const absolute = resolve(expanded);
    if (statSync(absolute).isDirectory()) {
      return absolute;
    }
  } catch {
    // Non-existent or inaccessible defaultPath; let OS dialog pick default.
  }
  return undefined;
}

export class DialogsService {
  constructor(
    private readonly sidecarBinary: string,
    private readonly getLocale: () => string,
    private readonly getVersion: () => string = () => app.getVersion() || "dev",
  ) {}

  showAbout(): void {
    app.setAboutPanelOptions({
      applicationName: "Lever",
      applicationVersion: this.getVersion(),
    });
    app.showAboutPanel();
  }

  async openPreviewInBrowser(path: string, fragment: string): Promise<void> {
    if (!path.trim()) {
      throw new Error("expected a local HTML file");
    }
    await openPreviewInSystemBrowser(this.sidecarBinary, path, fragment);
  }

  showContextMenu(
    sender: WebContents,
    items: ContextMenuItem[],
    x: number,
    y: number,
  ): Promise<string> {
    const win = BrowserWindow.fromWebContents(sender);
    if (!win || win.isDestroyed()) return Promise.resolve("");
    const safeItems = Array.isArray(items) ? items : [];
    if (!safeItems.some((item) => Boolean(item?.id))) {
      return Promise.resolve("");
    }
    const zoom = sender.isDestroyed() ? 1 : sender.getZoomFactor() || 1;
    return new Promise<string>((resolveChoice) => {
      let chosen = "";
      let settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        resolveChoice(chosen);
      };
      const template: MenuItemConstructorOptions[] = safeItems.map((item) => {
        if (!item.id) return { type: "separator" };
        return {
          id: item.id,
          label: escapeMenuLabel(item.label),
          enabled: !item.disabled,
          click: () => {
            chosen = item.id;
            done();
          },
        };
      });
      const menu = Menu.buildFromTemplate(template);
      const hasCoords = Number.isFinite(x) && Number.isFinite(y);
      menu.popup({
        window: win,
        x: hasCoords ? Math.round(x * zoom) : undefined,
        y: hasCoords ? Math.round(y * zoom) : undefined,
        callback: () => {
          // Allow click handler (which can fire right around menu close) to win.
          if (process.platform === "linux") {
            setTimeout(done, 16);
          } else {
            setImmediate(done);
          }
        },
      });
    });
  }

  async openPath(targetPath: string): Promise<void> {
    const err = await shell.openPath(expandHomePath(targetPath));
    if (err) throw new Error(err);
  }

  writeClipboard(text: string, markup: string): void {
    if (markup) {
      clipboard.write({ text, html: markup });
    } else {
      clipboard.writeText(text);
    }
  }

  readClipboardText(): string {
    return clipboard.readText();
  }

  async openDirectory(targetPath: string): Promise<void> {
    const expanded = expandHomePath(targetPath);
    const canonical = await realpath(expanded);
    const info = await stat(canonical);
    if (!info.isDirectory()) {
      throw new Error(`Not a directory: ${targetPath}`);
    }
    const err = await shell.openPath(canonical);
    if (err) throw new Error(err);
  }

  showItemInFolder(targetPath: string): void {
    const absolute = resolve(expandHomePath(targetPath));
    statSync(absolute);
    shell.showItemInFolder(absolute);
  }

  async pickDirectories(
    sender: WebContents,
    defaultPath: string,
    multiple: boolean,
  ): Promise<string[]> {
    const win = BrowserWindow.fromWebContents(sender);
    const properties: Array<
      "openDirectory" | "createDirectory" | "multiSelections"
    > = ["openDirectory", "createDirectory"];
    if (multiple) properties.push("multiSelections");
    const opts = {
      title: nativeText(this.getLocale(), process.platform).chooseDirectory,
      defaultPath: resolveExistingDirectory(defaultPath),
      properties,
    };
    const result =
      win && !win.isDestroyed()
        ? await dialog.showOpenDialog(win, opts)
        : await dialog.showOpenDialog(opts);
    return result.canceled ? [] : result.filePaths;
  }

  async notePDF(sender: WebContents): Promise<string> {
    const buf = await sender.printToPDF({
      pageSize: "A4",
      printBackground: true,
    });
    return buf.toString("base64");
  }
}
