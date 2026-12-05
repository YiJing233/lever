import type { MCPServerInput } from "@/api/types.gen";

export type McpPreset = {
  id: string;
  name: string;
  category: "browser" | "computer" | "dev";
  transport: "stdio" | "http";
  command?: string;
  args?: string[];
  url?: string;
  headers?: Record<string, string>;
  secretHeaderKeys?: string[];
  descriptionKey: string;
  hintKey?: string;
};

export const MCP_PRESETS: readonly McpPreset[] = [
  {
    id: "chrome-devtools",
    name: "Chrome DevTools",
    category: "browser",
    transport: "stdio",
    command: "npx",
    args: ["-y", "chrome-devtools-mcp@latest", "--autoConnect"],
    descriptionKey: "mcp.preset.chromeDevtoolsDesc",
    hintKey: "mcp.preset.chromeDevtoolsHint",
  },
  {
    id: "agent-browser",
    name: "Agent Browser",
    category: "browser",
    transport: "stdio",
    command: "agent-browser",
    args: ["mcp"],
    descriptionKey: "mcp.preset.agentBrowserDesc",
    hintKey: "mcp.preset.agentBrowserHint",
  },
  {
    id: "playwright",
    name: "Playwright",
    category: "browser",
    transport: "stdio",
    command: "npx",
    args: ["-y", "@playwright/mcp@latest"],
    descriptionKey: "mcp.preset.playwrightDesc",
  },
  {
    id: "cua-driver",
    name: "Cua Driver",
    category: "computer",
    transport: "stdio",
    command: "cua-driver",
    args: ["mcp"],
    descriptionKey: "mcp.preset.cuaDriverDesc",
    hintKey: "mcp.preset.cuaDriverHint",
  },
  {
    id: "context7",
    name: "Context7",
    category: "dev",
    transport: "stdio",
    command: "npx",
    args: ["-y", "@upstash/context7-mcp"],
    descriptionKey: "mcp.preset.context7Desc",
  },
  {
    id: "github",
    name: "GitHub",
    category: "dev",
    transport: "http",
    url: "https://api.githubcopilot.com/mcp/",
    secretHeaderKeys: ["Authorization"],
    descriptionKey: "mcp.preset.githubDesc",
  },
];

const SECRET_KEY_RE =
  /(^|[_-])(token|secret|password|passwd|pwd|api[_-]?key|access[_-]?key|private[_-]?key|auth|authorization|cookie|credential|dsn|connection[_-]?string|database[_-]?url|database[_-]?uri)($|[_-])/i;

export function looksLikeSecretKey(key: string): boolean {
  const trimmed = key.trim();
  if (!trimmed) return false;
  return (
    trimmed.toLowerCase() === "authorization" ||
    trimmed.toLowerCase() === "x-api-key" ||
    SECRET_KEY_RE.test(trimmed)
  );
}

export function sanitizeMcpId(raw: string): string {
  const cleaned = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^[^a-z0-9]+/, "")
    .slice(0, 64);
  return cleaned;
}

export type ParsedMcpEntry = {
  input: MCPServerInput;
  secretKeys: string[];
};

export type ParseMcpJsonResult =
  | { entries: ParsedMcpEntry[]; error?: never }
  | { entries?: never; error: string };

