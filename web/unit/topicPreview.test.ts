import assert from "node:assert/strict";
import { test } from "node:test";
import type { Run } from "../src/api/types.gen.ts";
import {
  TOPIC_PREVIEW_MAX_ITEMS,
  buildTopicPreview,
  formatTopicPreviewText,
} from "../src/features/chat/topicPreview.ts";

function makeRun(
  id: string,
  sequence: number,
  input: string,
  reply?: string,
  overrides: Partial<Run> = {},
): Run {
  return {
    id,
    chatId: "chat-1",
    sessionId: "topic-1",
    agentId: "agent-1",
    sequence,
    status: "completed",
    input,
    attachments: [],
    items: reply
      ? [{ id: `${id}-text`, kind: "text", text: reply, status: "completed" }]
      : [],
    createdAt: "2026-12-02T00:00:00Z",
    ...overrides,
  } as Run;
}

test("formatTopicPreviewText strips markdown and citation/visualize markers while preserving identifiers and URLs", () => {
  assert.equal(
    formatTopicPreviewText(
      "是的，**它早就挂了**，而且已经变成了一个“僵尸运行态”——进程句柄还在但 `ctx.Done()` 没被消费。",
    ),
    "是的，它早就挂了，而且已经变成了一个“僵尸运行态”——进程句柄还在但 ctx.Done() 没被消费。",
  );

  assert.equal(
    formatTopicPreviewText(
      [
        "## 根因",
        "- 文件 `apps/eagleye/v2/src/page/arbitration/strategy.tsx` 拼接了前缀",
        "- 分支 `fix/eagleye_gradient_action` · [MR !676](https://code.byted.org/rmc-fe/data-monorepo/merge_requests/676)",
        "```bash",
        "pnpm test:unit",
        "```",
      ].join("\n"),
    ),
    "根因 文件 apps/eagleye/v2/src/page/arbitration/strategy.tsx 拼接了前缀 分支 fix/eagleye_gradient_action · MR !676 pnpm test:unit",
  );

  assert.equal(
    formatTopicPreviewText(
      "查看 https://code.byted.org/rmc-fe/data-monorepo/merge_requests/676 与 session_runtime \uE200cite\uE202turn1search0\uE201",
    ),
    "查看 https://code.byted.org/rmc-fe/data-monorepo/merge_requests/676 与 session_runtime",
  );

  assert.equal(
    formatTopicPreviewText(
      '结果如下：\n\uE200visualize\uE202{"path":"/tmp/chart.html","title":"延迟分布图"}\uE201',
    ),
    "结果如下： 延迟分布图",
  );
});

test("buildTopicPreview shows up to 5 items with no earlier hint when within limit", () => {
  const root = makeRun("r0", 1, "起始问题", "收到，开始排查。");
  const r1 = makeRun("r1", 2, "而且还停止不了", "是的，**已经挂了**。");
  const r2 = makeRun("r2", 3, "代码修复一下", "修好了。");

  const result = buildTopicPreview({
    root,
    runs: [root, r1, r2],
    replyCount: 2,
    previewLoaded: true,
  });

  assert.equal(result.items.length, TOPIC_PREVIEW_MAX_ITEMS);
  assert.deepEqual(
    result.items.map((item) => [item.user, item.text]),
    [
      [false, "收到，开始排查。"],
      [true, "而且还停止不了"],
      [false, "是的，已经挂了。"],
      [true, "代码修复一下"],
      [false, "修好了。"],
    ],
  );
  assert.equal(result.hasEarlier, false);
  assert.equal(result.hiddenCount, 0);
});

test("buildTopicPreview reports exact hiddenCount when all runs are loaded", () => {
  const root = makeRun("r0", 1, "起始问题", "第一条回复");
  const r1 = makeRun("r1", 2, "追问 1", "回复 1");
  const r2 = makeRun("r2", 3, "追问 2", "回复 2");
  const r3 = makeRun("r3", 4, "追问 3", "回复 3");

  const result = buildTopicPreview({
    root,
    runs: [root, r1, r2, r3],
    replyCount: 3,
    previewLoaded: true,
  });

  assert.equal(result.items.length, 5);
  assert.equal(result.hasEarlier, true);
  assert.equal(result.hiddenCount, 2);
  assert.deepEqual(
    result.items.map((item) => item.text),
    ["回复 1", "追问 2", "回复 2", "追问 3", "回复 3"],
  );
});

test("buildTopicPreview omits exact count and avoids stitching root when older runs are unfetched", () => {
  const root = makeRun("r0", 1, "起始问题", "不应该拼进最新窗口的根回复");
  const r37 = makeRun("r37", 38, "第 37 次补充", "");
  const r38 = makeRun("r38", 39, "第 38 次补充", "");
  const r39 = makeRun("r39", 40, "第 39 次补充", "");
  const r40 = makeRun("r40", 41, "第 40 次补充", "");
  const r41 = makeRun("r41", 42, "第 41 次补充", "最新回复");

  const result = buildTopicPreview({
    root,
    runs: [root, r37, r38, r39, r40, r41],
    replyCount: 41,
    previewLoaded: true,
  });

  assert.equal(result.items.length, 5);
  assert.equal(result.hasEarlier, true);
  assert.equal(result.hiddenCount, undefined);
  assert.equal(
    result.items.some((item) => item.text.includes("根回复")),
    false,
  );
  assert.deepEqual(
    result.items.map((item) => item.text),
    ["第 38 次补充", "第 39 次补充", "第 40 次补充", "第 41 次补充", "最新回复"],
  );
});

test("buildTopicPreview does not flash earlier hint before preview query loads", () => {
  const root = makeRun("r0", 1, "起始问题", "正在处理");

  const result = buildTopicPreview({
    root,
    runs: [root],
    replyCount: 1,
    previewLoaded: false,
  });

  assert.equal(result.items.length, 1);
  assert.equal(result.hasEarlier, false);
  assert.equal(result.hiddenCount, 0);
});
