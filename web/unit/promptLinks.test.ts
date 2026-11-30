import assert from "node:assert/strict";
import { test } from "node:test";
import { getExtensionField, getSchema, resolveExtensions } from "@tiptap/core";
import { history, undo } from "@tiptap/pm/history";
import { EditorState, TextSelection, type Plugin } from "@tiptap/pm/state";
import {
  markdownPrompt,
  promptExtensions,
  serializePrompt,
} from "../src/features/chat/prompt.ts";
import {
  findAutoLinks,
  isAutoLinkUrl,
} from "../src/features/chat/promptLinks.ts";

function createLinkTestEditor(extraPlugins: Plugin[] = []) {
  const schema = getSchema(promptExtensions);
  const resolved = resolveExtensions(promptExtensions);
  const linkExt = resolved.find((extension) => extension.name === "link");
  assert.ok(linkExt, "link extension should be present");
  const addPlugins = getExtensionField<() => Plugin[]>(
    linkExt,
    "addProseMirrorPlugins",
    {
      name: linkExt.name,
      options: linkExt.options,
      storage: {},
      editor: { view: { dom: {} }, commands: {} },
      type: schema.marks.link,
    },
  );
  const plugins = addPlugins ? addPlugins() : [];
  const state = EditorState.create({
    schema,
    plugins: [...extraPlugins, ...plugins],
  });
  return { schema, plugins, state };
}

function paragraphLinks(state: EditorState) {
  const links: { text: string; href: string }[] = [];
  state.doc.descendants((node) => {
    if (!node.isText) return;
    const mark = node.marks.find((item) => item.type.name === "link");
    if (mark) links.push({ text: node.text ?? "", href: mark.attrs.href });
  });
  return links;
}

test("findAutoLinks only recognizes explicit http(s) URLs with clean boundaries", () => {
  for (const plain of [
    "我希望把 denova-ai.com 的",
    "我希望把denova-ai.com",
    "denova-ai.com",
    "www.denova-ai.com",
    "README.md",
    "main.py",
    "deploy.sh",
    "src/lib.rs",
    "user.id",
    "window.open",
    "arr.map",
    "archive.zip",
    "a@example.com",
    "git@example.com:org/repo.git",
    "foohttps://denova-ai.com",
    "https://",
    "https://host",
    "https://example.com:99999",
    "https://1.2.3.999",
    "https://example..com",
  ]) {
    assert.deepEqual(findAutoLinks(plain), [], `expected no links in ${plain}`);
    assert.equal(isAutoLinkUrl(plain), false);
  }

  const cases: [string, string[]][] = [
    ["https://denova-ai.com", ["https://denova-ai.com"]],
    ["http://localhost:3000/api", ["http://localhost:3000/api"]],
    ["http://127.0.0.1:8080/test", ["http://127.0.0.1:8080/test"]],
    ["http://[::1]:8080/test", ["http://[::1]:8080/test"]],
    [
      "http://name@localhost:4789/api/runs",
      ["http://name@localhost:4789/api/runs"],
    ],
    ["http://go/design", ["http://go/design"]],
    ["打开https://denova-ai.com的首页", ["https://denova-ai.com"]],
    ["（https://denova-ai.com）", ["https://denova-ai.com"]],
    ["【https://denova-ai.com/path?a=1】", ["https://denova-ai.com/path?a=1"]],
    ["看下https://denova-ai.com，这里有问题", ["https://denova-ai.com"]],
    ["看下https://denova-ai.com。", ["https://denova-ai.com"]],
    [
      "https://zh.wikipedia.org/wiki/人工智能。",
      ["https://zh.wikipedia.org/wiki/人工智能"],
    ],
    [
      "(https://en.wikipedia.org/wiki/Foo_(bar)).",
      ["https://en.wikipedia.org/wiki/Foo_(bar)"],
    ],
    ["**https://denova-ai.com**", ["https://denova-ai.com"]],
    [
      "看 https://a.test 和 https://b.test/p?x=1&y=2!",
      ["https://a.test", "https://b.test/p?x=1&y=2"],
    ],
  ];

  for (const [input, expected] of cases) {
    assert.deepEqual(
      findAutoLinks(input).map((match) => match.value),
      expected,
      `unexpected matches for ${input}`,
    );
  }

  assert.equal(isAutoLinkUrl("https://denova-ai.com"), true);
  assert.equal(isAutoLinkUrl("https://denova-ai.com的"), false);
  assert.equal(isAutoLinkUrl("https://denova-ai.com，看看"), false);
});

