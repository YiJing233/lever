import assert from "node:assert/strict";
import { test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  defaultRehypePlugins,
  Streamdown,
  type StreamdownProps,
} from "streamdown";
import {
  markdownMath,
  normalizeMarkdownMath,
} from "../src/components/ai-elements/markdown-math.ts";
import {
  defaultMarkdownRemarkPlugins,
  markdownCjkPlugin,
} from "../src/components/ai-elements/markdown-plugins.ts";
import {
  CITATION_SENTINEL_END,
  CITATION_SENTINEL_START,
} from "../src/features/chat/chatCitations.ts";
import { preservePromptWhitespace } from "../src/features/chat/prompt.ts";

function renderMarkdown(
  source: string,
  {
    mode = "streaming",
    running = false,
    remarkPlugins = defaultMarkdownRemarkPlugins,
    rehypePlugins = [defaultRehypePlugins.raw, defaultRehypePlugins.sanitize],
  }: {
    mode?: "static" | "streaming";
    running?: boolean;
    remarkPlugins?: StreamdownProps["remarkPlugins"];
    rehypePlugins?: StreamdownProps["rehypePlugins"];
  } = {},
) {
  return renderToStaticMarkup(
    createElement(
      Streamdown,
      {
        plugins: { cjk: markdownCjkPlugin, math: markdownMath },
        mode,
        isAnimating: running,
        parseIncompleteMarkdown: running,
        remarkPlugins,
        rehypePlugins,
        components: {
          code: ({ children, className }) =>
            createElement(
              "div",
              { "data-code-snippet": className ?? "" },
              String(children ?? ""),
            ),
        },
      },
      normalizeMarkdownMath(source),
    ),
  );
}

test("renders standalone single-line $$...$$ as centered display math", () => {
  const source = String.raw`$$\text{Heat} = \exp\left(-\frac{\text{now} - \text{last\_used\_at}}{\text{stability\_hours}}\right)$$`;
  const normalized = normalizeMarkdownMath(source);
  assert.equal(
    normalized,
    "$$\n\\text{Heat} = \\exp\\left(-\\frac{\\text{now} - \\text{last\\_used\\_at}}{\\text{stability\\_hours}}\\right)\n$$",
  );

  const html = renderMarkdown(source);
  assert.match(html, /class="katex-display"/);
  assert.match(html, /class="katex"/);
  assert.doesNotMatch(html, /katex-error/);
  assert.match(html, /last_used_at/);
  assert.match(html, /stability_hours/);
  assert.doesNotMatch(html, /data-code-snippet/);
});

test("renders multi-line $$ blocks including inline opening/closing delimiters", () => {
  const source = [
    String.raw`$$\begin{aligned}`,
    String.raw`a &= b + c \\`,
    String.raw`d &= e + f`,
    String.raw`\end{aligned}$$`,
  ].join("\n");

  const html = renderMarkdown(source);
  assert.match(html, /class="katex-display"/);
  assert.doesNotMatch(html, /katex-error/);
});

test("renders single-dollar inline math with CJK, punctuation, operators, and escaped dollars", () => {
  const cases = [
    String.raw`当$x > 0$且$y \le 1$时，复杂度为 $O(n \log n)$。`,
    String.raw`Check $a < b$ and $a_1 + a_2 = b_1$ and **$x^2$**.`,
    String.raw`Total: $\$5 + \$3 = \$8$ in LaTeX.`,
    String.raw`Value $k$-means and $x$(可选) and $a\$$.`,
  ];

  for (const source of cases) {
    const html = renderMarkdown(source);
    assert.match(html, /class="katex"/, `expected katex for: ${source}`);
    assert.doesNotMatch(
      html,
      /katex-display/,
      `expected inline math for: ${source}`,
    );
    assert.doesNotMatch(html, /katex-error/, `unexpected error for: ${source}`);
  }
});

