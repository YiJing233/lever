import { spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { expect, test } from "@playwright/test";
import type { Agent, Catalog } from "../src/api/types.gen";

function context() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as {
    url: string;
    bin: string;
    scope: string;
  };
}

async function startFreshServer(bin: string, withRuntimes = true) {
  const temp = mkdtempSync(join(tmpdir(), "lever-first-launch-"));
  const dataDir = join(temp, "data");
  const homeDir = join(temp, "home");
  mkdirSync(homeDir, { recursive: true });
  const ext = process.platform === "win32" ? ".exe" : "";
  const runtimeBin = withRuntimes ? bin : join(temp, "missing");
  const child = spawn(
    join(bin, `lever${ext}`),
    ["--data-dir", dataDir, "--listen", "127.0.0.1:0"],
    {
      env: {
        ...process.env,
        HOME: homeDir,
        USERPROFILE: homeDir,
        CODEX_HOME: join(homeDir, ".codex"),
        CLAUDE_CONFIG_DIR: join(homeDir, ".claude"),
        PATH: withRuntimes ? `${bin}${delimiter}${process.env.PATH}` : runtimeBin,
        LEVER_CODEX_PATH: join(runtimeBin, `codex${ext}`),
        LEVER_CLAUDE_PATH: join(runtimeBin, `claude${ext}`),
        LEVER_ANTIGRAVITY_PATH: join(runtimeBin, `agy${ext}`),
        LEVER_PI_PATH: join(runtimeBin, `pi${ext}`),
        LEVER_DSH_PATH: join(runtimeBin, `dsh${ext}`),
      },
      stdio: ["ignore", "pipe", "pipe"],
    },
  );
  const url = await new Promise<string>((resolveUrl, reject) => {
    let stdout = "";
    let stderr = "";
    const timer = setTimeout(() => {
      reject(new Error(`Fresh lever server timed out: ${stderr}`));
    }, 30_000);
    child.stdout.on("data", (chunk) => {
      stdout += chunk.toString();
      const match = stdout.match(/Lever: (http[^\s]+)/);
      if (match) {
        clearTimeout(timer);
        resolveUrl(match[1]);
      }
    });
    child.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
    });
    child.once("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`Fresh lever server exited early (${code}): ${stderr}`));
    });
  });
  return {
    url,
    close: async () => {
      child.kill("SIGTERM");
      await new Promise<void>((resolveClose) => {
        const timer = setTimeout(() => {
          child.kill("SIGKILL");
          resolveClose();
        }, 5_000);
        child.once("exit", () => {
          clearTimeout(timer);
          resolveClose();
        });
      });
      rmSync(temp, { recursive: true, force: true });
    },
  };
}

test("onboarding explains when no runtime is installed", async ({ page }) => {
  const { bin } = context();
  const fresh = await startFreshServer(bin, false);
  try {
    await page.goto(fresh.url);
    const provider = page.getByRole("dialog", { name: "连接你的 AI" });
    await expect(provider.getByText("还没有可用连接。打开运行时设置，发现本机程序或添加连接。")).toBeVisible();
    await provider.getByRole("button", { name: "继续", exact: true }).click();
    await expect(page.getByText("连接运行环境后创建智能体，才能设置目录。")).toBeVisible();
  } finally {
    await fresh.close();
  }
});

