import assert from "node:assert/strict";
import test from "node:test";
import {
  applyEnvPaste,
  canonicalEnvSignature,
  MAX_ENV_VARS,
  parseEnvPaste,
  parseEnvRows,
  toEnvRows,
  type EnvRow,
} from "../src/features/settings/providerEnv.ts";

test("toEnvRows sorts keys and canonicalEnvSignature is order-independent", () => {
  const rows = toEnvRows({ Z_VAR: "2", A_VAR: "1" });
  assert.deepEqual(
    rows.map(({ key, value }) => ({ key, value })),
    [
      { key: "A_VAR", value: "1" },
      { key: "Z_VAR", value: "2" },
    ],
  );
  assert.equal(
    canonicalEnvSignature({ B: "2", A: "1" }),
    canonicalEnvSignature({ A: "1", B: "2" }),
  );
  assert.equal(canonicalEnvSignature({}), "");
  assert.equal(canonicalEnvSignature(undefined), "");
});

test("parseEnvRows ignores blank rows and validates names, duplicates, reserved vars, and values", () => {
  const rows: EnvRow[] = [
    { id: 1, key: "", value: "" },
    { id: 2, key: "  HTTPS_PROXY ", value: "http://proxy.example:8118" },
    { id: 3, key: "EMPTY_OK", value: "" },
  ];
  const ok = parseEnvRows(rows, "CODEX_HOME");
  assert.equal(ok.valid, true);
  assert.deepEqual(ok.env, {
    HTTPS_PROXY: "http://proxy.example:8118",
    EMPTY_OK: "",
  });

  const onlyBlank = parseEnvRows([{ id: 1, key: "   ", value: "" }]);
  assert.equal(onlyBlank.valid, true);
  assert.equal(onlyBlank.env, undefined);

  const invalid = parseEnvRows(
    [
      { id: 1, key: "", value: "missing-key" },
      { id: 2, key: "1INVALID", value: "x" },
      { id: 3, key: "FOO", value: "1" },
      { id: 4, key: "FOO", value: "2" },
      { id: 5, key: "codex_home", value: "/tmp/codex" },
      { id: 6, key: "MULTILINE", value: "a\nb" },
    ],
    "CODEX_HOME",
  );
  assert.equal(invalid.valid, false);
  assert.deepEqual(invalid.rowErrors[1], { kind: "nameRequired" });
  assert.deepEqual(invalid.rowErrors[2], { kind: "invalidName" });
  assert.equal(invalid.rowErrors[3], undefined);
  assert.deepEqual(invalid.rowErrors[4], { kind: "duplicate", name: "FOO" });
  assert.deepEqual(invalid.rowErrors[5], {
    kind: "reserved",
    variable: "CODEX_HOME",
  });
  assert.deepEqual(invalid.rowErrors[6], { kind: "invalidValue" });

  const tooManyRows: EnvRow[] = Array.from(
    { length: MAX_ENV_VARS + 1 },
    (_, i) => ({
      id: i + 1,
      key: `VAR_${i}`,
      value: "1",
    }),
  );
  const tooMany = parseEnvRows(tooManyRows);
  assert.equal(tooMany.valid, false);
  assert.deepEqual(tooMany.listError, { kind: "tooMany", max: MAX_ENV_VARS });
});

test("parseEnvPaste parses KEY=VALUE and shell export blocks while rejecting plain text", () => {
  assert.equal(parseEnvPaste("HTTPS_PROXY"), null);
  assert.equal(parseEnvPaste("not valid=1"), null);
  assert.equal(parseEnvPaste("HTTP_PROXY=1\ninvalid line"), null);

  assert.deepEqual(
    parseEnvPaste(`
      # Company proxy
      export HTTP_PROXY='http://proxy.example:8118'
      export HTTPS_PROXY="http://proxy.example:8118"
      NO_PROXY=localhost,127.0.0.1,::1
      TOKEN=abc=def==
    `),
    [
      { key: "HTTP_PROXY", value: "http://proxy.example:8118" },
      { key: "HTTPS_PROXY", value: "http://proxy.example:8118" },
      { key: "NO_PROXY", value: "localhost,127.0.0.1,::1" },
      { key: "TOKEN", value: "abc=def==" },
    ],
  );
});

test("applyEnvPaste updates existing keys in place and avoids duplicates", () => {
  const initial: EnvRow[] = [
    { id: 10, key: "HTTP_PROXY", value: "http://old.example:8080" },
    { id: 11, key: "", value: "" },
  ];
  const merged = applyEnvPaste(initial, 11, [
    { key: "HTTP_PROXY", value: "http://new.example:8118" },
    { key: "HTTPS_PROXY", value: "http://new.example:8118" },
    { key: "NO_PROXY", value: "localhost,127.0.0.1" },
  ]);
  assert.deepEqual(
    merged.map(({ key, value }) => ({ key, value })),
    [
      { key: "HTTP_PROXY", value: "http://new.example:8118" },
      { key: "HTTPS_PROXY", value: "http://new.example:8118" },
      { key: "NO_PROXY", value: "localhost,127.0.0.1" },
    ],
  );

  // Pasting only an already-existing key into an empty row updates it and drops the empty row.
  const singleUpdate = applyEnvPaste(initial, 11, [
    { key: "HTTP_PROXY", value: "http://only.example:8118" },
  ]);
  assert.deepEqual(
    singleUpdate.map(({ key, value }) => ({ key, value })),
    [{ key: "HTTP_PROXY", value: "http://only.example:8118" }],
  );

  // Duplicate keys within the pasted snippet itself keep the last value.
  const selfDup = applyEnvPaste([{ id: 1, key: "", value: "" }], 1, [
    { key: "FOO", value: "1" },
    { key: "FOO", value: "2" },
  ]);
  assert.deepEqual(
    selfDup.map(({ key, value }) => ({ key, value })),
    [{ key: "FOO", value: "2" }],
  );
});
