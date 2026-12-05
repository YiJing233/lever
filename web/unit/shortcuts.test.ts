import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { test } from "node:test";
import {
  availableShortcutsForEnv,
  effectiveWhenExpression,
  findShortcutConflictsForEnv,
  resolveBindingForEnv,
  resolveMatchingCommandForEnv,
  shortcutCatalog,
  webMayInterceptShortcut,
  type ShortcutEnv,
} from "../src/features/settings/shortcutCatalog.ts";
import {
  areWhenExpressionsDisjoint,
  evalWhen,
  isPlainCtrlShortcut,
  whenSpecificity,
  type ShortcutContext,
} from "../src/features/settings/shortcutWhen.ts";

const macDesktop: ShortcutEnv = { isDesktop: true, isMac: true };
const macWeb: ShortcutEnv = { isDesktop: false, isMac: true };
const winDesktop: ShortcutEnv = { isDesktop: true, isMac: false };
const winWeb: ShortcutEnv = { isDesktop: false, isMac: false };

function baseCtx(
  env: ShortcutEnv,
  patch: Partial<ShortcutContext> = {},
): ShortcutContext {
  return {
    terminalFocus: false,
    composerFocus: false,
    editorFocus: false,
    editableFocus: false,
    browserFocus: false,
    onAgentsPage: true,
    hasWorkspace: true,
    sidePaneOpen: true,
    terminalOpen: true,
    canOpenDiff: true,
    hasActiveComposer: true,
    composerEmpty: true,
    turnRunning: false,
    canPickDirectory: false,
    comparisonMode: false,
    isDesktop: env.isDesktop,
    isWeb: !env.isDesktop,
    isMac: env.isMac,
    ...patch,
  };
}

test("evalWhen evaluates boolean operators, precedence, parentheses, unknown keys, and invalid syntax", () => {
  assert.equal(evalWhen("true", {}), true);
  assert.equal(evalWhen("false", {}), false);
  assert.equal(evalWhen("unknownKey", {}), false);
  assert.equal(evalWhen("!unknownKey", {}), true);
  assert.equal(
    evalWhen("hasWorkspace && (isMac || !terminalFocus)", {
      hasWorkspace: true,
      isMac: false,
      terminalFocus: true,
    }),
    false,
  );
  assert.equal(
    evalWhen("hasWorkspace && (isMac || !terminalFocus)", {
      hasWorkspace: true,
      isMac: true,
      terminalFocus: true,
    }),
    true,
  );
  // Operator precedence: && binds tighter than ||
  assert.equal(
    evalWhen("isMac || hasWorkspace && terminalFocus", {
      isMac: true,
      hasWorkspace: false,
      terminalFocus: false,
    }),
    true,
  );
  // Malformed expressions safely evaluate to false
  assert.equal(evalWhen("", {}), false);
  assert.equal(evalWhen("hasWorkspace &&", { hasWorkspace: true }), false);
  assert.equal(evalWhen("(hasWorkspace", { hasWorkspace: true }), false);
  assert.equal(evalWhen("hasWorkspace @ isMac", { hasWorkspace: true }), false);
});

test("areWhenExpressionsDisjoint proves terminal, focus, and platform exclusivity", () => {
  assert.equal(
    areWhenExpressionsDisjoint(
      "terminalFocus",
      "hasWorkspace && canOpenDiff && !terminalFocus",
      { isMac: true, isDesktop: true, isWeb: false },
    ),
    true,
  );
  assert.equal(
    areWhenExpressionsDisjoint("terminalFocus", "composerFocus"),
    true,
  );
  // Domain invariant: composerFocus implies editableFocus
  assert.equal(
    areWhenExpressionsDisjoint("composerFocus", "!editableFocus"),
    true,
  );
  // Platform-sensitive exclusivity
  assert.equal(
    areWhenExpressionsDisjoint(
      "terminalFocus",
      "hasWorkspace && (isMac || !terminalFocus)",
      { isMac: true },
    ),
    false,
  );
  assert.equal(
    areWhenExpressionsDisjoint(
      "terminalFocus",
      "hasWorkspace && (isMac || !terminalFocus)",
      { isMac: false },
    ),
    true,
  );
  assert.equal(areWhenExpressionsDisjoint("true", "terminalFocus"), false);
});

test("whenSpecificity ranks positive focus scopes ahead of general conditions", () => {
  assert.ok(
    whenSpecificity("terminalFocus") >
      whenSpecificity("hasWorkspace && canOpenDiff && !terminalFocus"),
  );
  assert.equal(whenSpecificity("true"), 0);
});

test("isPlainCtrlShortcut flags POSIX TTY/tmux control sequences without blocking function or shifted keys", () => {
  for (const key of ["ctrl+b", "ctrl+c", "ctrl+d", "ctrl+j", "ctrl+\\"]) {
    assert.equal(isPlainCtrlShortcut(key), true, `expected plain ctrl: ${key}`);
  }
  for (const key of [
    "ctrl+f4",
    "ctrl+pageup",
    "ctrl+shift+p",
    "ctrl+shift+d",
    "meta+b",
    "alt+ctrl+b",
  ]) {
    assert.equal(
      isPlainCtrlShortcut(key),
      false,
      `expected non-plain ctrl: ${key}`,
    );
  }
});

