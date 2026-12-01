import assert from "node:assert/strict";
import test from "node:test";
import {
  extractTaskCardTags,
  extractTaskDetails,
} from "../src/features/tasks/taskDetailSummary.ts";

test("extractTaskDetails prioritizes explicit external meta and appends prose summary", () => {
  const detail = extractTaskDetails(
    {
      record: "external",
      title: "支持工作项详情列",
      project: "Meego",
      reference: "#M-1042",
      kind: "story",
      remote: "open",
      meta: ["需求", "阶段: 开发中", "P0", "经办人: 张三"],
      summary: "## 描述\n补充不同来源工作项的阶段和关键属性展示。",
    },
    {
      contextTag: "Meego",
      kindLabel: "story",
      remoteLabel: "开放",
    },
  );

  assert.deepEqual(detail.chips, ["需求", "阶段: 开发中", "P0"]);
  assert.equal(detail.summary, "补充不同来源工作项的阶段和关键属性展示。");
  assert.match(detail.tooltip, /经办人: 张三/);
  assert.match(detail.tooltip, /补充不同来源工作项的阶段和关键属性展示/);
});

test("extractTaskDetails parses Meego-style markdown KV bullets, pipes, and tables", () => {
  const fromBullets = extractTaskDetails(
    {
      record: "external",
      title: "修复登录回调异常",
      project: "Meego",
      kind: "bug",
      remote: "open",
      summary: [
        "- **阶段**：测试中",
        "- 优先级：P1",
        "- 当前节点：QA验收",
        "- 链接：https://meego.example.com/item/123",
        "- 里程碑：-",
      ].join("\n"),
    },
    { contextTag: "Meego", kindLabel: "缺陷" },
  );

  assert.deepEqual(fromBullets.chips, [
    "阶段: 测试中",
    "优先级: P1",
    "当前节点: QA验收",
    "缺陷",
  ]);
  assert.equal(fromBullets.summary, "");

  const fromPipe = extractTaskDetails(
    {
      record: "external",
      title: "迭代需求",
      project: "Meego",
      summary:
        "阶段: 研发中 | 优先级: P0 | 负责人: 李四\n\n支持看板视图按用户离开状态记住列表或看板。",
    },
    { contextTag: "Meego" },
  );

  assert.deepEqual(fromPipe.chips, [
    "阶段: 研发中",
    "优先级: P0",
    "负责人: 李四",
  ]);
  assert.equal(
    fromPipe.summary,
    "支持看板视图按用户离开状态记住列表或看板。",
  );

  const fromTable = extractTaskDetails(
    {
      record: "external",
      title: "表格属性需求",
      summary: [
        "| 字段 | 值 |",
        "| --- | --- |",
        "| 阶段 | 上线灰度 |",
        "| 业务线 | 核心工作台 |",
      ].join("\n"),
    },
    {},
  );

  assert.deepEqual(fromTable.chips, ["阶段: 上线灰度", "业务线: 核心工作台"]);
});

test("extractTaskDetails handles GitHub PRs, Lark todos, work items, and note tasks", () => {
  const githubPR = extractTaskDetails(
    {
      record: "external",
      title: "Remember board display mode",
      project: "org/lever",
      reference: "#421",
      kind: "pr",
      remote: "merged",
      summary: "### Summary\nPersist board/list display mode per view.",
    },
    { contextTag: "org/lever", kindLabel: "PR", remoteLabel: "已合并" },
  );
  assert.deepEqual(githubPR.chips, ["已合并", "PR"]);
  assert.equal(githubPR.summary, "Persist board/list display mode per view.");

  const larkTodo = extractTaskDetails(
    {
      record: "external",
      title: "版本评审",
      project: "飞书待办",
      kind: "todo",
      remote: "open",
      summary: "确认下周发布清单与回滚方案",
    },
    { contextTag: "飞书待办", kindLabel: "待办", remoteLabel: "开放" },
  );
  assert.deepEqual(larkTodo.chips, []);
  assert.equal(larkTodo.summary, "确认下周发布清单与回滚方案");

  const noteTask = extractTaskDetails(
    {
      record: "note",
      title: "梳理移动端交互",
      project: "Core",
      noteTitle: "Q4 规划",
    },
    { contextTag: "Core" },
  );
  assert.deepEqual(noteTask.chips, ["Q4 规划"]);
  assert.equal(noteTask.summary, "");

  const emptyWorkItem = extractTaskDetails(
    {
      record: "workItem",
      title: "简单待办",
      project: "Core",
    },
    { contextTag: "Core" },
  );
  assert.deepEqual(emptyWorkItem.chips, []);
  assert.equal(emptyWorkItem.summary, "");
  assert.equal(emptyWorkItem.tooltip, "");
});

test("extractTaskCardTags returns only structured chips and skips prose", () => {
  assert.deepEqual(
    extractTaskCardTags(
      {
        record: "external",
        title: "Meego item",
        project: "Meego",
        meta: ["阶段: 开发中", "P0", "负责人: 王五"],
        summary: "Long description text should not appear as card tag.",
      },
      { contextTag: "Meego" },
    ),
    ["阶段: 开发中", "P0"],
  );

  assert.deepEqual(
    extractTaskCardTags({
      record: "workItem",
      title: "Native item",
      body: "Just plain prose description with no key-value metadata.",
    }),
    [],
  );
});