export function parseMcpServersJson(raw: string): ParseMcpJsonResult {
  const text = raw.trim();
  if (!text) return { error: "empty" };
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return { error: "invalid_json" };
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    return { error: "invalid_shape" };
  }
  const root = parsed as Record<string, unknown>;
  const mapSource =
    root.mcpServers &&
    typeof root.mcpServers === "object" &&
    !Array.isArray(root.mcpServers)
      ? (root.mcpServers as Record<string, unknown>)
      : root.mcp_servers &&
          typeof root.mcp_servers === "object" &&
          !Array.isArray(root.mcp_servers)
        ? (root.mcp_servers as Record<string, unknown>)
        : root;

  const entries: ParsedMcpEntry[] = [];
  const seen = new Set<string>();
  for (const [rawKey, value] of Object.entries(mapSource)) {
    if (!value || typeof value !== "object" || Array.isArray(value)) {
      return { error: "invalid_entry" };
    }
    const cfg = value as Record<string, unknown>;
    const id = sanitizeMcpId(rawKey);
    if (!id || id === "lever" || seen.has(id)) {
      return { error: id === "lever" ? "reserved_id" : "invalid_id" };
    }
    seen.add(id);

    const url = typeof cfg.url === "string" ? cfg.url.trim() : "";
    const command = typeof cfg.command === "string" ? cfg.command.trim() : "";
    const explicitType =
      typeof cfg.type === "string" ? cfg.type.trim().toLowerCase() : "";
    const isHttp = explicitType === "http" || (!command && url.length > 0);
    const isStdio = explicitType === "stdio" || (!isHttp && command.length > 0);
    if (!isHttp && !isStdio) {
      return { error: "missing_transport" };
    }

    const secretKeys: string[] = [];
    if (isHttp) {
      if (!/^https?:\/\//i.test(url)) {
        return { error: "invalid_url" };
      }
      const headers: Record<string, string> = {};
      const secretHeaders: Record<string, string> = {};
      const rawHeaders =
        (cfg.headers && typeof cfg.headers === "object" && !Array.isArray(cfg.headers)
          ? cfg.headers
          : cfg.http_headers &&
              typeof cfg.http_headers === "object" &&
              !Array.isArray(cfg.http_headers)
            ? cfg.http_headers
            : null) as Record<string, unknown> | null;
      if (rawHeaders) {
        for (const [k, v] of Object.entries(rawHeaders)) {
          const key = k.trim();
          const val = v == null ? "" : String(v);
          if (!key) continue;
          if (looksLikeSecretKey(key)) {
            secretHeaders[key] = val;
            secretKeys.push(key);
          } else {
            headers[key] = val;
          }
        }
      }
      entries.push({
        input: {
          id,
          name: rawKey.trim(),
          transport: "http",
          enabled: cfg.enabled !== false,
          url,
          headers: Object.keys(headers).length ? headers : undefined,
          secretHeaders: Object.keys(secretHeaders).length
            ? secretHeaders
            : undefined,
        },
        secretKeys,
      });
    } else {
      const args = Array.isArray(cfg.args)
        ? cfg.args.map((item) => String(item))
        : [];
      const env: Record<string, string> = {};
      const secretEnv: Record<string, string> = {};
      if (cfg.env && typeof cfg.env === "object" && !Array.isArray(cfg.env)) {
        for (const [k, v] of Object.entries(cfg.env as Record<string, unknown>)) {
          const key = k.trim();
          const val = v == null ? "" : String(v);
          if (!key) continue;
          if (looksLikeSecretKey(key)) {
            secretEnv[key] = val;
            secretKeys.push(key);
          } else {
            env[key] = val;
          }
        }
      }
      entries.push({
        input: {
          id,
          name: rawKey.trim(),
          transport: "stdio",
          enabled: cfg.enabled !== false,
          command,
          args,
          env: Object.keys(env).length ? env : undefined,
          secretEnv: Object.keys(secretEnv).length ? secretEnv : undefined,
        },
        secretKeys,
      });
    }
  }
  if (!entries.length) return { error: "empty" };
  return { entries };
}

export function splitArgsLine(line: string): string[] {
  const out: string[] = [];
  let current = "";
  let quote: '"' | "'" | null = null;
  let escaping = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (escaping) {
      current += ch;
      escaping = false;
      continue;
    }
    if (ch === "\\" && quote !== "'") {
      escaping = true;
      continue;
    }
    if (quote) {
      if (ch === quote) quote = null;
      else current += ch;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      continue;
    }
    if (/\s/.test(ch)) {
      if (current) {
        out.push(current);
        current = "";
      }
      continue;
    }
    current += ch;
  }
  if (current) out.push(current);
  return out;
}

export function formatArgsLine(args?: string[]): string {
  if (!args?.length) return "";
  return args
    .map((arg) =>
      /[\s"'\\]/.test(arg) ? `"${arg.replace(/(["\\])/g, "\\$1")}"` : arg,
    )
    .join(" ");
}

export function formatTokenCount(tokens: number): string {
  if (tokens >= 1000) {
    return `~${(tokens / 1000).toFixed(1).replace(/\.0$/, "")}k`;
  }
  return `~${tokens}`;
}
