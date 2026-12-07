import { Dialogs, isDesktopApp } from "../api/desktop.ts";

function execCommandCopy(text: string): boolean {
  if (
    typeof document === "undefined" ||
    !document.body ||
    typeof document.execCommand !== "function"
  ) {
    return false;
  }

  const active =
    typeof HTMLElement !== "undefined" &&
    document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null;
  const selection = document.getSelection?.() ?? null;
  const savedRanges: Range[] = [];
  if (selection) {
    for (let i = 0; i < selection.rangeCount; i += 1) {
      const range = selection.getRangeAt(i);
      savedRanges.push(
        typeof range.cloneRange === "function" ? range.cloneRange() : range,
      );
    }
  }

  // Mount inside an open dialog so modal focus traps (e.g. Radix Dialog) do
  // not steal focus back before document.execCommand("copy") executes.
  const container = active?.closest?.('[role="dialog"]') ?? document.body;
  const textarea = document.createElement("textarea");
  textarea.value = text;
  textarea.setAttribute("readonly", "");
  textarea.setAttribute("aria-hidden", "true");
  textarea.tabIndex = -1;
  Object.assign(textarea.style, {
    position: "fixed",
    top: "0",
    left: "0",
    width: "1px",
    height: "1px",
    padding: "0",
    border: "0",
    outline: "none",
    boxShadow: "none",
    background: "transparent",
    opacity: "0",
    pointerEvents: "none",
    fontSize: "16px",
  });

  container.appendChild(textarea);
  try {
    textarea.focus({ preventScroll: true });
    textarea.select();
    textarea.setSelectionRange?.(0, textarea.value.length);
    return Boolean(document.execCommand("copy"));
  } catch {
    return false;
  } finally {
    textarea.remove();
    if (selection) {
      try {
        selection.removeAllRanges();
        for (const range of savedRanges) {
          selection.addRange(range);
        }
      } catch {
        // Ignore if previously selected nodes were detached.
      }
    }
    if (active?.isConnected) {
      active.focus({ preventScroll: true });
    }
  }
}

async function copyTextViaBrowser(text: string): Promise<void> {
  const writeText =
    typeof navigator !== "undefined"
      ? navigator.clipboard?.writeText
      : undefined;
  if (typeof writeText === "function") {
    // Call synchronously before any `await` so Safari/WebKit preserves the user gesture.
    let pending: Promise<void>;
    try {
      pending = writeText.call(navigator.clipboard, text);
    } catch (error) {
      if (execCommandCopy(text)) return;
      throw error;
    }
    try {
      await pending;
      return;
    } catch (error) {
      if (execCommandCopy(text)) return;
      throw error;
    }
  }
  if (execCommandCopy(text)) return;
  throw new Error("Clipboard API unavailable");
}

/**
 * Copies plain text to the system clipboard across desktop and browser runtimes.
 *
 * Uses the native desktop clipboard bridge when running inside the desktop app,
 * invokes `navigator.clipboard.writeText` synchronously inside browser click
 * handlers to preserve user activation (Safari/WebKit), and falls back to a
 * hidden textarea with `document.execCommand("copy")` in non-HTTPS contexts or
 * when async clipboard access is denied.
 */
export async function copyTextToClipboard(text: string): Promise<void> {
  if (!isDesktopApp()) {
    return copyTextViaBrowser(text);
  }
  try {
    await Dialogs.writeClipboard(text, "");
  } catch (desktopError) {
    try {
      await copyTextViaBrowser(text);
    } catch {
      throw desktopError;
    }
  }
}
