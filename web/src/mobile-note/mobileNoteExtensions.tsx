import { useState } from "react";
import { Node } from "@tiptap/core";
import type { CodeBlockOptions } from "@tiptap/extension-code-block";
import {
  NodeViewContent,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  type NodeViewProps,
} from "@tiptap/react";
import { Captions, Check, Copy, Presentation, WrapText } from "lucide-react";
import { useTranslation } from "react-i18next";
import { promptCodeBlock } from "@/features/chat/prompt";
import { noteAssetURL } from "@/features/tasks/noteAsset";
import { protectBlockInput } from "@/features/tasks/taskEditing";
import {
  createNoteMarkdownHelpers,
  noteBaseExtensions,
} from "@/features/tasks/noteDocumentCore";

const MOBILE_CODE_LANGUAGES = [
  "text",
  "bash",
  "c",
  "cpp",
  "css",
  "diff",
  "go",
  "html",
  "java",
  "javascript",
  "json",
  "kotlin",
  "markdown",
  "mermaid",
  "python",
  "rust",
  "sql",
  "swift",
  "toml",
  "tsx",
  "typescript",
  "xml",
  "yaml",
] as const;

function MobileCodeView({ editor, node, updateAttributes }: NodeViewProps) {
  const { t } = useTranslation();
  const source = node.textContent;
  const language = String(node.attrs.language || "text");
  const [captionOpen, setCaptionOpen] = useState(!!node.attrs.caption);
  const [copied, setCopied] = useState(false);

  const options = MOBILE_CODE_LANGUAGES.includes(
    language as (typeof MOBILE_CODE_LANGUAGES)[number],
  )
    ? MOBILE_CODE_LANGUAGES
    : [language, ...MOBILE_CODE_LANGUAGES];

  return (
    <NodeViewWrapper
      className="note-code-block mobile-code-block"
      data-wrap={node.attrs.wrap || undefined}
      data-mode="source"
    >
      <div className="note-code-tools mobile-code-tools" contentEditable={false}>
        <select
          className="mobile-code-lang-select"
          aria-label={t("tasks.code.language")}
          value={language}
          disabled={!editor.isEditable}
          onChange={(e) => {
            const next = e.target.value;
            updateAttributes({ language: next === "text" ? null : next });
          }}
        >
          {options.map((lang) => (
            <option key={lang} value={lang}>
              {lang}
            </option>
          ))}
        </select>

        {captionOpen && (
          <input
            type="text"
            className="mobile-code-caption-input"
            aria-label={t("tasks.code.caption")}
            placeholder={t("tasks.code.caption")}
            value={node.attrs.caption || ""}
            readOnly={!editor.isEditable}
            onChange={(e) => updateAttributes({ caption: e.target.value })}
          />
        )}

        <span className="mobile-code-spacer" />

        {editor.isEditable && (
          <button
            type="button"
            className="mobile-code-tool-btn"
            aria-pressed={captionOpen}
            aria-label={t("tasks.code.caption")}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => setCaptionOpen((open) => !open)}
          >
            <Captions size={14} />
          </button>
        )}

        <button
          type="button"
          className="mobile-code-tool-btn"
          aria-pressed={!!node.attrs.wrap}
          aria-label={t("tasks.code.wrap")}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => updateAttributes({ wrap: !node.attrs.wrap })}
        >
          <WrapText size={14} />
        </button>

        <button
          type="button"
          className="mobile-code-tool-btn"
          aria-label={t("chat.copyCode")}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            void navigator.clipboard?.writeText(source).then(() => {
              setCopied(true);
              setTimeout(() => setCopied(false), 1200);
            });
          }}
        >
          {copied ? <Check size={14} /> : <Copy size={14} />}
        </button>
      </div>

      <div className="note-code-body">
        <NodeViewContent<"pre"> as="pre" />
      </div>
    </NodeViewWrapper>
  );
}