test("onboarding changes the working directory and prepares an editable example without sending it", async ({ page }) => {
  test.setTimeout(90_000);
  const { bin, scope } = context();
  const fresh = await startFreshServer(bin);
  try {
    await page.goto(fresh.url);
    const provider = page.getByRole("dialog", { name: "连接你的 AI" });
    await expect(provider.getByText("Codex", { exact: true })).toBeVisible();
    await page.screenshot({ path: test.info().outputPath("provider.png") });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.screenshot({ path: test.info().outputPath("provider-mobile.png") });
    await page.setViewportSize({ width: 1360, height: 900 });
    await provider.getByRole("button", { name: "继续", exact: true }).click();
    const directory = page.getByRole("dialog", { name: "选择工作目录" });
    await expect(directory).toBeVisible();
    await page.screenshot({ path: test.info().outputPath("directory.png") });
    await directory.getByRole("button", { name: "在智能体配置中修改" }).click();
    const input = page.getByRole("textbox", { name: "工作范围目录" });
    await input.fill(scope);
    await input.press("Tab");
    await expect(page.getByRole("radio", { name: `设为默认目录 ${scope}` })).toBeVisible();
    await page.getByRole("button", { name: "返回新手引导" }).click();
    await expect(directory.getByText(scope, { exact: true })).toBeVisible();
    await directory.getByRole("button", { name: "继续" }).click();
    await page.getByRole("dialog", { name: "选择默认权限模式" }).getByRole("button", { name: "继续" }).click();
    const task = page.getByRole("dialog", { name: "试试第一个任务" });
    await page.screenshot({ path: test.info().outputPath("task.png") });
    await task.getByRole("button", { name: "使用示例" }).click();
    await expect(task).toBeHidden();
    await expect(page.locator('[contenteditable="true"]:visible').first()).toContainText("请介绍一下你能帮我做什么，不要修改文件。");
    await page.locator('[contenteditable="true"]:visible').first().fill("请保留这份草稿");
    await page.getByRole("button", { name: "设置", exact: true }).click();
    await page.getByRole("button", { name: "打开引导" }).click();
    await provider.getByRole("button", { name: "继续", exact: true }).click();
    await directory.getByRole("button", { name: "继续" }).click();
    await page.getByRole("dialog", { name: "选择默认权限模式" }).getByRole("button", { name: "继续" }).click();
    await task.getByRole("button", { name: "使用示例" }).click();
    await expect(page.locator('[contenteditable="true"]:visible').first()).toContainText("请保留这份草稿");
    await page.reload();
    await expect(provider).toHaveCount(0);
    const progress = page.getByRole("complementary", { name: "第一个任务" });
    await expect(progress.getByText("检查或修改输入框中的内容，准备好后点击发送。")).toBeVisible();
    await page.screenshot({ path: test.info().outputPath("guide-before-send.png") });
    await page.getByRole("button", { name: "发送", exact: true }).click();
    await expect(progress.getByText("任务已完成，打开任务查看结果并继续对话。")).toBeVisible({ timeout: 15000 });
    await page.screenshot({ path: test.info().outputPath("guide-completed.png") });
    await progress.getByRole("button", { name: "打开任务" }).click();
    await expect(progress).toBeHidden();
    await expect(page.getByText("已完成。", { exact: true }).first()).toBeVisible();
  } finally {
    await fresh.close();
  }
});

test("first task guidance distinguishes approval from failure", async ({ page }) => {
  const { bin } = context();
  const fresh = await startFreshServer(bin);
  let mockedStatus = "waiting_user";
  try {
    await page.route(/\/api\/runs\/[^/?]+$/, async (route) => {
      const response = await route.fetch();
      if (!response.ok()) return route.fulfill({ response });
      const run = await response.json();
      return route.fulfill({ response, json: { ...run, status: mockedStatus } });
    });
    await page.goto(fresh.url);
    await page.getByRole("dialog", { name: "连接你的 AI" }).getByRole("button", { name: "继续", exact: true }).click();
    await page.getByRole("dialog", { name: "选择工作目录" }).getByRole("button", { name: "继续" }).click();
    await page.getByRole("dialog", { name: "选择默认权限模式" }).getByRole("button", { name: "继续" }).click();
    await page.getByRole("dialog", { name: "试试第一个任务" }).getByRole("button", { name: "使用示例" }).click();
    const progress = page.getByRole("complementary", { name: "第一个任务" });
    await page.getByRole("button", { name: "发送", exact: true }).click();
    await expect(progress.getByText("任务需要你的确认，请打开任务处理。")).toBeVisible();
    mockedStatus = "failed";
    await expect(progress.getByText("任务未完成，请打开任务查看原因并重试。")).toBeVisible({ timeout: 10000 });
    await progress.getByRole("button", { name: "打开任务" }).click();
    await expect(progress).toBeHidden();
  } finally {
    await fresh.close();
  }
});

test("onboarding can be skipped with its default made explicit", async ({ page }) => {
  const { bin } = context();
  const fresh = await startFreshServer(bin);
  try {
    await page.goto(fresh.url);
    const provider = page.getByRole("dialog", { name: "连接你的 AI" });
    await provider.getByRole("button", { name: "跳过引导并使用自动权限" }).click();
    await expect(provider).toBeHidden();
    await page.reload();
    await expect(provider).toHaveCount(0);
  } finally {
    await fresh.close();
  }
});

