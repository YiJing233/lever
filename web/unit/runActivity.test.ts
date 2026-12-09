import assert from "node:assert/strict";
import test from "node:test";
import type { Item } from "@/api/types.gen";
import {
  deriveLiveActivity,
  formatToolTarget,
  liveThoughtLine,
  partitionCompletedResponseParts,
  responseParts,
  shouldAutoExpandThinking,
  thoughtSummary,
  toolAction,
} from "../src/features/chat/runActivityLogic.ts";

function item(overrides: Partial<Item> & Pick<Item, "id" | "kind">): Item {
  return {
    title: "",
    text: "",
    status: "completed",
    ...overrides,
  };
}

test("liveThoughtLine extracts headings, latest sections, and CJK/English sentences", () => {
  assert.equal(
    liveThoughtLine(
      'Found the cause: the repo has no commits, so `git worktree add` fails with "invalid reference: main." Now checking the UI.',
    ),
    'Found the cause: the repo has no commits, so git worktree add fails with "invalid reference: main."',
  );
  assert.equal(
    liveThoughtLine("I read ThreadLaunchService.ts — it skips the fetch. Next step."),
    "I read ThreadLaunchService.ts — it skips the fetch.",
  );
  assert.equal(
    liveThoughtLine("**Narrowing dispatch files**\n\nI should check the adapter. Then more."),
    "Narrowing dispatch files",
  );
  assert.equal(
    liveThoughtLine(
      "**Inspecting ACP adapter**\n\nChecking acp.go.\n\n**Designing live thinking row**\n\nUpdating RunActivity.",
    ),
    "Designing live thinking row",
  );
  assert.equal(
    liveThoughtLine(
      "先检查 acp.go 的解析逻辑。\n\n已经定位到问题：RunActivity 只展示单行截断。下一步调整展示逻辑。",
    ),
    "已经定位到问题：RunActivity 只展示单行截断。",
  );
  assert.equal(
    liveThoughtLine("- Checking [the docs](https://x.dev) for **limits**"),
    "Checking the docs for limits",
  );
  assert.equal(
    liveThoughtLine("This is *really* ~~not~~ _fine_ in snake_case_names."),
    "This is really not fine in snake_case_names.",
  );
  assert.equal(liveThoughtLine("   "), "");
});

test("thoughtSummary keeps opening heading or first sentence for settled entries", () => {
  assert.equal(
    thoughtSummary("**Inspecting ACP**\n\nDetails.\n\n**Second step**\n\nMore."),
    "Inspecting ACP",
  );
  assert.equal(
    thoughtSummary("Review the **input**.\n\nCompare the results."),
    "Review the input.",
  );
});

test("formatToolTarget drops generic tool names and preserves concrete targets", () => {
  assert.equal(formatToolTarget({ title: "Read" }, "read"), "");
  assert.equal(formatToolTarget({ title: "Running view_file" }, "read"), "");
  assert.equal(
    formatToolTarget({ title: "internal/provider/acp.go" }, "read"),
    "internal/provider/acp.go",
  );
  assert.equal(
    formatToolTarget({ title: "rg Greeting\n--hidden" }, "search"),
    "rg Greeting",
  );
  assert.equal(
    formatToolTarget({ title: "Inspect workspace" }, "other"),
    "Inspect workspace",
  );
  assert.equal(
    formatToolTarget({ title: "Running html_render" }, "other"),
    "html_render",
  );
  assert.equal(
    formatToolTarget({ title: "Run mcp_example_html_render" }, "other"),
    "mcp_example_html_render",
  );
  assert.equal(formatToolTarget({ title: "Tool call" }, "other"), "");
});