test("markdownPrompt keeps bare domains plain and isolates Chinese around pasted URLs", () => {
  for (const plain of [
    "我希望把 denova-ai.com 的",
    "我希望把denova-ai.com的",
    "README.md main.py deploy.sh user.id window.open",
    "www.denova-ai.com",
    "git@example.com:org/repo.git",
  ]) {
    const doc = markdownPrompt(plain);
    assert.equal(
      doc.content?.[0].content?.some((node) =>
        node.marks?.some((mark) => mark.type === "link"),
      ),
      false,
      `expected no link marks in ${plain}`,
    );
  }

  const cjkWrapped = markdownPrompt(
    "打开https://denova-ai.com的首页，参考（https://zh.wikipedia.org/wiki/人工智能）",
  );
  assert.deepEqual(cjkWrapped.content?.[0].content, [
    { type: "text", text: "打开" },
    {
      type: "text",
      text: "https://denova-ai.com",
      marks: [
        {
          type: "link",
          attrs: { href: "https://denova-ai.com", title: null },
        },
      ],
    },
    { type: "text", text: "的首页，参考（" },
    {
      type: "text",
      text: "https://zh.wikipedia.org/wiki/人工智能",
      marks: [
        {
          type: "link",
          attrs: {
            href: "https://zh.wikipedia.org/wiki/人工智能",
            title: null,
          },
        },
      ],
    },
    { type: "text", text: "）" },
  ]);

  const explicit = markdownPrompt(
    "[飞书文档](https://example.test/doc) <https://example.test/a> <mailto:a@example.com>",
  );
  const hrefs = explicit.content?.[0].content
    ?.map((node) => node.marks?.find((m) => m.type === "link")?.attrs?.href)
    .filter(Boolean);
  assert.deepEqual(hrefs, [
    "https://example.test/doc",
    "https://example.test/a",
    "mailto:a@example.com",
  ]);
});

test("prompt link mark is non-inclusive and replaces Tiptap's default autolink plugin", () => {
  const { schema, plugins } = createLinkTestEditor();
  assert.equal(schema.marks.link.spec.inclusive, false);
  const autolinkPlugins = plugins.filter((plugin) =>
    (plugin as { key?: string }).key?.startsWith("autolink"),
  );
  assert.equal(autolinkPlugins.length, 1);
});

test("typing bare domains, filenames, or code expressions never creates links", () => {
  let { state } = createLinkTestEditor();
  for (const chunk of [
    "我希望把 ",
    "denova-ai.com",
    " ",
    "的 ",
    "我希望把denova-ai.com",
    " ",
    "README.md",
    " ",
    "main.py",
    " ",
    "user.id",
    " ",
    "window.open",
    " ",
  ]) {
    state = state.apply(state.tr.insertText(chunk));
  }
  assert.deepEqual(paragraphLinks(state), []);
  assert.equal(
    serializePrompt(state.doc.toJSON()).text,
    "我希望把 denova-ai.com 的 我希望把denova-ai.com README.md main.py user.id window.open ",
  );
});

test("typing explicit URLs handles incremental dots, Chinese boundaries, and block splits", () => {
  let { state } = createLinkTestEditor();
  for (const ch of "打开https://a.b.com ") {
    state = state.apply(state.tr.insertText(ch));
  }
  assert.deepEqual(paragraphLinks(state), [
    { text: "https://a.b.com", href: "https://a.b.com" },
  ]);

  let { state: imeState } = createLinkTestEditor();
  imeState = imeState.apply(imeState.tr.insertText("打开https://denova-ai.com"));
  assert.deepEqual(paragraphLinks(imeState), []);
  imeState = imeState.apply(imeState.tr.insertText("的"));
  assert.deepEqual(paragraphLinks(imeState), [
    { text: "https://denova-ai.com", href: "https://denova-ai.com" },
  ]);

  let { state: wikiState } = createLinkTestEditor();
  wikiState = wikiState.apply(
    wikiState.tr.insertText("（https://zh.wikipedia.org/wiki/人工"),
  );
  assert.deepEqual(paragraphLinks(wikiState), []);
  wikiState = wikiState.apply(wikiState.tr.insertText("智能"));
  assert.deepEqual(paragraphLinks(wikiState), []);
  wikiState = wikiState.apply(wikiState.tr.insertText("）"));
  assert.deepEqual(paragraphLinks(wikiState), [
    {
      text: "https://zh.wikipedia.org/wiki/人工智能",
      href: "https://zh.wikipedia.org/wiki/人工智能",
    },
  ]);

  let { state: splitState } = createLinkTestEditor();
  splitState = splitState.apply(
    splitState.tr.insertText("https://denova-ai.com"),
  );
  assert.deepEqual(paragraphLinks(splitState), []);
  splitState = splitState.apply(splitState.tr.split(splitState.selection.from));
  assert.deepEqual(paragraphLinks(splitState), [
    { text: "https://denova-ai.com", href: "https://denova-ai.com" },
  ]);
});

