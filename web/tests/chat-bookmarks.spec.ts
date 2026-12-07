import { readFileSync } from "node:fs";
import { expect, test, type APIRequestContext } from "@playwright/test";
import type {
  Agent,
  BookmarkNoteSettings,
  Run,
  TaskNote,
  TaskNoteSummary,
} from "../src/api/types.gen";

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

test("selection toolbar bookmarks to default note newest-first, moves clips via toast, and jumps back with highlight", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const { url, scope } = testFixture();
  await page.goto(url);
  await page.waitForURL((address) => !address.hash);

  // Reset bookmark default so the test verifies auto-creation cleanly.
  await page.request.put("/api/tasks/notes/bookmark", { data: { noteId: "" } });

  const agentRes = await page.request.post("/api/agents", {
    data: {
      name: "Bookmark E2E Agent",
      profile: {
        provider: "codex",
        roots: [{ id: "root", path: scope }],
        primaryRootId: "root",
      },
    },
  });
  expect(agentRes.ok()).toBeTruthy();
  const agent: Agent = await agentRes.json();

  const firstPrompt =
    "Keep local-first XML notes authoritative and defer billing migration until v2.";
  const firstRes = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      agentId: agent.id,
      operation: "main",
      text: firstPrompt,
    },
  });
  expect(firstRes.ok()).toBeTruthy();
  const firstRun: Run = await firstRes.json();
  await waitCompleted(page.request, firstRun.id);

  const secondPrompt =
    "Second architectural note about offline mailbox replay ordering. 改前：聊出值得记下来的分析或暂缓的想法时，只能手动复制粘贴到笔记（丢格式、丢出处），或者把整条对话挂进笔记（每次都要弹窗选笔记，点回去也只落在对话底部，还得自己往上翻）；把笔记引用给 Agent 时也无法顺着摘录继续回看原讨论上下文。";
  const secondRes = await page.request.post("/api/messages", {
    data: {
      commandId: crypto.randomUUID(),
      chatId: firstRun.chatId,
      operation: "main",
      text: secondPrompt,
    },
  });
  expect(secondRes.ok()).toBeTruthy();
  const secondRun: Run = await secondRes.json();
  await waitCompleted(page.request, secondRun.id);

  // Give the chat an extra-long title to ensure AddToNoteDialog truncates without overflowing.
  await page.request.put(`/api/chats/${firstRun.chatId}/title`, {
    data: {
      title:
        "我们日常在和Agent的交互过程中，有的时候我们会需要Agent去分析一些问题，然后或者是探讨一些想法，有的内容想要直接收藏沉淀起来并保留原始上下文锚点",
    },
  });

  // Open the agent's main chat from the sidebar.
  await page
    .getByRole("button", { name: "打开 Bookmark E2E Agent 的对话" })
    .click();
  const firstUserMsg = page.locator(
    `[data-clip-run="${firstRun.id}"][data-clip-role="user"]`,
  );
  await expect(firstUserMsg).toBeVisible();

  // Select a phrase inside the first user message to trigger the floating toolbar.
  await firstUserMsg.evaluate((el) => {
    const textRoot = el.querySelector(".user-message-text");
    if (!textRoot) throw new Error("missing .user-message-text");
    const walker = document.createTreeWalker(textRoot, NodeFilter.SHOW_TEXT);
    let node: Node | null = null;
    while ((node = walker.nextNode())) {
      const idx = (node.textContent ?? "").indexOf("defer billing migration");
      if (idx >= 0) {
        const range = document.createRange();
        range.setStart(node, idx);
        range.setEnd(node, idx + "defer billing migration".length);
        const sel = window.getSelection()!;
        sel.removeAllRanges();
        sel.addRange(range);
        document.dispatchEvent(new Event("selectionchange"));
        return;
      }
    }
    throw new Error("target phrase not found");
  });

  const toolbar = page.getByRole("toolbar", { name: "收藏选中内容" });
  await expect(toolbar).toBeVisible();

  // Right-click must not block native contextmenu, must hide the floating pill without
  // clearing the selection, and must not leave draggingRef stuck when pointerup is swallowed.
  const rightClickResult = await firstUserMsg.evaluate((el) => {
    const textRoot = el.querySelector(".user-message-text")!;
    textRoot.dispatchEvent(
      new PointerEvent("pointerdown", { bubbles: true, button: 2, buttons: 2 }),
    );
    const ctx = new MouseEvent("contextmenu", {
      bubbles: true,
      cancelable: true,
      button: 2,
    });
    const notCanceled = textRoot.dispatchEvent(ctx);
    return {
      notCanceled,
      selected: window.getSelection()?.toString() ?? "",
    };
  });
  expect(rightClickResult.notCanceled).toBe(true);
  expect(rightClickResult.selected).toBe("defer billing migration");
  await expect(toolbar).toBeHidden();

  // Even without a matching right-button pointerup (as on macOS when NSMenu consumes mouseup),
  // a subsequent keyboard/selectionchange update still restores the toolbar.
  await page.evaluate(() => {
    document.dispatchEvent(new Event("selectionchange"));
  });
  await expect(toolbar).toBeVisible();

  // Right-button pointerup (as on Windows/Linux) must not reopen the toolbar over the menu.
  await firstUserMsg.evaluate((el) => {
    const textRoot = el.querySelector(".user-message-text")!;
    textRoot.dispatchEvent(
      new PointerEvent("pointerdown", { bubbles: true, button: 2, buttons: 2 }),
    );
    textRoot.dispatchEvent(
      new PointerEvent("pointerup", { bubbles: true, button: 2, buttons: 0 }),
    );
  });
  await expect(toolbar).toBeHidden();
  await page.evaluate(() => {
    document.dispatchEvent(new Event("selectionchange"));
  });
  await expect(toolbar).toBeVisible();

  await toolbar.getByRole("button", { name: "收藏", exact: true }).click();

  // Verify default bookmark note was auto-created and configured on the server.
  let bookmarkId = "";
  await expect
    .poll(async () => {
      const res = await page.request.get("/api/tasks/notes/bookmark");
      const data: BookmarkNoteSettings = await res.json();
      bookmarkId = data.noteId ?? "";
      return bookmarkId;
    })
    .not.toBe("");

  await expect(page.getByText(/已收藏到「收藏」/)).toBeVisible();

  // Bookmark the entire second user message using MessageActions icon button -> prepends at index 0.
  const secondUserMsg = page.locator(
    `[data-clip-run="${secondRun.id}"][data-clip-role="user"]`,
  );
  await secondUserMsg.hover();
  await secondUserMsg
    .getByRole("button", { name: "收藏", exact: true })
    .click();

  await expect
    .poll(async () => {
      const res = await page.request.get(`/api/tasks/notes/${bookmarkId}`);
      const note: TaskNote = await res.json();
      const blocks = (note.content as { content?: unknown[] }).content ?? [];
      return blocks.length;
    })
    .toBe(4);

  const noteAfterTwoRes = await page.request.get(`/api/tasks/notes/${bookmarkId}`);
  const noteAfterTwo: TaskNote = await noteAfterTwoRes.json();
  const blocksAfterTwo = (
    noteAfterTwo.content as { content: Array<{ type: string; content?: unknown[] }> }
  ).content;
  expect(JSON.stringify(blocksAfterTwo[0])).toContain("offline mailbox replay");
  expect(JSON.stringify(blocksAfterTwo[2])).toContain("defer billing migration");

  // Move the second clip to a new topic note using the frontmost toast's "换一篇…" button.
  await page
    .locator('[data-sonner-toast][data-front="true"]')
    .getByRole("button", { name: "换一篇…" })
    .click();
  const moveDialog = page.getByRole("dialog");
  await expect(moveDialog.getByText("移动到其他笔记")).toBeVisible();
  const dialogMetrics = await moveDialog.evaluate((el) => {
    const dialogRect = el.getBoundingClientRect();
    const parts = Array.from(
      el.querySelectorAll("header, [data-slot='dialog-header'], blockquote, form, input, [role='listbox']"),
    );
    const maxChildRight = Math.max(
      ...parts.map((part) => part.getBoundingClientRect().right),
    );
    return {
      dialogWidth: dialogRect.width,
      scrollWidth: el.scrollWidth,
      clientWidth: el.clientWidth,
      maxChildRight,
      dialogRight: dialogRect.right,
    };
  });
  expect(dialogMetrics.scrollWidth).toBeLessThanOrEqual(
    dialogMetrics.clientWidth + 1,
  );
  expect(dialogMetrics.maxChildRight).toBeLessThanOrEqual(
    dialogMetrics.dialogRight + 1,
  );
  expect(dialogMetrics.dialogWidth).toBeLessThanOrEqual(460);
  await moveDialog
    .getByPlaceholder("搜索笔记，或输入标题新建…")
    .fill("Sync Ideas");
  await moveDialog.getByRole("button", { name: "移动", exact: true }).click();
  await expect(moveDialog).toBeHidden();

  // Verify the moved clip now lives in "Sync Ideas" and was removed from the default bookmark note.
  await expect
    .poll(async () => {
      const res = await page.request.get(`/api/tasks/notes/${bookmarkId}`);
      const note: TaskNote = await res.json();
      return ((note.content as { content?: unknown[] }).content ?? []).length;
    })
    .toBe(2);

  const notesRes = await page.request.get("/api/tasks/notes");
  const allNotes: TaskNoteSummary[] = await notesRes.json();
  const syncIdeas = allNotes.find((n) => n.title === "Sync Ideas");
  expect(syncIdeas).toBeTruthy();

  // Open the default bookmark note in Works, verify conversationLink anchor attrs, and click to jump back.
  await page.getByRole("button", { name: "工作", exact: true }).click();
  await page.getByRole("button", { name: "收藏", exact: true }).first().click();

  const sourceLink = page
    .locator(`[data-conversation-link="${firstRun.sessionId}"][data-conversation-run="${firstRun.id}"]`)
    .first();
  await expect(sourceLink).toBeVisible();
  await expect(sourceLink).toHaveAttribute(
    "data-conversation-quote",
    "defer billing migration",
  );

  // Switch away, then verify clicking the source chip returns to the exact message and flashes highlight.
  await sourceLink.locator("button.task-conversation-link").click();
  await expect(firstUserMsg).toBeVisible();
  await expect
    .poll(async () => {
      return page.evaluate((runId) => {
        const hasCssHighlight =
          typeof CSS !== "undefined" &&
          "highlights" in CSS &&
          CSS.highlights.has("conversation-clip-reveal");
        const hasFlashAttr = Boolean(
          document.querySelector(`[data-clip-run="${runId}"][data-clip-flash="true"]`),
        );
        return hasCssHighlight || hasFlashAttr;
      }, firstRun.id);
    })
    .toBe(true);
});