test("shouldAutoExpandThinking only opens Antigravity during pure streaming thought", () => {
  const streamingThought = item({
    id: "r1",
    kind: "reasoning",
    text: "Inspecting files...",
    status: "running",
  });
  const doneThought = { ...streamingThought, status: "completed" };
  const secondStreamingThought = item({
    id: "r2",
    kind: "reasoning",
    text: "Checking edge cases...",
    status: "running",
  });
  const runningTool = item({
    id: "t1",
    kind: "tool",
    title: "internal/provider/acp.go",
    toolAction: "read",
    status: "running",
  });

  assert.equal(
    shouldAutoExpandThinking([streamingThought], {
      autoExpandThinking: true,
      live: true,
      runStatus: "running",
    }),
    true,
  );
  assert.equal(
    shouldAutoExpandThinking([doneThought, secondStreamingThought], {
      autoExpandThinking: true,
      live: true,
      runStatus: "running",
    }),
    true,
  );
  // Codex / non-Antigravity never auto-expands.
  assert.equal(
    shouldAutoExpandThinking([streamingThought], {
      autoExpandThinking: false,
      live: true,
      runStatus: "running",
    }),
    false,
  );
  // Once a tool appears, pure thinking has ended.
  assert.equal(
    shouldAutoExpandThinking([doneThought, runningTool], {
      autoExpandThinking: true,
      live: true,
      runStatus: "running",
    }),
    false,
  );
  // Once reasoning finishes (e.g. launching a subagent or waiting for answer), collapse.
  assert.equal(
    shouldAutoExpandThinking([doneThought], {
      autoExpandThinking: true,
      live: true,
      runStatus: "running",
    }),
    false,
  );
  // Settled / waiting_user never auto-expands.
  assert.equal(
    shouldAutoExpandThinking([streamingThought], {
      autoExpandThinking: true,
      live: false,
      runStatus: "completed",
    }),
    false,
  );
  assert.equal(
    shouldAutoExpandThinking([streamingThought], {
      autoExpandThinking: true,
      live: true,
      runStatus: "waiting_user",
    }),
    false,
  );
});

test("deriveLiveActivity tracks single-line tool, post-tool gap, thinking, and subagent states", () => {
  const thought1 = item({
    id: "r1",
    kind: "reasoning",
    text: "First idea.",
    status: "completed",
  });
  const runningThought = item({
    id: "r2",
    kind: "reasoning",
    text: "**Checking RunActivity**\n\nInspecting layout.",
    status: "running",
  });
  const runningSearch = item({
    id: "t1",
    kind: "tool",
    title: "rg Greeting",
    toolAction: "search",
    status: "running",
  });

  // Active streaming thought provides thoughtLine for collapsed single-line trigger.
  const thinking = deriveLiveActivity([thought1, runningThought], {
    live: true,
    runStatus: "running",
  });
  assert.equal(thinking.mode, "thinking");
  assert.equal(thinking.running, true);
  assert.equal(thinking.thoughtLine, "Checking RunActivity");

  // Active tool takes over the single-line status cleanly.
  const duringTool = deriveLiveActivity([thought1, runningSearch], {
    live: true,
    runStatus: "running",
  });
  assert.equal(duringTool.mode, "active_tool");
  assert.equal(duringTool.running, true);
  assert.equal(duringTool.liveTool?.id, "t1");
  assert.equal(duringTool.thoughtLine, "");

  // Completed tool stays live during the gap before the next step instead of flashing back.
  const doneSearch = { ...runningSearch, status: "completed" };
  const afterTool = deriveLiveActivity([thought1, doneSearch], {
    live: true,
    runStatus: "running",
  });
  assert.equal(afterTool.mode, "completed_tool_live");
  assert.equal(afterTool.running, true);
  assert.equal(afterTool.liveTool?.id, "t1");

  // Failed tool falls back to thinking while the run continues.
  const failedTool = item({
    id: "t2",
    kind: "tool",
    title: "go test",
    toolAction: "command",
    status: "failed",
  });
  const afterFailure = deriveLiveActivity([thought1, failedTool], {
    live: true,
    runStatus: "running",
  });
  assert.equal(afterFailure.mode, "thinking");
  assert.equal(afterFailure.thoughtLine, "");

  // Waiting on running subagents surfaces subagent wait.
  const waitingSubagents = deriveLiveActivity([], {
    live: true,
    runStatus: "running",
    runningSubagents: 2,
  });
  assert.equal(waitingSubagents.mode, "waiting_subagents");
  assert.equal(waitingSubagents.running, true);

  const waitingCommands = deriveLiveActivity([], {
    live: true,
    runStatus: "running",
    runningBackgroundCommands: 1,
  });
  assert.equal(waitingCommands.mode, "waiting_background_commands");
  assert.equal(waitingCommands.running, true);

  // Settled state clears running flags.
  const settled = deriveLiveActivity([thought1, doneSearch], {
    live: false,
    runStatus: "completed",
  });
  assert.equal(settled.mode, "settled");
  assert.equal(settled.running, false);
  assert.equal(settled.thoughtLine, "");
});