test("first launch offers Auto vs YOLO, applies across runtimes, and can be adjusted in Settings", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const { bin } = context();
  const fresh = await startFreshServer(bin);
  try {
    await page.goto(fresh.url);
    const providerDialog = page.getByRole("dialog", { name: "连接你的 AI" });
    await expect(providerDialog).toBeVisible();
    await expect(
      providerDialog.getByText("Codex", { exact: true }),
    ).toBeVisible();
    await providerDialog.getByRole("button", { name: "管理连接" }).click();
    await expect(providerDialog).toBeHidden();
    await page.getByRole("button", { name: "返回新手引导" }).click();
    await expect(providerDialog).toBeVisible();
    await providerDialog
      .getByRole("button", { name: "继续", exact: true })
      .click();
    const scopeDialog = page.getByRole("dialog", { name: "选择工作目录" });
    await expect(scopeDialog).toBeVisible();
    await expect(scopeDialog.getByText("当前默认目录")).toBeVisible();
    await scopeDialog.getByRole("button", { name: "继续" }).click();
    const setupDialog = page.getByRole("dialog", { name: "选择默认权限模式" });
    await expect(setupDialog).toBeVisible();

    const radioGroup = setupDialog.getByRole("radiogroup", {
      name: "选择默认权限模式",
    });
    await expect(radioGroup.getByRole("radio", { name: /Auto/ })).toBeChecked();

    await page.waitForTimeout(200);
    await page.screenshot({
      path: "../output/e2e/permission-setup-light.png",
    });
    await page.emulateMedia({ colorScheme: "dark" });
    await expect(page.locator("html")).toHaveClass(/\bdark\b/);
    await page.waitForTimeout(250);
    await page.screenshot({
      path: "../output/e2e/permission-setup-dark.png",
    });
    await page.emulateMedia({ colorScheme: "light" });
    await expect(page.locator("html")).not.toHaveClass(/\bdark\b/);
    await page.waitForTimeout(200);

    // Choose YOLO on first launch.
    await radioGroup.getByRole("radio", { name: /YOLO/ }).click();
    await expect(radioGroup.getByRole("radio", { name: /YOLO/ })).toBeChecked();
    await setupDialog.getByRole("button", { name: "继续" }).click();
    const taskDialog = page.getByRole("dialog", { name: "试试第一个任务" });
    await expect(taskDialog).toBeVisible();
    const saveSetup = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/settings/permissions") &&
        res.request().method() === "PUT",
    );
    await taskDialog.getByRole("button", { name: "自己输入" }).click();
    expect((await saveSetup).ok()).toBeTruthy();
    await expect(setupDialog).toBeHidden();

    // Starter Agent ("Lever") immediately reflects YOLO full access, and reload does not re-prompt.
    const composer = page.locator(".chat-composer-wrap:visible");
    await expect(
      composer.getByRole("button", { name: /^权限 · 完全访问/ }),
    ).toBeVisible();
    await page.reload();
    await expect(setupDialog).toHaveCount(0);
    await expect(
      composer.getByRole("button", { name: /^权限 · 完全访问/ }),
    ).toBeVisible();

    // Switching runtimes in Composer adopts each runtime's YOLO equivalent.
    const modelTrigger = composer.getByRole("button", {
      name: "选择模型和运行时",
    });
    const picker = page.getByRole("dialog", { name: "选择模型和运行时" });
    const rail = picker.getByRole("radiogroup", {
      name: "运行时",
      exact: true,
    });

    await modelTrigger.click();
    await rail.getByRole("radio", { name: "Antigravity", exact: true }).click();
    await expect(
      composer.getByRole("button", { name: /^权限 · 极速/ }),
    ).toBeVisible();

    await rail.getByRole("radio", { name: "Claude Code", exact: true }).click();
    await expect(
      composer.getByRole("button", { name: /^权限 · 完全访问/ }),
    ).toBeVisible();

    await rail.getByRole("radio", { name: "Pi", exact: true }).click();
    await expect(
      composer.getByRole("button", { name: /^权限 · 完全访问/ }),
    ).toBeVisible();
    await page.keyboard.press("Escape");

    // Settings -> General shows YOLO and lets the user switch to Auto.
    await page.getByRole("button", { name: "设置", exact: true }).click();
    const settingsPerm = page.getByRole("radiogroup", {
      name: "默认权限模式",
    });
    await expect(
      settingsPerm.getByRole("radio", { name: "YOLO", exact: true }),
    ).toBeChecked();
    await page.getByRole("button", { name: "打开引导" }).click();
    await providerDialog.getByRole("button", { name: "继续", exact: true }).click();
    await scopeDialog.getByRole("button", { name: "继续" }).click();
    await expect(radioGroup.getByRole("radio", { name: /YOLO/ })).toBeChecked();
    await setupDialog.getByRole("button", { name: "上一步" }).click();
    await scopeDialog.getByRole("button", { name: "上一步" }).click();
    await providerDialog.getByRole("button", { name: "关闭引导" }).click();
    await expect(settingsPerm.getByRole("radio", { name: "YOLO", exact: true })).toBeChecked();
    await settingsPerm.scrollIntoViewIfNeeded();
    await page.screenshot({
      path: "../output/e2e/settings-permissions.png",
    });
    await page.emulateMedia({ colorScheme: "dark" });
    await expect(page.locator("html")).toHaveClass(/\bdark\b/);
    await page.waitForTimeout(250);
    await page.screenshot({
      path: "../output/e2e/settings-permissions-dark.png",
    });
    await page.emulateMedia({ colorScheme: "light" });
    await expect(page.locator("html")).not.toHaveClass(/\bdark\b/);

    const saveAuto = page.waitForResponse(
      (res) =>
        res.url().endsWith("/api/settings/permissions") &&
        res.request().method() === "PUT",
    );
    await settingsPerm
      .getByRole("radio", { name: "Auto", exact: true })
      .click();
    expect((await saveAuto).ok()).toBeTruthy();
    await expect(
      settingsPerm.getByRole("radio", { name: "Auto", exact: true }),
    ).toBeChecked();

    // After switching to Auto, Composer reflects Auto equivalents across runtimes.
    await page.getByRole("button", { name: "智能体", exact: true }).click();
    await expect(
      composer.getByRole("button", { name: /^权限 · 自动接受编辑/ }),
    ).toBeVisible();

    await modelTrigger.click();
    await rail.getByRole("radio", { name: "Codex", exact: true }).click();
    await expect(
      composer.getByRole("button", { name: /^权限 · 代我审批/ }),
    ).toBeVisible();

    await rail.getByRole("radio", { name: "Claude Code", exact: true }).click();
    await expect(
      composer.getByRole("button", { name: /^权限 · 自动/ }),
    ).toBeVisible();

    await rail.getByRole("radio", { name: "Antigravity", exact: true }).click();
    await expect(
      composer.getByRole("button", { name: /^权限 · 自动/ }),
    ).toBeVisible();
  } finally {
    await fresh.close();
  }
});

