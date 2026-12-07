import { expect, test } from "@playwright/test";
import { readFileSync } from "node:fs";
import type { Agent, Catalog } from "../src/api/types.gen";

function context() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as { url: string; scope: string };
}

test("floating glass composer keeps narrow labels visible longer, avoids obscuring messages, and collapses queued messages", async ({
  page,
}) => {
  const { url, scope } = context();
  await page.route("**/api/providers/codex/models*", async (route) => {
    const response = await route.fetch();
    const catalog = (await response.json()) as Catalog;
    await route.fulfill({
      response,
      json: {
        ...catalog,
        models: catalog.models.map((m) =>
          m.id === "gpt-test" ? { ...m, name: "GPT-6.2 Sol" } : m,
        ),
      },
    });
  });

  await page.goto(url);
  await page.waitForURL((address) => !address.hash);

  const created = await page.request.post("/api/agents", {
    data: {
      name: "Floating Composer Agent",
      profile: {
        provider: "codex",
        model: "gpt-test",
        effort: "xhigh",
        permission: "auto_review",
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

  const dock = page.locator(".chat-composer-wrap:visible");
  const composer = dock.locator(".composer");
  const mode = composer.getByRole("button", { name: "话题", exact: true });
  const trigger = composer.getByRole("button", { name: "选择模型和运行时" });
  const modelName = trigger.locator(".model-trigger-name");
  const textbox = composer.getByRole("textbox", { name: "发送消息" });

  await expect(modelName).toHaveText("6.2 Sol");

  // 1. Lowered narrow-pane threshold: at 340px (previously icon-only under 25rem/400px),
  //    both compact model name ("6.2 Sol") and mode label ("话题") remain visible in one row.
  await composer.evaluate((el) => {
    el.style.width = "340px";
  });
  await expect(modelName).toBeVisible();
  await expect(mode.getByText("话题", { exact: true })).toBeVisible();
  const singleRowAt340 = await composer
    .locator(".composer-actions")
    .evaluate((el) => el.scrollWidth <= el.clientWidth);
  expect(singleRowAt340).toBe(true);
  await composer.screenshot({ path: "../output/e2e/composer-narrow-340.png" });

  // Below 19rem (304px), labels collapse cleanly into a single icon row.
  await composer.evaluate((el) => {
    el.style.width = "280px";
  });
  await expect(modelName).toBeHidden();
  await expect(mode.getByText("话题", { exact: true })).toBeHidden();
  await composer.screenshot({ path: "../output/e2e/composer-narrow-280.png" });
  await composer.evaluate((el) => {
    el.style.width = "";
  });

  // 2. Switch to Chat mode and send enough messages to scroll behind the floating composer.
  await mode.click();
  await expect(mode).toHaveAttribute("aria-pressed", "false");
  for (let i = 1; i <= 6; i++) {
    await textbox.fill(
      `第 ${i} 条消息：检查 floating glass 输入框在长对话滚动时的毛玻璃模糊透明度与底部留白效果，确认文字平滑过渡且最后一条不被遮挡。`,
    );
    await composer.getByRole("button", { name: "发送", exact: true }).click();
    await expect(
      page
        .locator(".chat-panel .conversation > .run-content")
        .filter({ hasText: `第 ${i} 条消息：` }),
    ).toHaveAttribute("data-status", "completed");
  }

  // Also ensure the bottom of the last message clears the floating composer when at the end.
  const scroll = page.locator(".chat-panel .chat-scroll");
  await scroll.evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  await expect
    .poll(() =>
      page.evaluate(() => {
        const runs = document.querySelectorAll(
          ".chat-panel .conversation > .run-content",
        );
        const last = runs[runs.length - 1]?.getBoundingClientRect();
        const card = document
          .querySelector(".chat-composer-wrap .composer")
          ?.getBoundingClientRect();
        if (!last || !card) return -999;
        return Math.round(card.top - last.bottom);
      }),
    )
    .toBeGreaterThanOrEqual(8);

  // Scroll up mid-conversation so content visibly flows behind the floating composer & jump button floats above dock.
  await scroll.evaluate((el) => {
    el.scrollTop = Math.max(0, Math.round(el.scrollHeight * 0.18));
  });
  const latestBtn = page.getByRole("button", { name: "最新消息" });
  await expect(latestBtn).toBeVisible();
  const jumpGap = await page.evaluate(() => {
    const btn = document
      .querySelector(".timeline-scroll-latest")
      ?.getBoundingClientRect();
    const card = document
      .querySelector(".chat-composer-wrap .composer")
      ?.getBoundingClientRect();
    if (!btn || !card) return -999;
    return Math.round(card.top - btn.bottom);
  });
  expect(jumpGap).toBeGreaterThanOrEqual(4);

  // Capture floating glass composer over scrolling content (Light & Dark).
  await page.screenshot({
    path: "../output/e2e/composer-floating-light.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(page.locator("html")).toHaveClass(/\bdark\b/);
  await page.waitForTimeout(220);
  await page.screenshot({
    path: "../output/e2e/composer-floating-dark.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "light" });
  await expect(page.locator("html")).not.toHaveClass(/\bdark\b/);
  await page.waitForTimeout(220);

  // 3. Test collapsible glass QueuedMessages tray while a turn is running.
  await textbox.fill("[hang] 长任务运行中，测试排队玻璃卡片");
  await composer.getByRole("button", { name: "发送", exact: true }).click();
  await expect(
    page.locator(".chat-panel .conversation > .run-content").last(),
  ).toHaveAttribute("data-status", "running");

  const queue = dock.getByRole("region", { name: "消息队列" });
  await textbox.fill("排队消息 1：补充浅色与深色模式下的毛玻璃对比度检查");
  await textbox.press("ControlOrMeta+Enter");
  await expect(queue.locator("[data-queued-id]")).toHaveCount(1);
  await textbox.fill("排队消息 2：验证收起后只占单行并保留首条预览");
  await textbox.press("ControlOrMeta+Enter");
  await expect(queue.locator("[data-queued-id]")).toHaveCount(2);

  // Scroll slightly up so messages sit behind both composer and queue tray.
  await scroll.evaluate((el) => {
    el.scrollTop = Math.max(0, Math.round(el.scrollHeight * 0.28));
  });
  await expect(latestBtn).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(() => {
        const btn = document
          .querySelector(".timeline-scroll-latest")
          ?.getBoundingClientRect();
        const q = document
          .querySelector(".chat-composer-wrap .queued-messages")
          ?.getBoundingClientRect();
        if (!btn || !q) return -999;
        return Math.round(q.top - btn.bottom);
      }),
    )
    .toBeGreaterThanOrEqual(4);

  await page.screenshot({
    path: "../output/e2e/composer-queue-expanded-light.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.waitForTimeout(220);
  await page.screenshot({
    path: "../output/e2e/composer-queue-expanded-dark.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "light" });
  await page.waitForTimeout(220);

  // Collapse queue into compact single-line frosted bar with preview.
  const expandedHeight = await queue.evaluate(
    (el) => el.getBoundingClientRect().height,
  );
  await queue.getByRole("button", { name: "收起排队消息", exact: true }).click();
  await expect(queue.locator("[data-queued-id]")).toHaveCount(0);
  await expect(queue).toContainText("2 条排队消息");
  await expect(queue).toContainText("排队消息 1");
  const collapsedHeight = await queue.evaluate(
    (el) => el.getBoundingClientRect().height,
  );
  expect(collapsedHeight).toBeLessThan(expandedHeight - 40);

  await page.screenshot({
    path: "../output/e2e/composer-queue-collapsed-light.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.waitForTimeout(220);
  await page.screenshot({
    path: "../output/e2e/composer-queue-collapsed-dark.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "light" });
  await page.waitForTimeout(220);

  // Expand back cleanly.
  await queue.getByRole("button", { name: "展开排队消息", exact: true }).click();
  await expect(queue.locator("[data-queued-id]")).toHaveCount(2);

  // Stop running turn, open a second chat via the unified switcher popover to activate Aggregate view,
  // and verify the redundant `.chat-send-target` capsule is no longer rendered.
  await dock.getByRole("button", { name: "暂停回复", exact: true }).click();
  await page.locator(".chat-scope-trigger").click();
  await page
    .getByRole("dialog", { name: "Floating Composer Agent的对话列表" })
    .getByRole("button", { name: "新对话", exact: true })
    .click();
  await mode.click();
  await textbox.fill("每日仓库技术债检查");
  await composer.getByRole("button", { name: "发送", exact: true }).click();
  await expect(
    page.locator(".topic-thread").filter({ hasText: "每日仓库技术债检查" }),
  ).toHaveAttribute("data-status", "completed");

  await page.locator(".chat-scope-trigger").click();
  await page.getByRole("option", { name: /全部会话/ }).click();
  await expect(dock.locator(".chat-send-target")).toHaveCount(0);
  await page.screenshot({
    path: "../output/e2e/composer-send-target-light.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.waitForTimeout(220);
  await page.screenshot({
    path: "../output/e2e/composer-send-target-dark.png",
    animations: "disabled",
  });
  await page.emulateMedia({ colorScheme: "light" });
});