test("typing immediately before or after an existing link never extends the link mark", () => {
  let { state } = createLinkTestEditor();
  state = state.apply(state.tr.insertText("https://denova-ai.com"));
  state = state.apply(state.tr.insertText(" "));
  state = state.apply(state.tr.insertText("的"));

  // Move to the very beginning of the paragraph and prepend Chinese text + space.
  state = state.apply(state.tr.setSelection(TextSelection.create(state.doc, 1)));
  state = state.apply(state.tr.insertText("我希望把 "));

  // Move immediately after the link (before the space) and type Chinese text.
  const linkEnd = 1 + "我希望把 https://denova-ai.com".length;
  state = state.apply(
    state.tr.setSelection(TextSelection.create(state.doc, linkEnd)),
  );
  state = state.apply(state.tr.insertText("页面"));

  assert.equal(state.doc.textContent, "我希望把 https://denova-ai.com页面 的");
  assert.deepEqual(paragraphLinks(state), [
    { text: "https://denova-ai.com", href: "https://denova-ai.com" },
  ]);
});

test("autolink respects code, undo, manual unlink, preventAutolink, and preventUpdate", () => {
  // Inline code and code blocks are never auto-linked.
  let { state, schema } = createLinkTestEditor();
  state = state.apply(
    state.tr
      .insertText("https://denova-ai.com")
      .addMark(1, 22, schema.marks.code.create()),
  );
  state = state.apply(state.tr.insertText(" "));
  assert.deepEqual(paragraphLinks(state), []);

  let { state: codeBlockState, schema: codeSchema } = createLinkTestEditor();
  codeBlockState = codeBlockState.apply(
    codeBlockState.tr.setBlockType(1, 1, codeSchema.nodes.codeBlock),
  );
  assert.equal(codeBlockState.doc.firstChild?.type.name, "codeBlock");
  codeBlockState = codeBlockState.apply(
    codeBlockState.tr.insertText("https://denova-ai.com "),
  );
  assert.deepEqual(paragraphLinks(codeBlockState), []);

  // Undo and subsequent edits do not re-link a previously unlinked URL.
  let { state: undoState } = createLinkTestEditor([history()]);
  undoState = undoState.apply(undoState.tr.insertText("https://denova-ai.com"));
  undoState = undoState.apply(undoState.tr.insertText(" "));
  assert.equal(paragraphLinks(undoState).length, 1);
  undo(undoState, (tr) => {
    undoState = undoState.apply(tr);
  });
  assert.deepEqual(paragraphLinks(undoState), []);

  let { state: unlinkedState, schema: unlinkedSchema } = createLinkTestEditor();
  unlinkedState = unlinkedState.apply(
    unlinkedState.tr.insertText("https://denova-ai.com "),
  );
  assert.equal(paragraphLinks(unlinkedState).length, 1);
  unlinkedState = unlinkedState.apply(
    unlinkedState.tr
      .removeMark(1, 22, unlinkedSchema.marks.link)
      .setMeta("preventAutolink", true),
  );
  assert.deepEqual(paragraphLinks(unlinkedState), []);
  unlinkedState = unlinkedState.apply(unlinkedState.tr.insertText("hello "));
  assert.deepEqual(paragraphLinks(unlinkedState), []);

  // preventAutolink and preventUpdate suppress autolink.
  let { state: prevented } = createLinkTestEditor();
  prevented = prevented.apply(
    prevented.tr
      .insertText("https://denova-ai.com ")
      .setMeta("preventAutolink", true),
  );
  assert.deepEqual(paragraphLinks(prevented), []);

  let { state: restored } = createLinkTestEditor();
  restored = restored.apply(
    restored.tr
      .insertText("https://denova-ai.com ")
      .setMeta("preventUpdate", true),
  );
  assert.deepEqual(paragraphLinks(restored), []);
});
