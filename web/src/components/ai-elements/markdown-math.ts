import { createMathPlugin } from "@streamdown/math";
import type { MathPlugin } from "streamdown";

const baseMath = createMathPlugin({
  singleDollarTextMath: false,
  errorColor: "var(--muted-foreground)",
});

const rehypePlugin: MathPlugin["rehypePlugin"] = Array.isArray(
  baseMath.rehypePlugin,
)
  ? [
      baseMath.rehypePlugin[0],
      {
        ...(baseMath.rehypePlugin[1] as Record<string, unknown>),
        strict: "ignore",
      },
    ]
  : baseMath.rehypePlugin;

export const markdownMath: MathPlugin = {
  ...baseMath,
  rehypePlugin,
};

export { normalizeMarkdownMath } from "./markdown-math-normalize.ts";
