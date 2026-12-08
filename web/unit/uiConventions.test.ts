import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const unitDir = dirname(fileURLToPath(import.meta.url));
const webDir = resolve(unitDir, "..");
const repoRoot = resolve(webDir, "..");
const srcDir = join(webDir, "src");

function walkFiles(dir: string, exts: Set<string>): string[] {
  const out: string[] = [];
  if (!existsSync(dir)) return out;
  for (const entry of readdirSync(dir)) {
    if (entry === "node_modules" || entry === "dist" || entry.startsWith(".git")) {
      continue;
    }
    const full = join(dir, entry);
    const stat = statSync(full);
    if (stat.isDirectory()) {
      out.push(...walkFiles(full, exts));
    } else if ([...exts].some((ext) => full.endsWith(ext))) {
      out.push(full);
    }
  }
  return out.sort();
}

test("UI controls never add focus rings, glow outlines, or focus-visible border-ring utilities", () => {
  const forbiddenClass =
    /\b(?:focus(?:-visible)?:(?:ring(?:-[^\s"'`]+)?|outline-[1-9][^\s"'`]*|border-ring)|outline-ring(?:\/[^\s"'`]+)?)\b/g;
  const violations: string[] = [];

  for (const file of walkFiles(srcDir, new Set([".ts", ".tsx", ".css"]))) {
    const lines = readFileSync(file, "utf8").split("\n");
    for (let i = 0; i < lines.length; i += 1) {
      const matches = lines[i].match(forbiddenClass);
      if (matches) {
        violations.push(
          `${relative(repoRoot, file)}:${i + 1}: ${matches.join(", ")}`,
        );
      }
    }
  }

  assert.deepEqual(
    violations,
    [],
    `Controls must indicate keyboard focus via background/text changes, not rings or outlines:\n${violations.join("\n")}`,
  );
});

test("CSS :focus and :focus-visible rules never declare visible outlines or glow box-shadows", () => {
  const violations: string[] = [];
  const blockRe = /([^{}]*:focus[^{}]*)\{([^}]*)\}/g;
  const propRe = /\b(outline|box-shadow)\s*:\s*([^;]+);/g;
  const allowed = new Set(["none", "0", "none !important", "0 !important"]);

  const styleSources = [
    ...walkFiles(srcDir, new Set([".css"])),
    ...walkFiles(join(repoRoot, "examples", "plugins"), new Set([".css", ".html"])),
    join(repoRoot, "internal", "httpapi", "plugin_view_theme.css"),
  ].filter((p) => existsSync(p));

  for (const file of styleSources) {
    const content = readFileSync(file, "utf8");
    for (const block of content.matchAll(blockRe)) {
      const selector = block[1].trim().replace(/\s+/g, " ");
      const body = block[2];
      for (const prop of body.matchAll(propRe)) {
        const value = prop[2].trim().replace(/\s+/g, " ");
        if (!allowed.has(value)) {
          violations.push(
            `${relative(repoRoot, file)}: ${selector} -> ${prop[1]}: ${value}`,
          );
        }
      }
    }
  }

  assert.deepEqual(
    violations,
    [],
    `CSS focus rules must not add focus rings or outlines:\n${violations.join("\n")}`,
  );
});

test("drag sorting avoids DragOverlay and uses guarded dndSensors with activation constraints", () => {
  const violations: string[] = [];
  const dndCoreImport = /import\s*\{([^}]+)\}\s*from\s*["']@dnd-kit\/core["']/g;
  const sensorCall = /useSensor\(\s*(PointerSensor|MouseSensor)\s*(?:,\s*\{([\s\S]*?)\}\s*)?\)/g;

  for (const file of walkFiles(srcDir, new Set([".ts", ".tsx"]))) {
    const rel = relative(repoRoot, file);
    if (rel === "web/src/lib/dndSensors.ts") continue;
    const content = readFileSync(file, "utf8");

    if (/\bDragOverlay\b/.test(content)) {
      violations.push(`${rel}: DragOverlay is forbidden (move the solid element in place)`);
    }

    for (const m of content.matchAll(dndCoreImport)) {
      const imported = m[1];
      if (/\b(PointerSensor|MouseSensor)\b/.test(imported)) {
        violations.push(
          `${rel}: import PointerSensor/MouseSensor from "@/lib/dndSensors", not "@dnd-kit/core"`,
        );
      }
    }

    for (const m of content.matchAll(sensorCall)) {
      const opts = m[2] ?? "";
      if (!/\bactivationConstraint\b/.test(opts)) {
        violations.push(
          `${rel}: useSensor(${m[1]}) must pass activationConstraint to separate clicks from drags`,
        );
      }
    }
  }

  assert.deepEqual(violations, [], violations.join("\n"));
});

test("primary multi-pane views reuse SecondarySidebar", () => {
  const pages = [
    "web/src/App.tsx",
    "web/src/features/tasks/TasksPage.tsx",
    "web/src/features/automations/AutomationsPage.tsx",
    "web/src/features/plugins/PluginsPage.tsx",
    "web/src/features/skills/SkillsPage.tsx",
    "web/src/features/settings/SettingsPage.tsx",
    "web/src/hub/HubApp.tsx",
  ];

  for (const rel of pages) {
    const content = readFileSync(join(repoRoot, rel), "utf8");
    assert.match(
      content,
      /from\s+["']@\/components\/workbench\/SecondarySidebar["']/,
      `${rel} must import shared SecondarySidebar`,
    );
    assert.match(content, /<SecondarySidebar\b/, `${rel} must render SecondarySidebar`);
  }
});

test("reduced-motion preferences are supported in CSS and Motion hooks", () => {
  const indexCss = readFileSync(join(srcDir, "index.css"), "utf8");
  assert.match(indexCss, /prefers-reduced-motion:\s*reduce/);
  assert.equal(
    existsSync(join(srcDir, "hooks", "usePrefersReducedMotion.ts")),
    true,
    "usePrefersReducedMotion hook must exist",
  );
});

test("relative Markdown links in repo docs and skills resolve to existing files", () => {
  const candidates = [
    join(repoRoot, "README.md"),
    join(repoRoot, "README.zh.md"),
    join(repoRoot, "AGENTS.md"),
    ...walkFiles(join(repoRoot, "docs"), new Set([".md"])),
    ...walkFiles(join(repoRoot, ".agents", "skills"), new Set([".md"])),
  ].filter((p) => existsSync(p));

  const linkRe = /!?\[[^\]]*\]\(([^)]+)\)/g;
  const broken: string[] = [];

  for (const file of candidates) {
    const text = readFileSync(file, "utf8").replace(/```[\s\S]*?```/g, "");
    for (const m of text.matchAll(linkRe)) {
      const raw = m[1].trim().split(/\s+/)[0];
      if (
        !raw ||
        raw.startsWith("#") ||
        /^(?:https?:|mailto:|file:|data:)/i.test(raw)
      ) {
        continue;
      }
      const targetPath = decodeURIComponent(raw.split("#")[0].split("?")[0]);
      if (!targetPath) continue;
      const resolved = resolve(dirname(file), targetPath);
      if (!existsSync(resolved)) {
        broken.push(`${relative(repoRoot, file)} -> ${raw}`);
      }
    }
  }

  assert.deepEqual(
    broken,
    [],
    `Broken relative Markdown links:\n${broken.join("\n")}`,
  );
});
