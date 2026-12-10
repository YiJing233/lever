import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";

interface AndroidTerminalBridge {
  onReady(cols: number, rows: number): void;
  onAck(): void;
  onInputBase64(base64: string): void;
  onResize(cols: number, rows: number): void;
}

declare global {
  interface Window {
    leverTerminalAndroid?: AndroidTerminalBridge;
    leverTerminal?: {
      writeBase64(base64: string): void;
      reset(): void;
      applyRemoteSize(cols: number, rows: number): void;
      setReadOnly(readOnly: boolean): void;
      setFontSize(sizePx: number): void;
      setTheme(dark: boolean): void;
      focus(): void;
      fit(): void;
    };
  }
}

function darkTheme() {
  return {
    background: "#0a0a0c",
    foreground: "#f4f4f6",
    cursor: "#f4f4f6",
    cursorAccent: "#0a0a0c",
    selectionBackground: "#27272a",
    black: "#202024",
    red: "#cc7979",
    green: "#83b693",
    yellow: "#c1a673",
    blue: "#8ca8c8",
    magenta: "#b59ac6",
    cyan: "#81b7bc",
    white: "#c4c4c8",
    brightBlack: "#787880",
    brightRed: "#e69b9b",
    brightGreen: "#a0cba9",
    brightYellow: "#d9c292",
    brightBlue: "#a9c2df",
    brightMagenta: "#cdb5df",
    brightCyan: "#a0cfd2",
    brightWhite: "#f0f0f2",
  };
}

function lightTheme() {
  return {
    background: "#ffffff",
    foreground: "#111114",
    cursor: "#111114",
    cursorAccent: "#ffffff",
    selectionBackground: "#e4e4e7",
    black: "#202024",
    red: "#974646",
    green: "#396945",
    yellow: "#795b26",
    blue: "#425e85",
    magenta: "#725480",
    cyan: "#386b70",
    white: "#c9c9ce",
    brightBlack: "#66666e",
    brightRed: "#a65050",
    brightGreen: "#47794e",
    brightYellow: "#866429",
    brightBlue: "#4c7095",
    brightMagenta: "#84638d",
    brightCyan: "#467e82",
    brightWhite: "#f5f5f6",
  };
}

function base64ToBytes(b64: string): Uint8Array {
  const binary = atob(b64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes;
}

function bytesToBase64(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i++) {
    binary += String.fromCharCode(bytes[i]);
  }
  return btoa(binary);
}

const root = document.getElementById("root")!;
const encoder = new TextEncoder();
const term = new Terminal({
  cursorBlink: true,
  fontFamily: 'ui-monospace, "JetBrains Mono", Menlo, Consolas, monospace',
  fontSize: 13,
  minimumContrastRatio: 4.5,
  scrollback: 5000,
  theme: darkTheme(),
  allowProposedApi: false,
  disableStdin: true,
});
const fitAddon = new FitAddon();
term.loadAddon(fitAddon);
term.open(root);

let applyingRemoteSize = false;
let lastCols = term.cols;
let lastRows = term.rows;

function measureAndReport() {
  if (applyingRemoteSize || !root.clientWidth || !root.clientHeight) return;
  const proposed = fitAddon.proposeDimensions();
  if (!proposed) return;
  const cols = Math.max(2, Math.min(proposed.cols, 500));
  const rows = Math.max(1, Math.min(proposed.rows, 300));
  if (cols !== lastCols || rows !== lastRows) {
    lastCols = cols;
    lastRows = rows;
    window.leverTerminalAndroid?.onResize(cols, rows);
  }
}

term.onData((data) => {
  window.leverTerminalAndroid?.onInputBase64(
    bytesToBase64(encoder.encode(data)),
  );
});

term.onBinary((data) => {
  const bytes = Uint8Array.from(data, (ch) => ch.charCodeAt(0) & 0xff);
  window.leverTerminalAndroid?.onInputBase64(bytesToBase64(bytes));
});

const observer = new ResizeObserver(() => measureAndReport());
observer.observe(root);

window.leverTerminal = {
  writeBase64(base64: string) {
    const bytes = base64ToBytes(base64);
    term.write(bytes, () => {
      window.leverTerminalAndroid?.onAck();
    });
  },
  reset() {
    // Cancel any incomplete escape sequence then full-reset in-band.
    term.write("\x18\x1bc");
  },
  applyRemoteSize(cols: number, rows: number) {
    if (cols < 2 || cols > 500 || rows < 1 || rows > 300) return;
    term.write(new Uint8Array(), () => {
      applyingRemoteSize = true;
      term.resize(cols, rows);
      applyingRemoteSize = false;
    });
  },
  setReadOnly(readOnly: boolean) {
    term.options.disableStdin = readOnly;
    term.options.cursorBlink = !readOnly;
  },
  setFontSize(sizePx: number) {
    const clamped = Math.max(9, Math.min(20, sizePx));
    term.options.fontSize = clamped;
    requestAnimationFrame(() => measureAndReport());
  },
  setTheme(dark: boolean) {
    document.documentElement.classList.toggle("light", !dark);
    term.options.theme = dark ? darkTheme() : lightTheme();
  },
  focus() {
    term.focus();
  },
  fit() {
    measureAndReport();
  },
};

requestAnimationFrame(() => {
  const proposed = fitAddon.proposeDimensions();
  if (proposed) {
    lastCols = Math.max(2, Math.min(proposed.cols, 500));
    lastRows = Math.max(1, Math.min(proposed.rows, 300));
  }
  window.leverTerminalAndroid?.onReady(lastCols, lastRows);
});