test("preserves currency amounts, shell variables, and skill names without false math", () => {
  const cases = [
    "It costs $5 or $10.",
    "Compare $100 and $200 in the report.",
    "Range is $5-$10 and ($100) to ($200) or [$10,$20].",
    "Run echo $HOME and $PATH or $HOME/$USER.",
    'Use "$foo","$bar" and s/$old/$new/g in scripts.',
    "Paths like ${FOO}/${BAR} and $(cmd1)/$(cmd2) stay plain.",
    "Skills $ui and $git are enabled.",
    "Escaped \\$5 and \\$10 stay plain.",
    "Line 1 costs $5\nLine 2 costs $10",
  ];

  for (const source of cases) {
    const normalized = normalizeMarkdownMath(source);
    assert.equal(normalized, source, `should not modify: ${source}`);
    const html = renderMarkdown(source);
    assert.doesNotMatch(html, /class="katex"/, `false math for: ${source}`);
  }
});

test("handles mixed currency or shell variables with real inline math on the same line", () => {
  const cases = [
    "It costs $5 and $10, and the formula is $x + y$.",
    "Range $5-$10 with decay $e^{-t}$.",
    "Path $HOME/$USER uses $O(n)$ memory.",
    "Config ${A}/${B} sets $\\alpha = 0.5$.",
    "价格$5（$\\alpha$）和$x > 0$。",
  ];

  for (const source of cases) {
    const html = renderMarkdown(source);
    assert.match(html, /class="katex"/, `expected real math in: ${source}`);
    assert.doesNotMatch(html, /katex-error/, `unexpected error in: ${source}`);
  }
  assert.match(
    normalizeMarkdownMath("It costs $5 and $10, and the formula is $x + y$."),
    /\$5 and \$10, and the formula is \$\$x \+ y\$\$\./,
  );
});

test("renders LaTeX \\[...\\] and \\(...\\) delimiters while preserving escaped Markdown punctuation", () => {
  const multiline = [
    String.raw`\[`,
    String.raw`\text{Heat} = \exp\left(-\frac{t}{\tau}\right)`,
    String.raw`\]`,
  ].join("\n");
  assert.match(renderMarkdown(multiline), /class="katex-display"/);

  const singleLineDisplay = String.raw`\[\text{Heat} = \exp(-t / \tau)\]`;
  assert.match(renderMarkdown(singleLineDisplay), /class="katex-display"/);

  const inline = String.raw`When \(x > 0\), complexity is \(O(n \log n)\) for \(n - 1\) items and \(x\).`;
  const inlineHtml = renderMarkdown(inline);
  assert.match(inlineHtml, /class="katex"/);
  assert.doesNotMatch(inlineHtml, /katex-display/);
  assert.doesNotMatch(inlineHtml, /katex-error/);

  const nonMath = [
    String.raw`Usage: cmd \[options\] and \[TODO\] and \[1\] and \[a-z\].`,
    String.raw`See \[docs\](https://example.com) and func\(arg\).`,
    String.raw`This is \(optional\) or \(read-only\) or \(and/or\) or \(1-2 weeks\).`,
    String.raw`Literal \\(x + y\\) with escaped backslashes.`,
  ];
  for (const source of nonMath) {
    assert.equal(
      normalizeMarkdownMath(source),
      source,
      `should keep escaped punctuation: ${source}`,
    );
    assert.doesNotMatch(renderMarkdown(source), /class="katex"/);
  }
});

test("skips math normalization inside fenced code, inline code, indented code, and HTML code/pre", () => {
  const source = [
    "Inline `$x + y$` and `$$a = b$$` and `\\[c = d\\]`.",
    "",
    "```latex",
    String.raw`$$\text{Heat} = \exp(-t)$$`,
    "$x + y$",
    "```",
    "",
    "~~~md",
    "$$a = 1$$",
    "~~~",
    "",
    "    $$indented = 1$$",
    "",
    "<pre>$$raw = 1$$</pre> and <code>$raw$</code>",
  ].join("\n");

  assert.equal(normalizeMarkdownMath(source), source);
  const html = renderMarkdown(source);
  assert.doesNotMatch(html, /class="katex"/);
  assert.match(html, /data-code-snippet="language-latex"/);
});

