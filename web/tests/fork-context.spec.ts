import { readFileSync } from "node:fs";
import { expect, test, type APIRequestContext } from "@playwright/test";
import type { Agent, Run } from "../src/api/types.gen";

function testFixture() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as { url: string; scope: string };
}

async function waitRunStatus(
  request: APIRequestContext,
  runId: string,
  status: string,
) {
  await expect
    .poll(
      async () => {
        const res = await request.get(`/api/runs/${runId}`);
        expect(res.ok()).toBeTruthy();
        const run: Run = await res.json();
        return run.status;
      },
      { timeout: 15_000 },
    )
    .toBe(status);
}

test("fork from a historical turn in Chat and chain-fork from a Topic with expandable inherited context", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const { url, scope } = testFixture();
  await page.goto(url);
  await page.waitForURL((address) => !address.hash);

  const agentRes = await page.request.post("/api/agents", {
    data: {
      name: "Context Fork Agent",
      profile: {
        provider: "codex",
        roots: [{ id: "root", path: scope }],
        primaryRootId: "root",
      },
    },
  });
  expect(agentRes.ok()).toBeTruthy();
  const agent: Agent = await agentRes.json();

  // Seed two completed main turns so we can test historical mid-chat forking.
  const turn1Res = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      agentId: agent.id,
      operation: "main",
      text: "第一轮：确定采用 SQLite 存储方案",
    },
  });
  expect(turn1Res.ok()).toBeTruthy();
  const turn1: Run = await turn1Res.json();
  await waitRunStatus(page.request, turn1.id, "completed");

  const turn2Res = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      chatId: turn1.chatId,
      operation: "main",
      text: "第二轮：临时试一个不打算保留的方案",
    },
  });
  expect(turn2Res.ok()).toBeTruthy();
  const turn2: Run = await turn2Res.json();
  await waitRunStatus(page.request, turn2.id, "completed");

  await page.reload();
  await page
    .getByRole("button", { name: agent.name, exact: true })
    .first()
    .click();
  await page
    .getByRole("button", { name: /第一轮：确定采用 SQLite 存储方案/ })
    .first()
    .click();

  const chatPanel = page.locator(".chat-panel:visible");
  const firstRun = chatPanel
    .locator(`.run-content[data-run-id="${turn1.id}"]`)
    .first();
  const firstAgentMsg = firstRun.locator(".agent-message");
  const firstActions = firstAgentMsg.locator(".message-actions");

  // Hover message and verify unified Fork button sits right next to Copy (and no legacy 转为话题 button).
  await expect(
    firstRun.getByRole("button", { name: "转为话题" }),
  ).toHaveCount(0);
  await firstAgentMsg.hover();
  const copyBtn = firstActions.getByRole("button", {
    name: "复制消息",
    exact: true,
  });
  const forkBtn = firstActions.getByRole("button", {
    name: "从此处开启新话题",
    exact: true,
  });
  await expect(forkBtn).toBeVisible();
  const copyBox = (await copyBtn.boundingBox())!;
  const forkBox = (await forkBtn.boundingBox())!;
  expect(forkBox.x).toBeGreaterThan(copyBox.x);

  // Fork from the FIRST (historical) turn.
  await forkBtn.click();

  const topicPanel = page.locator(".topic-conversation:visible").first();
  await expect(topicPanel).toBeVisible({ timeout: 15_000 });

  // Expand inherited context card and verify ONLY Turn 1 is present (not Turn 2).
  const toggleBtn = topicPanel.getByRole("button", {
    name: /已继承 1 轮上下文/,
  });
  await expect(toggleBtn).toBeVisible({ timeout: 15_000 });
  await toggleBtn.click();
  await expect(topicPanel).toContainText("第一轮：确定采用 SQLite 存储方案");
  await expect(topicPanel).not.toContainText("第二轮：临时试一个不打算保留的方案");

  // Send a follow-up in the forked Topic using the rich composer textbox.
  const topicInput = topicPanel.locator(".topic-composer-wrap").getByRole("textbox");
  await expect(topicInput).toBeVisible();
  await topicInput.click();
  await page.keyboard.type("分支内探索方案 A");
  await page.keyboard.press("Enter");
  await expect(
    topicPanel.locator('.run-content[data-status="completed"]'),
  ).toHaveCount(1, { timeout: 15_000 });

  // Fork again from inside the Topic (chained fork).
  const topicRun = topicPanel
    .locator('.run-content[data-status="completed"]')
    .first();
  const topicAgentMsg = topicRun.locator(".agent-message");
  await topicAgentMsg.hover();
  await topicAgentMsg
    .getByRole("button", { name: "从此处开启新话题", exact: true })
    .click();

  // New chained Topic should show 2 inherited turns in chronological order.
  const chainedTopic = page.locator(".topic-conversation:visible").last();
  const chainedToggle = chainedTopic.getByRole("button", {
    name: /已继承 2 轮上下文/,
  });
  await expect(chainedToggle).toBeVisible({ timeout: 15_000 });
  await chainedToggle.click();
  await expect(chainedTopic).toContainText("第一轮：确定采用 SQLite 存储方案");
  await expect(chainedTopic).toContainText("分支内探索方案 A");
  await expect(chainedTopic).not.toContainText("第二轮：临时试一个不打算保留的方案");
});