test("default shortcut catalog has zero blocking conflicts across macOS/Win Desktop and Web", () => {
  for (const env of [macDesktop, macWeb, winDesktop, winWeb]) {
    for (const command of availableShortcutsForEnv(env)) {
      const key = resolveBindingForEnv({}, command, env);
      if (!key) continue;
      const { blocking } = findShortcutConflictsForEnv(
        command,
        key,
        effectiveWhenExpression(command),
        {},
        {},
        env,
      );
      assert.deepEqual(
        blocking,
        [],
        `Unexpected blocking conflict for ${command} (${key}) on ${JSON.stringify(env)}: ${blocking.join(",")}`,
      );
    }
  }
  // On macOS, openDiff and terminalSplitDown cleanly share shift+meta+d as disjoint bindings.
  const diffCheck = findShortcutConflictsForEnv(
    "terminalSplitDown",
    "shift+meta+d",
    effectiveWhenExpression("terminalSplitDown"),
    {},
    {},
    macDesktop,
  );
  assert.deepEqual(diffCheck.blocking, []);
  assert.deepEqual(diffCheck.disjoint, ["openDiff"]);
});

test("overrides preserve legacy strings, allow null unassign, and shadow overlapping defaults only", () => {
  // Explicit null unassigns default without blocking others.
  assert.equal(
    resolveBindingForEnv({ openDiff: null }, "openDiff", macDesktop),
    undefined,
  );
  // Custom binding shadows overlapping default, while disjoint default stays active.
  assert.equal(
    resolveBindingForEnv(
      { openFiles: "shift+meta+d" },
      "openDiff",
      macDesktop,
      { openFiles: "notTerminal" },
    ),
    undefined,
  );
  assert.equal(
    resolveBindingForEnv(
      { openFiles: "shift+meta+d" },
      "terminalSplitDown",
      macDesktop,
      { openFiles: "notTerminal" },
    ),
    "shift+meta+d",
  );
});

test("resolveMatchingCommandForEnv protects terminal control keys and routes disjoint contexts", () => {
  // Win/Linux inside terminal: plain Ctrl+<key> never hijacks tmux/TTY.
  const winTerm = baseCtx(winDesktop, { terminalFocus: true });
  for (const key of ["ctrl+b", "ctrl+c", "ctrl+d", "ctrl+j", "ctrl+\\"]) {
    assert.equal(
      resolveMatchingCommandForEnv(key, {}, {}, winTerm, winDesktop),
      undefined,
      `expected ${key} to pass through in Win/Linux terminal`,
    );
  }
  // Explicit user override with terminalOnly opts in intentionally.
  assert.equal(
    resolveMatchingCommandForEnv(
      "ctrl+d",
      { terminalSplitRight: "ctrl+d" },
      { terminalSplitRight: "terminalOnly" },
      winTerm,
      winDesktop,
    ),
    "terminalSplitRight",
  );

  // macOS: shift+meta+d routes by terminalFocus; ctrl+b is never intercepted; meta+b still toggles sidebar.
  assert.equal(
    resolveMatchingCommandForEnv(
      "shift+meta+d",
      {},
      {},
      baseCtx(macDesktop, { terminalFocus: true }),
      macDesktop,
    ),
    "terminalSplitDown",
  );
  assert.equal(
    resolveMatchingCommandForEnv(
      "shift+meta+d",
      {},
      {},
      baseCtx(macDesktop, { terminalFocus: false, canOpenDiff: true }),
      macDesktop,
    ),
    "openDiff",
  );
  assert.equal(
    resolveMatchingCommandForEnv(
      "ctrl+b",
      {},
      {},
      baseCtx(macDesktop, { terminalFocus: true }),
      macDesktop,
    ),
    undefined,
  );
  assert.equal(
    resolveMatchingCommandForEnv(
      "meta+b",
      {},
      {},
      baseCtx(macDesktop, { terminalFocus: true }),
      macDesktop,
    ),
    "toggleSidebar",
  );
  // Inside editable input, meta+b is skipped.
  assert.equal(
    resolveMatchingCommandForEnv(
      "meta+b",
      {},
      {},
      baseCtx(macDesktop, { composerFocus: true, editableFocus: true }),
      macDesktop,
    ),
    undefined,
  );
  // Composer shortcuts respect comparisonMode and turnRunning.
  assert.equal(
    resolveMatchingCommandForEnv(
      "shift+meta+m",
      {},
      {},
      baseCtx(macDesktop, { comparisonMode: true }),
      macDesktop,
    ),
    undefined,
  );
  assert.equal(
    resolveMatchingCommandForEnv(
      "alt+s",
      { stopRun: "alt+s" },
      {},
      baseCtx(macDesktop, { turnRunning: false }),
      macDesktop,
    ),
    undefined,
  );
  assert.equal(
    resolveMatchingCommandForEnv(
      "alt+s",
      { stopRun: "alt+s" },
      {},
      baseCtx(macDesktop, { turnRunning: true }),
      macDesktop,
    ),
    "stopRun",
  );
  // Web intercept hints only fire on web.
  assert.equal(webMayInterceptShortcut("shift+meta+m", macWeb), true);
  assert.equal(webMayInterceptShortcut("shift+meta+m", macDesktop), false);
});

test("every catalog command has zh-CN and en-US i18n labels", () => {
  const i18nDir = path.resolve(import.meta.dirname, "../src/i18n");
  const zh = fs.readFileSync(path.join(i18nDir, "zh-CN.ts"), "utf8");
  const en = fs.readFileSync(path.join(i18nDir, "en-US.ts"), "utf8");
  for (const spec of shortcutCatalog) {
    const key = `"settings.shortcut.${spec.id}":`;
    assert.ok(zh.includes(key), `Missing zh-CN key ${key}`);
    assert.ok(en.includes(key), `Missing en-US key ${key}`);
    if ("descriptionKey" in spec && spec.descriptionKey) {
      const desc = `"${spec.descriptionKey}":`;
      assert.ok(zh.includes(desc), `Missing zh-CN description key ${desc}`);
      assert.ok(en.includes(desc), `Missing en-US description key ${desc}`);
    }
  }
});