test("supports display and inline math in blockquotes, lists, tables, and fenced math blocks", () => {
  const blockquote = "> $$E = mc^2$$";
  assert.match(
    renderMarkdown(blockquote),
    /<blockquote[\s\S]*class="katex-display"/,
  );

  const list = "- Formula:\n  $$E = mc^2$$\n- Inline: $a + b$";
  const listHtml = renderMarkdown(list);
  assert.match(listHtml, /<li[\s\S]*class="katex-display"/);
  assert.match(listHtml, /class="katex"/);

  const table = [
    "| Metric | Formula |",
    "| --- | --- |",
    String.raw`| Heat | $\exp(-t/\tau)$ |`,
    String.raw`| Energy | \[E = mc^2\] |`,
  ].join("\n");
  const tableHtml = renderMarkdown(table);
  assert.match(tableHtml, /<table[\s\S]*<td[\s\S]*class="katex"/);
  assert.doesNotMatch(tableHtml, /class="katex-display"/);

  const fencedMath = "```math\n\\frac{1}{2}\n```";
  assert.match(renderMarkdown(fencedMath), /class="katex-display"/);
});

test("handles streaming incomplete math, invalid LaTeX, citations, and prompt plugins cleanly", () => {
  // Incomplete streaming block does not crash or swallow trailing content.
  const streamingIncomplete = String.raw`$$\text{Heat} = \exp\left(-\frac{t`;
  const streamingHtml = renderMarkdown(streamingIncomplete, {
    mode: "streaming",
    running: true,
  });
  assert.ok(streamingHtml.length > 0);

  // Stray \[ before a code fence does not swallow the code fence.
  const strayBracket =
    "Text with \\[unclosed\n\n```js\nconst a = [1]; // \\]\n```";
  assert.equal(normalizeMarkdownMath(strayBracket), strayBracket);

  // Standalone display math followed by a citation sentinel keeps the sentinel outside the closing fence.
  const withCitation = `$$E = mc^2$$${CITATION_SENTINEL_START}0${CITATION_SENTINEL_END}`;
  assert.equal(
    normalizeMarkdownMath(withCitation),
    `$$\nE = mc^2\n$$\n${CITATION_SENTINEL_START}0${CITATION_SENTINEL_END}`,
  );

  // Prompt remarkPlugins (preservePromptWhitespace) still render LaTeX cleanly.
  const promptHtml = renderMarkdown("Compute $x^2 + y^2$\n$$z = 1$$", {
    mode: "static",
    remarkPlugins: [...defaultMarkdownRemarkPlugins, preservePromptWhitespace],
  });
  assert.match(promptHtml, /class="katex"/);
  assert.match(promptHtml, /class="katex-display"/);
});

test("keeps single tildes literal in paths and ranges while rendering double-tilde strikethrough", () => {
  const literalCases = [
    "我有 p8 key /Library/Mobile Documents/iCloud~md~obsidian/Documents/Notes/data/LeverA",
    "大概 10~20 分钟，或者 30~40 分钟",
    "这是 ~单波浪线~ 和中文~（不该删）~测试",
  ];
  for (const source of literalCases) {
    for (const opts of [
      { mode: "static" as const, running: false },
      { mode: "streaming" as const, running: true },
    ]) {
      const html = renderMarkdown(source, opts);
      assert.doesNotMatch(html, /<del\b/, `unexpected <del> for ${source}`);
      assert.ok(html.includes(source), `expected literal text in ${html}`);
    }
  }

  const strikeHtml = renderMarkdown(
    "这是 ~~真删除线~~，以及中文~~（带括号的删除线）~~和~~删除线。~~后面紧跟汉字",
    { mode: "static", running: false },
  );
  assert.match(strikeHtml, /<del>真删除线<\/del>/);
  assert.match(strikeHtml, /<del>（带括号的删除线）<\/del>/);
  assert.match(strikeHtml, /<del>删除线。<\/del>/);
});