test("model switching maps effort by user habit (Carbon high / Neon xhigh -> GPT max, ultra separate)", async ({
  page,
}) => {
  test.setTimeout(60_000);
  const { url, scope } = context();

  const agyCatalog: Catalog = {
    provider: "antigravity",
    defaultPermission: "auto",
    permissions: [
      { id: "request-review", name: "", mode: "request_review" },
      { id: "default", name: "", mode: "ask" },
      { id: "auto", name: "", mode: "auto" },
      { id: "turbo", name: "", mode: "full_access" },
    ],
    capabilities: {
      steering: false,
      images: true,
      files: true,
      multiRoot: true,
      mcp: true,
      skills: true,
      resume: true,
    },
    models: [
      {
        id: "gemini-carbon",
        name: "Gemini Carbon",
        default: true,
        efforts: ["low", "medium", "high"],
        defaultEffort: "medium",
        fast: false,
      },
      {
        id: "gemini-neon",
        name: "Gemini Neon",
        default: false,
        efforts: ["low", "medium", "high", "xhigh"],
        defaultEffort: "medium",
        fast: false,
      },
    ],
  };

  const codexCatalog: Catalog = {
    provider: "codex",
    defaultPermission: "auto_review",
    permissions: [
      { id: "ask", name: "", mode: "ask" },
      { id: "auto_review", name: "", mode: "auto" },
      { id: "full_access", name: "", mode: "full_access" },
    ],
    capabilities: {
      steering: true,
      images: true,
      files: true,
      multiRoot: true,
      mcp: true,
      skills: true,
      resume: true,
    },
    models: [
      {
        id: "gpt-6",
        name: "GPT-6",
        default: true,
        efforts: ["low", "medium", "high", "xhigh", "max", "ultra"],
        defaultEffort: "medium",
        fast: true,
      },
      {
        id: "gpt-6-pro",
        name: "GPT-6 Pro",
        default: false,
        efforts: ["low", "medium", "high", "xhigh", "max", "ultra"],
        defaultEffort: "medium",
        fast: true,
      },
    ],
  };

  await page.route("**/api/providers/antigravity/models*", (route) =>
    route.fulfill({ json: agyCatalog }),
  );
  await page.route("**/api/providers/codex/models*", (route) =>
    route.fulfill({ json: codexCatalog }),
  );

  await page.goto(url);
  await page.waitForURL((address) => !address.hash);

  const created = await page.request.post("/api/agents", {
    data: {
      name: "Effort Habit Agent",
      profile: {
        provider: "antigravity",
        model: "gemini-carbon",
        permission: "auto",
        instructions: "",
        roots: [{ id: "root", path: scope }],
        primaryRootId: "root",
        skills: [],
        delegations: [],
      },
    },
  });
  expect(created.ok()).toBeTruthy();
  const agent = (await created.json()) as Agent;

  await page.reload();
  await page.getByRole("button", { name: agent.name, exact: true }).click();

  const composer = page.locator(".chat-composer-wrap:visible");
  const trigger = composer.getByRole("button", { name: "选择模型和运行时" });
  const picker = page.getByRole("dialog", { name: "选择模型和运行时" });
  const efforts = picker.getByRole("radiogroup", { name: "推理强度" });
  const rail = picker.getByRole("radiogroup", { name: "运行时", exact: true });

  // 1. Start on Carbon -> choose Carbon's top effort (high).
  await trigger.click();
  await efforts.getByRole("radio", { name: "高", exact: true }).click();
  await expect(trigger).toContainText("Carbon高");
  await expect(trigger).toHaveAttribute("title", "Antigravity · Gemini Carbon");

  // 2. Same provider: Carbon (high, top) -> Neon (top=xhigh) => xhigh!
  await trigger.click();
  await picker
    .getByRole("button", { name: "Gemini Neon", exact: true })
    .click();
  await expect(
    efforts.getByRole("radio", { name: "更高", exact: true }),
  ).toBeChecked();
  await expect(trigger).toContainText("Neon更高");
  await expect(trigger).toHaveAttribute("title", "Antigravity · Gemini Neon");

  // 3. Same provider: Neon (xhigh, top) -> Carbon (top=high) => high!
  await picker
    .getByRole("button", { name: "Gemini Carbon", exact: true })
    .click();
  await expect(
    efforts.getByRole("radio", { name: "高", exact: true }),
  ).toBeChecked();
  await expect(trigger).toContainText("Carbon高");

  // 4. Cross-provider: Carbon (high, top) -> Codex GPT-6 (max + ultra) => max (NOT high, NOT ultra)!
  await rail.getByRole("radio", { name: "Codex", exact: true }).click();
  await expect(
    efforts.getByRole("radio", { name: "最大", exact: true }),
  ).toBeChecked();
  await expect(trigger).toContainText("6最大");
  await expect(trigger).toHaveAttribute("title", "Codex · GPT-6");

  // 5. Explicit ultra stays ultra on another model with ultra, and steps down to xhigh on Neon.
  await efforts.getByRole("radio", { name: "极高", exact: true }).click();
  await expect(trigger).toContainText("6极高");
  await trigger.click();
  await picker.getByRole("button", { name: "GPT-6 Pro", exact: true }).click();
  await expect(
    efforts.getByRole("radio", { name: "极高", exact: true }),
  ).toBeChecked();

  // Switch back to Antigravity Neon via Favorites -> ultra steps down to Neon's ceiling (xhigh).
  await page.evaluate(() => {
    localStorage.setItem("lever:starred-models:antigravity", '["gemini-neon"]');
  });
  await page.keyboard.press("Escape");
  await trigger.click();
  await rail.getByRole("radio", { name: "收藏", exact: true }).click();
  await picker
    .getByRole("button", { name: "Gemini Neon · Antigravity", exact: true })
    .click();
  await expect(
    efforts.getByRole("radio", { name: "更高", exact: true }),
  ).toBeChecked();
  await expect(trigger).toContainText("Neon更高");
});