test("image generation and image view tools map to dedicated actions and clean targets", () => {
  assert.equal(
    toolAction({ title: "Generate image", toolAction: "image" }),
    "image",
  );
  assert.equal(toolAction({ title: "generate_image" }), "image");
  assert.equal(toolAction({ title: "Image generation" }), "image");
  assert.equal(toolAction({ title: "view_image" }), "read");
  assert.equal(formatToolTarget({ title: "Generate image" }, "image"), "");
  assert.equal(
    formatToolTarget({ title: "Running generate_image" }, "image"),
    "",
  );
  assert.equal(formatToolTarget({ title: "View image" }, "read"), "");

  const live = deriveLiveActivity(
    [
      item({
        id: "img-1",
        kind: "tool",
        title: "Generate image",
        toolAction: "image",
        status: "completed",
      }),
    ],
    { live: false, runStatus: "completed" },
  );
  assert.equal(live.counts.get("image"), 1);
});

test("responseParts keeps question anchors standalone between activity, text, and steered user items", () => {
  const parts = responseParts([
    item({ id: "t1", kind: "tool", title: "Read", status: "completed" }),
    item({ id: "m1", kind: "text", text: "Before question", status: "completed" }),
    item({ id: "q1", kind: "question", status: "completed" }),
    item({ id: "t2", kind: "tool", title: "Edit", status: "completed" }),
    item({ id: "m2", kind: "text", text: "After question", status: "completed" }),
    item({
      id: "u1",
      kind: "user",
      status: "completed",
      message: { id: "u1", input: "Follow-up", attachments: [], createdAt: "2026-11-30T00:00:00Z" },
    }),
  ]);
  assert.equal(parts.length, 6);
  assert.ok(Array.isArray(parts[0]) && parts[0][0].id === "t1");
  assert.ok(!Array.isArray(parts[1]) && parts[1].id === "m1");
  assert.ok(!Array.isArray(parts[2]) && parts[2].kind === "question" && parts[2].id === "q1");
  assert.ok(Array.isArray(parts[3]) && parts[3][0].id === "t2");
  assert.ok(!Array.isArray(parts[4]) && parts[4].id === "m2");
  assert.ok(!Array.isArray(parts[5]) && parts[5].kind === "user" && parts[5].id === "u1");
});

test("partitionCompletedResponseParts keeps phase=final replies visible while folding commentary and tools", () => {
  const fullParts = responseParts([
    item({ id: "c1", kind: "text", phase: "commentary", text: "Checking config..." }),
    item({ id: "t1", kind: "tool", title: "Read Info.plist" }),
    item({ id: "f1", kind: "text", phase: "final", text: "TestFlight checklist" }),
    item({ id: "t2", kind: "tool", title: "Background scan" }),
    item({ id: "f2", kind: "text", phase: "final", text: "Background scan finished." }),
  ]);
  const full = partitionCompletedResponseParts(fullParts, false);
  assert.deepEqual(
    full.visibleParts.map((part) => (Array.isArray(part) ? "activity" : part.id)),
    ["f1", "f2"],
  );
  assert.deepEqual(
    full.workParts.map((part) => (Array.isArray(part) ? part[0].id : part.id)),
    ["c1", "t1", "t2"],
  );

  // Lazy history payload with multiple final replies still yields empty workParts so lazy hydration triggers.
  const lazyParts = responseParts([
    item({ id: "f1", kind: "text", phase: "final", text: "TestFlight checklist" }),
    item({ id: "f2", kind: "text", phase: "final", text: "Background scan finished." }),
  ]);
  const lazy = partitionCompletedResponseParts(lazyParts, false);
  assert.equal(lazy.workParts.length, 0);
  assert.deepEqual(
    lazy.visibleParts.map((part) => (Array.isArray(part) ? "activity" : part.id)),
    ["f1", "f2"],
  );
});
