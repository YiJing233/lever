import { execFileSync } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, realpathSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";

const desktopDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const outMain = resolve(desktopDir, "out/main");
const outPreload = resolve(desktopDir, "out/preload");
mkdirSync(outMain, { recursive: true });
mkdirSync(outPreload, { recursive: true });

await Promise.all([
  build({
    entryPoints: [resolve(desktopDir, "src/main/index.ts")],
    outfile: resolve(outMain, "index.cjs"),
    bundle: true,
    platform: "node",
    format: "cjs",
    target: "node22",
    sourcemap: true,
    external: ["electron", "electron-updater"],
  }),
  build({
    entryPoints: [resolve(desktopDir, "src/preload/index.ts")],
    outfile: resolve(outPreload, "index.cjs"),
    bundle: true,
    platform: "node",
    format: "cjs",
    target: "node22",
    sourcemap: true,
    external: ["electron"],
  }),
]);

copyFileSync(
  resolve(desktopDir, "src/main/browser-picker.js"),
  resolve(outMain, "browser-picker.js"),
);

function findNodeIncludeDir() {
  const candidates = [
    resolve(dirname(process.execPath), "../include/node"),
    resolve(dirname(realpathSync(process.execPath)), "../include/node"),
  ];
  return candidates.find((dir) => existsSync(resolve(dir, "node_api.h")));
}

if (process.platform === "darwin") {
  const includeDir = findNodeIncludeDir();
  if (!includeDir) {
    throw new Error(
      `Unable to locate node_api.h near ${process.execPath} for tray_appearance_darwin.m`,
    );
  }
  const rawArch = process.env.LEVER_MAC_ARCH || process.arch;
  const arch = rawArch === "x64" ? "x86_64" : rawArch;
  execFileSync(
    "clang",
    [
      "-arch",
      arch,
      "-mmacosx-version-min=12.0",
      "-fobjc-arc",
      "-Wall",
      "-Wextra",
      "-Werror",
      "-O2",
      "-bundle",
      "-undefined",
      "dynamic_lookup",
      "-framework",
      "AppKit",
      "-framework",
      "Foundation",
      "-I",
      includeDir,
      resolve(desktopDir, "src/main/tray_appearance_darwin.m"),
      "-o",
      resolve(outMain, "tray_appearance_darwin.node"),
    ],
    { stdio: "inherit" },
  );
}
