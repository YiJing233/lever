import assert from "node:assert/strict";
import { test } from "node:test";
import {
  analyzeHastTable,
  computeTableLayout,
  measurePlainCellText,
  type HastLikeNode,
} from "../src/components/ai-elements/table-layout.ts";

function text(value: string): HastLikeNode {
  return { type: "text", value };
}

function el(
  tagName: string,
  children: HastLikeNode[] = [],
  properties: Record<string, unknown> = {},
): HastLikeNode {
  return { type: "element", tagName, properties, children };
}

function tableFromText(headers: string[], rows: string[][]): HastLikeNode {
  return el("table", [
    el("thead", [el("tr", headers.map((cell) => el("th", [text(cell)])))]),
    el(
      "tbody",
      rows.map((row) => el("tr", row.map((cell) => el("td", [text(cell)])))),
    ),
  ]);
}

test("9-column analytical table keeps short columns compact and gives narrative columns readable floor", () => {
  const table = tableFromText(
    [
      "排序",
      "标的（代码）",
      "建议仓位",
      "当前股价 (2026-12-02)",
      "未来3年 PE (26E/27E/28E)",
      "保守合理估值(回报空间)/绝对低估价(到低估变化)",
      "决策",
      "下次财报时间",
      "核心依据与关联趋势信号",
    ],
    [
      [
        "1",
        "腾讯控股 00700.HK",
        "18%",
        "341.20 HKD (-2.51%)",
        "10.2x / 9.8x / 8.8x (26-28E CAGR ~8%)",
        "543 HKD (+59%) / 300 HKD (-12%) 另含 ~1.5%/年分红及 5054亿上市投资垫",
        "重仓买入",
        "2027年3月中下旬 (2026年报)",
        "【信号 2/4/5】现价距52周高点跌46%，FCFE DCF基准 449 HKD（未计5054亿上市投资组合！），保守DCF 297 HKD。Q3广告+19%（AI AdBrain驱动），Q3 FCF转负系算力预付款一次性冲击，剔除后为正；10x PE已定价零增长，赔率极佳。",
      ],
    ],
  );

  const layout = analyzeHastTable(table);
  assert.ok(layout);
  assert.equal(layout.columns.length, 9);

  // Compact columns stay snug while the long narrative column maintains a readable floor.
  assert.ok(layout.columns[0].minWidthEm <= 5.5, `col 0: ${layout.columns[0].minWidthEm}`);
  assert.ok(layout.columns[2].minWidthEm <= 7.0, `col 2: ${layout.columns[2].minWidthEm}`);
  assert.ok(layout.columns[6].minWidthEm <= 7.0, `col 6: ${layout.columns[6].minWidthEm}`);
  assert.ok(
    layout.columns[8].minWidthEm >= 17.0,
    `col 8 minWidthEm should be >= 17em, got ${layout.columns[8].minWidthEm}`,
  );
  assert.ok(
    layout.columns[8].prefWidthEm <= 28.0,
    `col 8 prefWidthEm should cap at 28em, got ${layout.columns[8].prefWidthEm}`,
  );

  // Total minWidth exceeds 800px (~57em) so narrow containers scroll horizontally instead of crushing.
  assert.ok(
    layout.minWidthEm >= 75 && layout.minWidthEm <= 105,
    `total minWidthEm=${layout.minWidthEm}`,
  );

  const weightSum = layout.columns.reduce((sum, col) => sum + col.weight, 0);
  assert.ok(Math.abs(weightSum - 100) < 0.05, `weightSum=${weightSum}`);
});

test("3-column prose comparison table fits inside 800px reading width without forcing horizontal scroll", () => {
  const table = tableFromText(
    ["方案", "优点", "缺点"],
    [
      [
        "纯 CSS",
        "实现非常简洁，无需额外计算，对流式输出和静态渲染天然零开销。",
        "所有列共享相同最小宽度，短列浪费空间，长说明列依然容易在多列时被过度挤压。",
      ],
      [
        "AST 列宽估算",
        "按列内容区分短列、结构化列与长文说明列，兼顾紧凑与可读性，避免过挤或过滚。",
        "需要维护一份轻量纯函数估算逻辑，并在含合并单元格时平滑回退到 CSS 基准。",
      ],
    ],
  );

  const layout = analyzeHastTable(table);
  assert.ok(layout);
  // 800px / 14px ≈ 57.1em; 3-column prose table stays comfortably below that floor.
  assert.ok(
    layout.minWidthEm <= 55,
    `expected 3-col table minWidthEm <= 55em, got ${layout.minWidthEm}`,
  );
  assert.ok(layout.columns[0].minWidthEm < layout.columns[1].minWidthEm);
});

test("2-column compact table stays within the reading column", () => {
  const table = tableFromText(
    ["参数", "默认值"],
    [
      ["timeout", "5000ms"],
      ["retries", "3"],
    ],
  );
  const layout = analyzeHastTable(table);
  assert.ok(layout);
  assert.ok(layout.prefWidthEm < 25);
});

test("very long unbroken URLs do not blow up column minWidth", () => {
  const table = tableFromText(
    ["名称", "链接"],
    [
      [
        "文档",
        "https://example.com/very/long/path/that/has/no/spaces/at/all/and/would/otherwise/stretch/forever/index.html",
      ],
    ],
  );
  const layout = analyzeHastTable(table);
  assert.ok(layout);
  assert.ok(layout.columns[1].minWidthEm <= 18.5);
  assert.ok(layout.columns[1].prefWidthEm <= 28.0);
});

test("ignores hidden KaTeX MathML accessibility trees and respects <br> line breaks", () => {
  const katexCell = el("td", [
    el("span", [
      el("span", [text("x = \\frac{-b \\pm \\sqrt{b^2 - 4ac}}{2a}")], {
        className: ["katex-mathml"],
      }),
      el("span", [text("x = 1")], { className: ["katex-html"] }),
    ], { className: ["katex"] }),
  ]);
  const multilineCell = el("td", [
    text("第一行"),
    el("br"),
    text("第二行"),
  ]);
  const table = el("table", [
    el("thead", [el("tr", [el("th", [text("公式")]), el("th", [text("说明")])])]),
    el("tbody", [el("tr", [katexCell, multilineCell])]),
  ]);

  const layout = analyzeHastTable(table);
  assert.ok(layout);
  // If katex-mathml were counted, col 0 would balloon into a long column.
  assert.ok(
    layout.columns[0].minWidthEm <= 7,
    `katex col should stay compact, got ${layout.columns[0].minWidthEm}`,
  );
  assert.ok(
    layout.columns[1].minWidthEm <= 6,
    `short multiline col should stay compact, got ${layout.columns[1].minWidthEm}`,
  );
});

test("falls back cleanly to null for merged cells, single-column tables, and empty tables", () => {
  const merged = el("table", [
    el("tbody", [
      el("tr", [
        el("td", [text("Merged")], { colSpan: 2 }),
      ]),
      el("tr", [el("td", [text("A")]), el("td", [text("B")])]),
    ]),
  ]);
  assert.equal(analyzeHastTable(merged), null);

  const singleColumn = tableFromText(["Only"], [["Value"]]);
  assert.equal(analyzeHastTable(singleColumn), null);

  const empty = computeTableLayout(
    [measurePlainCellText(""), measurePlainCellText("")],
    [[measurePlainCellText(""), measurePlainCellText("")]],
  );
  assert.equal(empty, null);
});
