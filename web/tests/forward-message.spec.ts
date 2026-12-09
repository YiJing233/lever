import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import type { Agent, Chat, ChatView, Overview } from "../src/api/types.gen";

function context() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as {
    url: string;
    scope: string;
  };
}

test("forward message creates topics in existing chats, supports switching chat or new chat, and navigates via toast", async ({
  page,
}) => {
  const { url } = context();
  await page.goto(url);
  const baseOverview = (await (
    await page.request.get(`/api/overview`)
  ).json()) as Overview;
  const templateProfile = baseOverview.agents[0].profile;

  const createAgentApi = async (name: string) => {
    const res = await page.request.post(`/api/agents`, {
      data: { name, profile: templateProfile },
    });
    expect(res.ok()).toBeTruthy();
    return (await res.json()) as Agent;
  };

  const sourceAgent = await createAgentApi("转发来源");
  const targetAgent = await createAgentApi("转发接收者");

  // Seed one completed message in sourceAgent's chat so we have a message to forward.
  const sourceChatRes = await page.request.post(`/api/chats`, {
    data: { agentId: sourceAgent.id, title: "来源对话" },
  });
  expect(sourceChatRes.ok()).toBeTruthy();
  const sourceChat = (await sourceChatRes.json()) as Chat;

  await page.goto(url);
  await page
    .getByRole("button", { name: sourceAgent.name, exact: true })
    .first()
    .click();
  const composer = page.locator(".chat-composer-wrap");
  const topicToggle = composer.getByRole("button", { name: "话题", exact: true });
  if ((await topicToggle.getAttribute("aria-pressed")) === "true") {
    await topicToggle.click();
  }
  await composer
    .getByRole("textbox", { name: "发送消息", exact: true })
    .fill("请检查这段 **原始内容**。");
  await composer.getByRole("button", { name: "发送", exact: true }).click();
  const sourceRunEl = page.locator(".run-content").first();
  await expect(sourceRunEl).toHaveAttribute("data-status", "completed");
  const sourceRunId = await sourceRunEl.getAttribute("data-run-id");
  expect(sourceRunId).toBeTruthy();

  const sourceView = (await (
    await page.request.get(`/api/chats/${sourceChat.id}`)
  ).json()) as ChatView;
  const sourceRun = sourceView.runs.find((item) => item.id === sourceRunId)!;
  const sourceOutput = sourceRun.items
    .filter((item) => item.kind === "text")
    .map((item) => item.text)
    .join("\n\n");

  const answer = sourceRunEl.locator(".agent-message");

  // 1. Forward to targetAgent (no existing chats yet) -> default "新建话题" mode, retry-safe, stays in source chat.
  await answer.getByRole("button", { name: "转发消息", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "转发消息", exact: true });
  await expect(
    dialog.getByRole("button", { name: "转发", exact: true }),
  ).toBeDisabled();
  await expect(
    dialog.getByRole("radio", { name: "新建话题", exact: true }),
  ).toHaveAttribute("aria-checked", "true");

  await dialog.getByRole("button", { name: "转发给", exact: true }).click();
  await page.getByRole("option", { name: targetAgent.name, exact: true }).click();
  await expect(dialog).toContainText(
    "该 Agent 暂无对话，将自动新建对话并创建话题。",
  );
  await dialog
    .getByRole("textbox", { name: "留言（可选）", exact: true })
    .fill("请从维护成本的角度复核。\n保留原文上下文。");

  // Drop the first response after the server processes it; retrying must be idempotent.
  await page.route("**/api/messages", async (route) => {
    await route.fetch();
    await route.abort("failed");
  });
  await dialog.getByRole("button", { name: "转发", exact: true }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
  await page.unroute("**/api/messages");
  await dialog.getByRole("button", { name: "转发", exact: true }).click();
  await expect(dialog).not.toBeVisible();

  // User stays on the source conversation and gets a toast with action.
  await expect(answer).toBeVisible();
  await expect(
    page.getByText(`已转发到 ${targetAgent.name} 的新话题`),
  ).toBeVisible();

  const overview1 = (await (
    await page.request.get(`/api/overview`)
  ).json()) as Overview;
  const targetChats1 = overview1.chats.filter(
    (chat) => chat.agentId === targetAgent.id,
  );
  expect(targetChats1).toHaveLength(1);
  expect(targetChats1[0].title).not.toBe("转发消息");
  const targetView1 = (await (
    await page.request.get(`/api/chats/${targetChats1[0].id}`)
  ).json()) as ChatView;
  expect(targetView1.sessions.filter((s) => s.kind === "topic")).toHaveLength(1);
  expect(targetView1.runs).toHaveLength(1);
  expect(targetView1.runs[0].operation).toBe("topic");
  expect(targetView1.runs[0].quote).toEqual({
    runId: sourceRun.id,
    role: "assistant",
    author: sourceAgent.name,
    text: sourceOutput,
  });

  // 2. Add a second Chat for targetAgent and forward a new topic into that chosen Chat.
  const secondTargetChatRes = await page.request.post(`/api/chats`, {
    data: { agentId: targetAgent.id, title: "安全审计专窗" },
  });
  expect(secondTargetChatRes.ok()).toBeTruthy();
  const secondTargetChat = (await secondTargetChatRes.json()) as Chat;

  // Also test pre-selection when choosing the same (source) Agent, then switch to targetAgent.
  await answer.getByRole("button", { name: "转发消息", exact: true }).click();
  const dialog2 = page.getByRole("dialog", { name: "转发消息", exact: true });
  await dialog2.getByRole("button", { name: "转发给", exact: true }).click();
  await page.getByRole("option", { name: sourceAgent.name, exact: true }).click();
  await expect(
    dialog2.getByRole("button", { name: "目标对话", exact: true }),
  ).toContainText("来源对话");

  await dialog2.getByRole("button", { name: "转发给", exact: true }).click();
  await page.getByRole("option", { name: targetAgent.name, exact: true }).click();
  await dialog2.getByRole("button", { name: "目标对话", exact: true }).click();
  await page
    .getByRole("option", { name: "安全审计专窗", exact: true })
    .click();
  await dialog2
    .getByRole("textbox", { name: "留言（可选）", exact: true })
    .fill("按安全视角再核查一次。");
  await dialog2.screenshot({
    path: "../output/e2e/forward-dialog-light.png",
    animations: "disabled",
  });

  // Capture dark mode screenshot too for visual review.
  await page.evaluate(() => document.documentElement.classList.add("dark"));
  await dialog2.screenshot({
    path: "../output/e2e/forward-dialog-dark.png",
    animations: "disabled",
  });
  await page.evaluate(() => document.documentElement.classList.remove("dark"));

  await dialog2.getByRole("button", { name: "转发", exact: true }).click();
  await expect(dialog2).not.toBeVisible();
  await expect(page.getByText("对话：安全审计专窗")).toBeVisible();

  const secondChatView = (await (
    await page.request.get(`/api/chats/${secondTargetChat.id}`)
  ).json()) as ChatView;
  expect(secondChatView.sessions.filter((s) => s.kind === "topic")).toHaveLength(
    1,
  );
  expect(secondChatView.runs[0].input).toBe("按安全视角再核查一次。");

  // Clicking "查看话题" in the toast opens that newly created topic directly.
  await page
    .getByRole("button", { name: "查看话题", exact: true })
    .last()
    .click();
  const openedTopicRun = page.locator(".run-content:visible");
  await expect(openedTopicRun).toHaveCount(1);
  await expect(openedTopicRun).toHaveAttribute("data-status", "completed");
  await expect(
    openedTopicRun.locator(".user-message .message-quote"),
  ).toContainText(`回复 ${sourceAgent.name}`);

  // 3. Switch to "新建对话" mode -> hides target chat picker and creates a brand-new Chat.
  await openedTopicRun
    .getByRole("button", { name: "转发消息", exact: true })
    .first()
    .click();
  const dialog3 = page.getByRole("dialog", { name: "转发消息", exact: true });
  await dialog3.getByRole("button", { name: "转发给", exact: true }).click();
  await page.getByRole("option", { name: targetAgent.name, exact: true }).click();
  await dialog3.getByRole("radio", { name: "新建对话", exact: true }).click();
  await expect(
    dialog3.getByRole("button", { name: "目标对话", exact: true }),
  ).toHaveCount(0);
  await dialog3
    .getByRole("textbox", { name: "留言（可选）", exact: true })
    .fill("独立对话排查边界条件。");
  await dialog3.getByRole("button", { name: "转发", exact: true }).click();
  await expect(dialog3).not.toBeVisible();
  await expect(
    page.getByText(`已转发到 ${targetAgent.name} 的新对话`),
  ).toBeVisible();

  const overview3 = (await (
    await page.request.get(`/api/overview`)
  ).json()) as Overview;
  const targetChats3 = overview3.chats.filter(
    (chat) => chat.agentId === targetAgent.id,
  );
  expect(targetChats3).toHaveLength(3);
  expect(
    targetChats3.some((chat) => chat.title === "独立对话排查边界条件。"),
  ).toBe(true);

  // Clicking "查看对话" opens the newly created Chat.
  await page
    .getByRole("button", { name: "查看对话", exact: true })
    .last()
    .click();
  const openedChatRun = page.locator(".run-content:visible");
  await expect(openedChatRun).toHaveCount(1);
  await expect(openedChatRun).toHaveAttribute("data-status", "completed");
});
