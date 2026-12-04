import assert from "node:assert/strict";
import test from "node:test";
import {
  buildClarifyDraftText,
  DEFAULT_AI_TRIAGE_BATCH,
  inferDefaultTriageAgent,
  MAX_AI_TRIAGE_BATCH,
  parseTaskTriageReport,
  selectTriageBatch,
  triageTierTone,
} from "../src/features/tasks/taskAiTriageLogic.ts";

test("parseTaskTriageReport extracts lever-triage block, strips hallucinations, repairs agents, and tracks unclassified", () => {
  const md = [
    "### 分诊摘要",
    "- #1 低风险",
    "```lever-triage",
    JSON.stringify({
      version: 1,
      items: [
        { taskId: "t1", action: "enqueue", reason: "  Single-file   fix ", recommendedAgentId: "ag-web" },
        { taskId: "t2", action: "review", reason: "Auth change", recommendedAgentId: "ghost", verifyHint: "Check JWT" },
        { taskId: "t3", action: "clarify", reason: "Missing spec", questions: ["Auto queue?", ""] },
        { taskId: "t999", action: "defer", reason: "Hallucinated" },
      ],
    }),
    "```",
  ].join("\n");

  const result = parseTaskTriageReport(
    md,
    ["t1", "t2", "t3", "t4"],
    new Set(["ag-core", "ag-web"]),
    "ag-core",
  );
  assert.equal(result.fallback, false);
  assert.equal(result.items.length, 3);
  assert.equal(result.items[0].reason, "Single-file fix");
  assert.equal(result.items[0].recommendedAgentId, "ag-web");
  assert.equal(result.items[1].recommendedAgentId, "ag-core");
  assert.equal(result.items[1].verifyHint, "Check JWT");
  assert.deepEqual(result.items[2].questions, ["Auto queue?"]);
  assert.deepEqual(result.unclassifiedIds, ["t4"]);
});

test("parseTaskTriageReport prefers last valid block, handles 4-backtick fences, and falls back to json fence", () => {
  const multi = [
    "```lever-triage",
    "{invalid",
    "```",
    "````lever-triage",
    '{"version":1,"items":[{"taskId":"t1","action":"defer","reason":"see ```code```","duplicateOf":"#12"}]}',
    "````",
  ].join("\n");
  const r1 = parseTaskTriageReport(multi, ["t1"], new Set(["ag-1"]), "ag-1");
  assert.equal(r1.fallback, false);
  assert.equal(r1.items[0].duplicateOf, "#12");

  const jsonOnly = 'Text\n```json\n{"version":1,"items":[{"taskId":"t2","action":"enqueue","reason":"ok"}]}\n```';
  const r2 = parseTaskTriageReport(jsonOnly, ["t2"], new Set(["ag-1"]), "ag-1");
  assert.equal(r2.fallback, false);
  assert.equal(r2.items[0].taskId, "t2");
});

test("parseTaskTriageReport degrades cleanly on truncated, malformed, or pure markdown output", () => {
  for (const sample of [
    "",
    "Only markdown summary here.",
    '```lever-triage\n{"version":1,"items":[{"taskId":"t1","action":"enq',
    '```lever-triage\n{"version":1,"items":[{"taskId":"other","action":"enqueue","reason":"x"}]}\n```',
  ]) {
    const res = parseTaskTriageReport(sample, ["t1"], new Set(["ag-1"]), "ag-1");
    assert.equal(res.fallback, true);
    assert.deepEqual(res.items, []);
  }
});

test("inferDefaultTriageAgent honors assigned majority, project/scope match, recent execution, last choice, and single agent", () => {
  const agents = [
    { id: "ag-go", name: "Go", profile: { roots: [{ path: "/workspace/lever" }] } },
    { id: "ag-web", name: "Web", profile: { projectId: "proj-web", roots: [{ path: "/workspace/frontend" }] } },
    { id: "ag-arch", name: "Old", archived: true, profile: { roots: [{ path: "/workspace/lever" }] } },
  ];
  const projects = [{ id: "proj-web", name: "acme/web-portal" }];

  // 1. Assigned majority (ignores archived)
  assert.deepEqual(
    inferDefaultTriageAgent({
      tasks: [{ agentId: "ag-arch" }, { agentId: "ag-web" }, { agentId: "ag-web" }],
      agents,
    }),
    { agentId: "ag-web", reason: "assigned" },
  );

  // 2a. Scope basename match against owner/repo
  assert.deepEqual(
    inferDefaultTriageAgent({
      tasks: [{ project: "org/lever" }, { project: "org/lever" }],
      agents,
    }),
    { agentId: "ag-go", reason: "project", matchedLabel: "lever" },
  );

  // 2b. Bound Project.name match
  assert.deepEqual(
    inferDefaultTriageAgent({
      tasks: [{ project: "acme/web-portal" }],
      agents,
      projects,
    }),
    { agentId: "ag-web", reason: "project", matchedLabel: "acme/web-portal" },
  );

  // 3. Recent matching execution
  assert.deepEqual(
    inferDefaultTriageAgent({
      tasks: [{ project: "unmatched/repo" }],
      agents,
      executions: [
        { agentId: "ag-go", taskId: "a", activityAt: "2026-12-01T10:00:00Z" },
        { agentId: "ag-web", taskId: "b", activityAt: "2026-12-04T10:00:00Z" },
      ],
    }),
    { agentId: "ag-web", reason: "recent", matchedLabel: "unmatched/repo" },
  );

  // 4. Last choice fallback
  assert.deepEqual(
    inferDefaultTriageAgent({ tasks: [{}], agents, lastAgentId: "ag-web" }),
    { agentId: "ag-web", reason: "last" },
  );

  // 5. Sole active agent
  assert.deepEqual(
    inferDefaultTriageAgent({ tasks: [{}], agents: [agents[0]] }),
    { agentId: "ag-go", reason: "single" },
  );
});

test("selectTriageBatch deduplicates, filters closed/done/automation, and caps at default/max limits", () => {
  const raw = Array.from({ length: 35 }, (_, i) => ({
    id: `t-${i}`,
    record: i === 0 ? "automation" : "external",
    status: i === 1 ? "done" : i === 2 ? "closed" : "unconfirmed",
  }));
  raw.push({ id: "t-3", record: "external", status: "unconfirmed" }); // duplicate

  const def = selectTriageBatch(raw);
  assert.equal(def.batch.length, DEFAULT_AI_TRIAGE_BATCH);
  assert.equal(def.totalCandidates, 32);
  assert.equal(def.truncatedCount, 12);

  const hard = selectTriageBatch(raw, 999);
  assert.equal(hard.batch.length, MAX_AI_TRIAGE_BATCH);
  assert.equal(hard.truncatedCount, 2);
});

test("buildClarifyDraftText and triageTierTone produce concise localized output", () => {
  const zh = buildClarifyDraftText(
    { title: "自动路由任务", project: "lever", reference: "#418" },
    ["是否自动入队？"],
    "zh-CN",
  );
  assert.match(zh, /自动路由任务 \(lever #418\)/);
  assert.match(zh, /- 是否自动入队？/);

  const en = buildClarifyDraftText(
    { title: "Auto-route tasks", reference: "#418" },
    ["Auto queue?"],
    "en-US",
  );
  assert.match(en, /do not edit files yet/);
  assert.match(en, /- Auto queue\?/);

  assert.equal(triageTierTone("sandbox_readonly"), "positive");
  assert.equal(triageTierTone("plan_readonly"), "positive");
  assert.equal(triageTierTone("ask_fallback"), "attention");
  assert.equal(triageTierTone("unverified"), "danger");
});