test("model picker adapts speed controls per provider, model, and subscription", async ({
  page,
}) => {
  const { url, scope } = context();

  const codexCatalog: Catalog = {
    provider: "codex",
    defaultPermission: "auto_review",
    permissions: [
      { id: "ask", name: "", mode: "ask" },
      { id: "auto_review", name: "", mode: "auto" },
      { id: "full_access", name: "", mode: "full_access" },
    ],
    capabilities: {
      steering: true,
      images: true,
      files: true,
      multiRoot: true,
      mcp: true,
      skills: true,
      resume: true,
    },
    models: [
      {
        id: "gpt-6.2-sol",
        name: "GPT-6.2 Sol",
        default: true,
        efforts: ["low", "medium", "high", "xhigh"],
        defaultEffort: "high",
        fast: true,
        speeds: ["fast", "ultrafast"],
      },
      {
        id: "gpt-6-astra",
        name: "GPT-6 Astra",
        default: false,
        efforts: ["low", "medium", "high"],
        defaultEffort: "medium",
        fast: true,
        speeds: ["fast"],
      },
      {
        id: "gpt-standard",
        name: "GPT Standard",
        default: false,
        efforts: ["low", "medium"],
        defaultEffort: "low",
        fast: false,
      },
    ],
  };

  let claudeHasFastSubscription = true;
  const makeClaudeCatalog = (): Catalog => ({
    provider: "claude",
    defaultPermission: "auto",
    fastUnavailable: claudeHasFastSubscription ? undefined : "subscription",
    permissions: [
      { id: "ask", name: "", mode: "ask" },
      { id: "auto", name: "", mode: "auto" },
      { id: "full_access", name: "", mode: "full_access" },
    ],
    capabilities: {
      steering: true,
      images: true,
      files: true,
      multiRoot: true,
      mcp: true,
      skills: true,
      resume: true,
    },
    models: [
      {
        id: "claude-opus-5-5",
        name: "Claude Opus 5.5",
        default: true,
        efforts: ["low", "medium", "high", "max"],
        defaultEffort: "high",
        fast: claudeHasFastSubscription,
        speeds: claudeHasFastSubscription ? ["fast"] : undefined,
      },
      {
        id: "claude-sonnet-5-5",
        name: "Claude Sonnet 5.5",
        default: false,
        efforts: ["low", "medium", "high"],
        defaultEffort: "medium",
        fast: false,
      },
    ],
  });

  const agyCatalog: Catalog = {
    provider: "antigravity",
    defaultPermission: "auto",
    permissions: [
      { id: "ask", name: "", mode: "ask" },
      { id: "auto", name: "", mode: "auto" },
    ],
    capabilities: {
      steering: true,
      images: true,
      files: true,
      multiRoot: true,
      mcp: true,
      skills: true,
      resume: true,
    },
    models: [
      {
        id: "gemini-4-neon",
        name: "Gemini 4 Neon",
        default: true,
        efforts: ["low", "medium", "high"],
        defaultEffort: "medium",
        fast: false,
      },
    ],
  };

  await page.route("**/api/providers/codex/models*", (route) =>
    route.fulfill({ json: codexCatalog }),
  );
  await page.route("**/api/providers/claude/models*", (route) =>
    route.fulfill({ json: makeClaudeCatalog() }),
  );
  await page.route("**/api/providers/antigravity/models*", (route) =>
    route.fulfill({ json: agyCatalog }),
  );

  await page.goto(url);
  await page.waitForURL((address) => !address.hash);

  const created = await page.request.post("/api/agents", {
    data: {
      name: "Speed Tier Agent",
      profile: {
        provider: "codex",
        model: "gpt-6.2-sol",
        permission: "auto",
        instructions: "",
        roots: [{ id: "root", path: scope }],
        primaryRootId: "root",
        skills: [],
        delegations: [],
      },
    },
  });
  expect(created.ok()).toBeTruthy();
  const agent = (await created.json()) as Agent;

  await page.reload();
  await page.getByRole("button", { name: agent.name, exact: true }).click();

  const composer = page.locator(".chat-composer-wrap:visible");
  const trigger = composer.getByRole("button", { name: "选择模型和运行时" });
  const picker = page.getByRole("dialog", { name: "选择模型和运行时" });
  const speedGroup = picker.getByRole("radiogroup", {
    name: "速度",
    exact: true,
  });
  const rail = picker.getByRole("radiogroup", { name: "运行时", exact: true });

  // 1. Codex GPT-6.2 Sol with fast + ultrafast shows Standard / Fast / Ultrafast.
  await expect(trigger.locator(".model-trigger-name")).toHaveText("6.2 Sol");
  await expect(trigger).toHaveAttribute("title", "Codex · GPT-6.2 Sol");
  await trigger.click();
  await expect(speedGroup).toBeVisible();
  await expect(speedGroup.getByRole("radio")).toHaveCount(3);
  await expect(
    speedGroup.getByRole("radio", { name: "标准", exact: true }),
  ).toBeChecked();
  await expect(
    speedGroup.getByRole("radio", { name: "快速", exact: true }),
  ).toBeVisible();
  await expect(
    speedGroup.getByRole("radio", { name: "极速", exact: true }),
  ).toBeVisible();

  const saveUltrafast = page.waitForRequest(
    (req) =>
      req.method() === "PUT" &&
      req.url().endsWith(`/api/agents/${agent.id}/selection`),
  );
  await speedGroup.getByRole("radio", { name: "极速", exact: true }).click();
  const savedPayload = (await saveUltrafast).postDataJSON() as {
    speed?: string;
    fast?: boolean;
  };
  expect(savedPayload.speed).toBe("ultrafast");
  expect(savedPayload.fast).toBe(false);
  await expect(
    composer.locator('.ultrafast-icon[data-speed="ultrafast"]'),
  ).toBeVisible();

  // Capture light & dark visual inspection screenshots of the 3-tier speed picker.
  await page.screenshot({
    path: "../output/e2e/model-picker-ultrafast-light.png",
  });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.screenshot({
    path: "../output/e2e/model-picker-ultrafast-dark.png",
  });
  await page.emulateMedia({ colorScheme: "light" });

  // Persists across reload.
  await page.reload();
  await page.getByRole("button", { name: agent.name, exact: true }).click();
  await expect(
    composer.locator('.ultrafast-icon[data-speed="ultrafast"]'),
  ).toBeVisible();

  // 2. Switching to Fast-only model hides Ultrafast and clears unsupported speed.
  await trigger.click();
  await picker
    .getByRole("button", { name: "GPT-6 Astra", exact: true })
    .click();
  await expect(speedGroup.getByRole("radio")).toHaveCount(2);
  await expect(
    speedGroup.getByRole("radio", { name: "极速", exact: true }),
  ).toHaveCount(0);
  await expect(
    speedGroup.getByRole("radio", { name: "标准", exact: true }),
  ).toBeChecked();
  await expect(composer.locator(".fast-icon")).toHaveCount(0);

  // 3. Switching to a model with no speed tiers hides the speed control completely.
  await picker
    .getByRole("button", { name: "GPT Standard", exact: true })
    .click();
  await expect(speedGroup).toHaveCount(0);

  // 4. Claude Code with Fast subscription: Opus shows Standard/Fast only, Sonnet hides speed.
  await rail.getByRole("radio", { name: "Claude Code", exact: true }).click();
  await expect(trigger.locator(".model-trigger-name")).toHaveText("Opus 5.5");
  await expect(trigger).toHaveAttribute(
    "title",
    "Claude Code · Claude Opus 5.5",
  );
  await expect(speedGroup.getByRole("radio")).toHaveCount(2);
  await expect(
    speedGroup.getByRole("radio", { name: "极速", exact: true }),
  ).toHaveCount(0);
  await picker
    .getByRole("button", { name: "Claude Sonnet 5.5", exact: true })
    .click();
  await expect(trigger.locator(".model-trigger-name")).toHaveText("Sonnet 5.5");
  await expect(speedGroup).toHaveCount(0);

  // 5. Claude Code without Fast subscription hides speed even on Opus.
  claudeHasFastSubscription = false;
  await picker
    .getByRole("button", { name: "Claude Opus 5.5", exact: true })
    .click();
  await picker
    .getByRole("button", { name: "刷新模型列表", exact: true })
    .click();
  await expect(speedGroup).toHaveCount(0);

  // 6. Antigravity hides speed control completely.
  await rail.getByRole("radio", { name: "Antigravity", exact: true }).click();
  await expect(trigger.locator(".model-trigger-name")).toHaveText("4 Neon");
  await expect(trigger).toHaveAttribute("title", "Antigravity · Gemini 4 Neon");
  await expect(speedGroup).toHaveCount(0);
  await page.screenshot({ path: "../output/e2e/model-picker-no-speed.png" });
});
