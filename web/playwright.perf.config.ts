import { defineConfig, devices } from "@playwright/test";
import base from "./playwright.config";

// Performance benchmark: same fixture server as e2e, run only via `pnpm test:perf`.
// Includes Chromium (Chrome/Electron engine) and WebKit (macOS WKWebView engine).
export default defineConfig({
  ...base,
  testDir: "./tests/perf",
  testIgnore: undefined,
  timeout: 240_000,
  outputDir: "./test-results-perf/artifacts",
  // Tracing and screenshots add main-thread work that would skew the numbers.
  use: { ...base.use, trace: "off", screenshot: "off" },
  projects: [
    {
      name: "chromium",
      use: {
        ...devices["Desktop Chrome"],
        locale: "zh-CN",
        viewport: { width: 1360, height: 900 },
      },
    },
    {
      name: "webkit",
      use: {
        ...devices["Desktop Safari"],
        locale: "zh-CN",
        viewport: { width: 1360, height: 900 },
      },
    },
  ],
});