export const MobileCodeBlock = promptCodeBlock.extend<
  CodeBlockOptions & { noteId: string }
>({
  ...protectBlockInput,
  addOptions() {
    return { ...this.parent!(), noteId: "" };
  },
  addAttributes() {
    return {
      ...this.parent?.(),
      caption: {
        default: undefined,
        parseHTML: (el) => el.dataset.caption,
        renderHTML: (attrs) =>
          attrs.caption ? { "data-caption": attrs.caption } : {},
      },
      wrap: {
        default: false,
        parseHTML: (el) => el.dataset.wrap === "true",
        renderHTML: (attrs) => (attrs.wrap ? { "data-wrap": "true" } : {}),
      },
    };
  },
  addNodeView: () =>
    ReactNodeViewRenderer(MobileCodeView, { contentDOMElementTag: "code" }),
});

type BoardAttrs = {
  engine?: string;
  scenePath: string;
  previewPath: string;
  title: string;
};

function MobileBoardCard({ node }: NodeViewProps) {
  const { t } = useTranslation();
  const attrs = node.attrs as BoardAttrs;
  const title = attrs.title || t("tasks.block.whiteboard");
  const src = noteAssetURL(attrs.previewPath, title + ".png");
  return (
    <NodeViewWrapper
      className="note-board-card mobile-board-card"
      contentEditable={false}
    >
      {src ? (
        <img src={src} alt={title} loading="lazy" draggable={false} />
      ) : (
        <div className="mobile-board-placeholder">
          <Presentation size={20} />
          <span>{title}</span>
        </div>
      )}
      <div className="note-board-caption mobile-board-caption">
        <Presentation size={15} />
        <span className="mobile-board-title">{title}</span>
        <span className="mobile-board-hint">桌面端编辑</span>
      </div>
    </NodeViewWrapper>
  );
}

export const MobileWhiteboard = Node.create<{ noteId: string }>({
  name: "noteWhiteboard",
  group: "block",
  atom: true,
  draggable: true,
  addOptions: () => ({ noteId: "" }),
  addAttributes: () => ({
    engine: { default: "drawnix", rendered: false },
    scenePath: { default: "", rendered: false },
    previewPath: { default: "", rendered: false },
    title: { default: "", rendered: false },
  }),
  parseHTML: () => [
    {
      tag: "figure[data-note-board]",
      getAttrs: (el) => ({
        scenePath: el.dataset.noteBoard,
        previewPath: el.dataset.preview || "",
        title: el.querySelector("figcaption")?.textContent || "",
      }),
    },
  ],
  renderHTML({ node }) {
    const { scenePath, previewPath, title } = node.attrs as BoardAttrs;
    const src = noteAssetURL(previewPath, title + ".png");
    return [
      "figure",
      { "data-note-board": scenePath, "data-preview": previewPath },
      ...(src ? [["img", { src, alt: title }]] : []),
      ["figcaption", {}, title],
    ];
  },
  renderMarkdown(node) {
    const attrs = node.attrs as BoardAttrs;
    const title = attrs.title.replace(/[\\[\]]/g, "\\$&") || "Drawnix";
    if (!attrs.scenePath) return title;
    return attrs.previewPath
      ? `[![${title}](${attrs.previewPath})](${attrs.scenePath})`
      : `[${title}.drawnix](${attrs.scenePath})`;
  },
  addNodeView: () => ReactNodeViewRenderer(MobileBoardCard),
});

export const mobileTaskNoteExtensions = (noteId = "") => [
  ...noteBaseExtensions(noteId),
  MobileCodeBlock.configure({ noteId }),
  MobileWhiteboard.configure({ noteId }),
];

const mobileHelpers = createNoteMarkdownHelpers(mobileTaskNoteExtensions());
export const mobileTaskPrompt = mobileHelpers.taskPrompt;
export const mobileParseTaskMarkdown = mobileHelpers.parseTaskMarkdown;
