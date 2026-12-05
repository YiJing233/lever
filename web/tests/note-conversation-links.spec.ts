import { readFileSync } from "node:fs";
import { expect, test, type APIRequestContext } from "@playwright/test";
import type { Agent, Overview, Run } from "../src/api/types.gen";

function testFixture() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as { url: string; scope: string };
}

async function waitCompleted(request: APIRequestContext, runId: string) {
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
    .toBe("completed");
}

test("notes link topics via @ mention, add-to-note clears from sidebar, backlinks jump back, and live title updates", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const { url, scope } = testFixture();
  await page.goto(url);
  await page.waitForURL((address) => !address.hash);

  const agentRes = await page.request.post("/api/agents", {
    data: {
      name: "Note Link Agent",
      profile: {
        provider: "codex",
        roots: [{ id: "root", path: scope }],
        primaryRootId: "root",
      },
    },
  });
  expect(agentRes.ok()).toBeTruthy();
  const agent: Agent = await agentRes.json();

  const mainRes = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      agentId: agent.id,
      operation: "main",
      text: "Bootstrap architecture chat",
    },
  });
  expect(mainRes.ok()).toBeTruthy();
  const mainRun: Run = await mainRes.json();
  await waitCompleted(page.request, mainRun.id);

  const topicRes = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      chatId: mainRun.chatId,
      operation: "topic",
      text: "Deferred billing migration topic",
    },
  });
  expect(topicRes.ok()).toBeTruthy();
  const topicRun: Run = await topicRes.json();
  await waitCompleted(page.request, topicRun.id);

  // Seed an older uncleared topic with a very long title to verify ordering & ellipsis clipping.
  const longTitle =
    "超长未清理话题标题用于验证提及弹层不会出现横向滚动条并且超出宽度直接省略号截断显示完整提示信息";
  const activeTopicRes = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      chatId: mainRun.chatId,
      operation: "topic",
      text: "Active uncleared topic with long title",
    },
  });
  expect(activeTopicRes.ok()).toBeTruthy();
  const activeTopicRun: Run = await activeTopicRes.json();
  await waitCompleted(page.request, activeTopicRun.id);

  const renameActiveRes = await page.request.put(
    `/api/chats/${mainRun.chatId}/title`,
    {
      data: { topicId: activeTopicRun.sessionId, title: longTitle },
    },
  );
  expect(renameActiveRes.ok()).toBeTruthy();

  // Send one more reply in the soon-to-be-cleared topic so its messageAt is NEWER than the uncleared one.
  const newerReplyRes = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      chatId: mainRun.chatId,
      sessionId: topicRun.sessionId,
      operation: "reply",
      text: "Latest update before clearing",
    },
  });
  expect(newerReplyRes.ok()).toBeTruthy();
  const newerReplyRun: Run = await newerReplyRes.json();
  await waitCompleted(page.request, newerReplyRun.id);

  const renameRes = await page.request.put(`/api/chats/${mainRun.chatId}/title`, {
    data: { topicId: topicRun.sessionId, title: "Billing Migration" },
  });
  expect(renameRes.ok()).toBeTruthy();

  await page.reload();

  // Open the topic once so it is read and clearable from the activity list.
  const agentSidebar = page.locator("#agent-sidebar");
  const topicRow = agentSidebar
    .getByRole("button", { name: /Billing Migration/ })
    .first();
  await expect(topicRow).toBeVisible();
  await topicRow.click();
  await expect
    .poll(async () => {
      const overviewRes = await page.request.get("/api/overview");
      const overview: Overview = await overviewRes.json();
      const conv = overview.conversations.find((c) => c.id === topicRun.sessionId);
      return conv ? (conv.readSequence ?? 0) >= conv.unreadSequence : false;
    })
    .toBe(true);

  // Right-click the topic in the sidebar -> Add to note (create a new note + remark + clear from list).
  await topicRow.click({ button: "right" });
  await page.getByRole("menuitem", { name: "添加到笔记…" }).click();
  const dialog = page.getByRole("dialog", { name: "添加到笔记" });
  await expect(dialog).toBeVisible();

  await dialog.getByLabel("搜索笔记，或输入标题新建…").fill("Deferred Topics");
  await expect(
    dialog.getByRole("option", { name: /新建笔记「Deferred Topics」/ }),
  ).toBeVisible();
  await dialog.getByLabel("关联备注").fill("等待下游接口上线");
  await dialog.getByLabel("添加为待办").click();
  await dialog.getByLabel("添加后从活动列表清除").click();
  await dialog.getByRole("button", { name: "添加", exact: true }).click();
  await expect(dialog).toBeHidden();

  // Topic should now be cleared from the active sidebar list.
  await expect(
    agentSidebar.getByRole("button", { name: /Billing Migration/ }),
  ).toHaveCount(0);

  // Backlink chip should appear in the topic toolbar and jump to the note.
  const linkedNav = page.getByRole("navigation", { name: "关联笔记" });
  await expect(linkedNav).toBeVisible();
  await linkedNav.getByRole("button", { name: "Deferred Topics" }).click();

  // Note editor displays dynamic conversationLink pill + remark.
  const editor = page.getByRole("textbox", { name: "工作笔记", exact: true });
  await expect(editor).toBeVisible();
  const pill = editor.locator(`[data-conversation-link="${topicRun.sessionId}"]`);
  await expect(pill).toHaveCount(1);
  await expect(pill).toContainText("Billing Migration");
  await expect(editor).toContainText("等待下游接口上线");

  // Type bare @ inside the note editor -> verify group order (Agents first, then Conversations),
  // uncleared topic ranks BEFORE the newer cleared topic, and long title clips with zero horizontal scroll.
  await editor.click();
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await editor.pressSequentially("再看 @");
  const mentionList = page.getByRole("listbox", {
    name: "提及 Agent、会话或笔记",
  });
  await expect(mentionList).toBeVisible();

  const groupLabels = await mentionList
    .locator(".task-insert-group-label")
    .allTextContents();
  expect(groupLabels.indexOf("Agent")).toBe(0);
  expect(groupLabels.indexOf("话题与会话")).toBe(1);

  const convGroup = mentionList.getByRole("group", { name: "话题与会话" });
  const convOptionLabels = await convGroup
    .locator('[role="option"] .task-mention-option-title')
    .allTextContents();
  const activeIdx = convOptionLabels.indexOf(longTitle);
  const clearedIdx = convOptionLabels.indexOf("Billing Migration");
  expect(activeIdx).toBeGreaterThanOrEqual(0);
  expect(clearedIdx).toBeGreaterThan(activeIdx);

  // Verify zero horizontal overflow and full title in hover tooltip.
  const overflowMetrics = await mentionList.evaluate((el) => ({
    scrollWidth: el.scrollWidth,
    clientWidth: el.clientWidth,
  }));
  expect(overflowMetrics.scrollWidth).toBeLessThanOrEqual(
    overflowMetrics.clientWidth,
  );
  const longOption = convGroup.getByRole("option", { name: longTitle });
  await expect(longOption).toHaveAttribute("title", new RegExp(longTitle));

  // Filter for the cleared topic and insert a second mention.
  await editor.pressSequentially("Billing");
  const convOption = mentionList.getByRole("option", {
    name: "Billing Migration",
  });
  await expect(convOption).toBeVisible();
  await expect(convOption).toContainText("已从列表清除");
  await page.keyboard.press("Enter");
  await expect(
    editor.locator(`[data-conversation-link="${topicRun.sessionId}"]`),
  ).toHaveCount(2);

  // Rename the topic via API -> verify pill updates live to the new title.
  const renameRes2 = await page.request.put(
    `/api/chats/${mainRun.chatId}/title`,
    {
      data: { topicId: topicRun.sessionId, title: "Billing Migration v2" },
    },
  );
  expect(renameRes2.ok()).toBeTruthy();
  await expect(pill.first()).toContainText("Billing Migration v2");

  // Hovering the pill opens the preview HoverCard with live title, status, agent, preview text, time, and open action.
  const pillButton = pill.first().locator("button.task-conversation-link");
  await expect(pillButton).not.toHaveAttribute("title");
  await pillButton.hover();
  const previewCard = page.locator(
    `[data-conversation-preview="${topicRun.sessionId}"]`,
  );
  await expect(previewCard).toBeVisible();
  await expect(previewCard).toContainText("Billing Migration v2");
  await expect(previewCard).toContainText("已从列表清除");
  await expect(previewCard).toContainText("Note Link Agent");
  await expect(previewCard.locator("time")).toBeVisible();
  await expect(
    previewCard.locator(".task-conversation-preview-body"),
  ).not.toBeEmpty();

  // Clicking Open inside the preview card closes it and jumps into the cleared topic.
  await previewCard.getByRole("button", { name: "打开", exact: true }).click();
  await expect(previewCard).toBeHidden();
  await expect(
    page.getByRole("navigation", { name: "关联笔记" }),
  ).toBeVisible();
  await expect(
    page.getByText("Deferred billing migration topic").first(),
  ).toBeVisible();
});
