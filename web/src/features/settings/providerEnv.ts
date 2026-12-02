export const MAX_ENV_VARS = 64;
export const MAX_ENV_NAME_LEN = 128;
export const MAX_ENV_VALUE_LEN = 16384;
export const ENV_NAME_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;

export type EnvRow = {
  id: number;
  key: string;
  value: string;
};

export type EnvValidationError =
  | { kind: "nameRequired" }
  | { kind: "invalidName" }
  | { kind: "duplicate"; name: string }
  | { kind: "reserved"; variable: string }
  | { kind: "invalidValue" }
  | { kind: "tooMany"; max: number };

export type ParsedEnvRows = {
  valid: boolean;
  env?: Record<string, string>;
  rowErrors: Record<number, EnvValidationError>;
  listError?: EnvValidationError;
};

let nextRowId = 1;

export function createEmptyEnvRow(): EnvRow {
  return { id: nextRowId++, key: "", value: "" };
}

export function toEnvRows(env?: Record<string, string>): EnvRow[] {
  if (!env) return [];
  return Object.keys(env)
    .sort()
    .map((key) => ({ id: nextRowId++, key, value: env[key] ?? "" }));
}

export function canonicalEnvSignature(env?: Record<string, string>): string {
  if (!env) return "";
  const keys = Object.keys(env).sort();
  if (keys.length === 0) return "";
  return JSON.stringify(keys.map((key) => [key, env[key]]));
}

export function parseEnvRows(
  rows: readonly EnvRow[],
  configEnv?: string,
): ParsedEnvRows {
  const env: Record<string, string> = {};
  const rowErrors: Record<number, EnvValidationError> = {};
  const seen = new Set<string>();
  let count = 0;

  for (const row of rows) {
    const key = row.key.trim();
    if (!key && row.value === "") {
      continue;
    }
    count += 1;
    if (!key) {
      rowErrors[row.id] = { kind: "nameRequired" };
      continue;
    }
    if (key.length > MAX_ENV_NAME_LEN || !ENV_NAME_PATTERN.test(key)) {
      rowErrors[row.id] = { kind: "invalidName" };
      continue;
    }
    if (configEnv && key.toUpperCase() === configEnv.toUpperCase()) {
      rowErrors[row.id] = { kind: "reserved", variable: configEnv };
      continue;
    }
    if (seen.has(key)) {
      rowErrors[row.id] = { kind: "duplicate", name: key };
      continue;
    }
    if (row.value.length > MAX_ENV_VALUE_LEN || /[\0\r\n]/.test(row.value)) {
      rowErrors[row.id] = { kind: "invalidValue" };
      continue;
    }
    seen.add(key);
    env[key] = row.value;
  }

  const listError: EnvValidationError | undefined =
    count > MAX_ENV_VARS ? { kind: "tooMany", max: MAX_ENV_VARS } : undefined;
  const valid = !listError && Object.keys(rowErrors).length === 0;
  return {
    valid,
    env: count > 0 ? env : undefined,
    rowErrors,
    listError,
  };
}

function unquoteEnvValue(raw: string): string {
  const trimmed = raw.trim();
  if (
    trimmed.length >= 2 &&
    ((trimmed.startsWith('"') && trimmed.endsWith('"')) ||
      (trimmed.startsWith("'") && trimmed.endsWith("'")))
  ) {
    return trimmed.slice(1, -1);
  }
  return raw;
}

/**
 * Parses a pasted single- or multi-line KEY=VALUE / `export KEY=VALUE` snippet.
 * Returns null if the clipboard text does not look like environment assignments.
 */
export function parseEnvPaste(
  text: string,
): Array<{ key: string; value: string }> | null {
  if (!text.includes("=")) return null;
  const entries: Array<{ key: string; value: string }> = [];
  for (const rawLine of text.split(/\r?\n/)) {
    const trimmed = rawLine.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const line = trimmed.replace(/^export\s+/, "");
    const eq = line.indexOf("=");
    if (eq <= 0) return null;
    const key = line.slice(0, eq).trim();
    if (!ENV_NAME_PATTERN.test(key) || key.length > MAX_ENV_NAME_LEN) {
      return null;
    }
    const value = unquoteEnvValue(line.slice(eq + 1));
    entries.push({ key, value });
  }
  return entries.length > 0 ? entries : null;
}

export function applyEnvPaste(
  rows: readonly EnvRow[],
  targetId: number,
  pasted: ReadonlyArray<{ key: string; value: string }>,
): EnvRow[] {
  if (pasted.length === 0) return [...rows];
  const next = rows.map((row) => ({ ...row }));
  const targetIndex = next.findIndex((row) => row.id === targetId);
  if (targetIndex < 0) return next;

  let usedTarget = false;
  let insertAt = targetIndex + 1;
  for (const entry of pasted) {
    const existingIndex = next.findIndex(
      (row, index) =>
        (usedTarget || index !== targetIndex) && row.key.trim() === entry.key,
    );
    if (existingIndex >= 0) {
      next[existingIndex] = { ...next[existingIndex], value: entry.value };
      continue;
    }
    if (!usedTarget) {
      next[targetIndex] = {
        ...next[targetIndex],
        key: entry.key,
        value: entry.value,
      };
      usedTarget = true;
      continue;
    }
    next.splice(insertAt, 0, {
      id: nextRowId++,
      key: entry.key,
      value: entry.value,
    });
    insertAt += 1;
  }
  if (
    !usedTarget &&
    !next[targetIndex].key.trim() &&
    next[targetIndex].value === ""
  ) {
    next.splice(targetIndex, 1);
  }
  return next;
}
