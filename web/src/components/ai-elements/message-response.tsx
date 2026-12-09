import { memo, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Streamdown,
  defaultComponents,
  type Components,
  type MathPlugin,
  type StreamdownProps,
} from "streamdown";
import {
  defaultMarkdownRemarkPlugins,
  markdownCjkPlugin,
} from "./markdown-plugins";
import { cn } from "cn";
import { CodeSnippet } from "./code-block";
import {
  getLoadedMarkdownMathSync,
  loadMarkdownMath,
} from "./markdown-math-loader";
import { normalizeMarkdownMath } from "./markdown-math-normalize";
import { MermaidBlock } from "./mermaid-block";
import { ResponseTable } from "./response-table";

const streamdownBasePlugins = { cjk: markdownCjkPlugin };
let cachedMathPlugins:
  | { cjk: typeof markdownCjkPlugin; math: MathPlugin }
  | undefined;
const emptyBlocks: string[] = [];
const skipBlockSplit = () => emptyBlocks;

function getPluginsWithMath(math: MathPlugin) {
  if (!cachedMathPlugins || cachedMathPlugins.math !== math) {
    cachedMathPlugins = { cjk: markdownCjkPlugin, math };
  }
  return cachedMathPlugins;
}

export const MessageResponse = memo(function MessageResponse({
  text,
  running = false,
  components: overrides,
  remarkPlugins,
  rehypePlugins,
  BlockComponent,
  className,
  mode,
}: {
  text: string;
  running?: boolean;
} & Pick<
  StreamdownProps,
  | "components"
  | "remarkPlugins"
  | "rehypePlugins"
  | "BlockComponent"
  | "className"
  | "mode"
>) {
  const { t } = useTranslation();
  // Lock mode on mount so active runs never change render tree on completion
  // (preserving open table dialogs), while completed historical turns use
  // Streamdown's single-pass static pipeline.
  const [resolvedMode] = useState<"streaming" | "static">(
    () =>
      mode ??
      (running || text.includes("\uE200visualize\uE202")
        ? "streaming"
        : "static"),
  );
  const components = useMemo<Components>(
    () => ({
      // Streamdown marks fenced code separately from inline code.
      code: ({ children, className }) => {
        const code = String(children ?? "");
        const language = className?.replace(/^language-/, "") || "text";
        return language.toLowerCase() === "mermaid" ? (
          <MermaidBlock code={code} />
        ) : (
          <CodeSnippet code={code} language={language} />
        );
      },
      inlineCode: defaultComponents.code,
      table: ResponseTable,
      a: ({ href, children }) => (
        <a href={href} target="_blank" rel="noreferrer noopener">
          {children}
        </a>
      ),
      img: ({ alt }) => (
        <span className="text-muted-foreground">
          {t("chat.image", { alt: alt || "" })}
        </span>
      ),
      ...overrides,
    }),
    [t, overrides],
  );
  const normalizedText = useMemo(() => normalizeMarkdownMath(text), [text]);
  const hasMath = normalizedText.includes("$$");
  const [mathPlugin, setMathPlugin] = useState<MathPlugin | undefined>(() =>
    hasMath ? getLoadedMarkdownMathSync() : undefined,
  );
  useEffect(() => {
    if (!hasMath || mathPlugin) return;
    const sync = getLoadedMarkdownMathSync();
    if (sync) {
      setMathPlugin(sync);
      return;
    }
    let cancelled = false;
    void loadMarkdownMath().then((plugin) => {
      if (!cancelled) setMathPlugin(plugin);
    });
    return () => {
      cancelled = true;
    };
  }, [hasMath, mathPlugin]);
  const plugins =
    hasMath && mathPlugin
      ? getPluginsWithMath(mathPlugin)
      : streamdownBasePlugins;
  return (
    <Streamdown
      plugins={plugins}
      isAnimating={running}
      mode={resolvedMode}
      parseIncompleteMarkdown={running}
      parseMarkdownIntoBlocksFn={
        resolvedMode === "static" ? skipBlockSplit : undefined
      }
      className={cn("min-w-0", className)}
      controls={{ code: false, table: false }}
      components={components}
      remarkPlugins={remarkPlugins ?? defaultMarkdownRemarkPlugins}
      rehypePlugins={rehypePlugins}
      BlockComponent={resolvedMode === "streaming" ? BlockComponent : undefined}
    >
      {normalizedText}
    </Streamdown>
  );
});
