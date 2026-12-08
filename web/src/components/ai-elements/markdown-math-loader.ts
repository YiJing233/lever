import type { MathPlugin } from "streamdown";

let loadedMathPlugin: MathPlugin | undefined;
let mathPluginPromise: Promise<MathPlugin> | undefined;

export function getLoadedMarkdownMathSync(): MathPlugin | undefined {
  return loadedMathPlugin;
}

export function loadMarkdownMath(): Promise<MathPlugin> {
  if (loadedMathPlugin) return Promise.resolve(loadedMathPlugin);
  mathPluginPromise ??= Promise.all([
    import("./markdown-math"),
    import("katex/dist/katex.min.css"),
  ]).then(([{ markdownMath }]) => {
    loadedMathPlugin = markdownMath;
    return markdownMath;
  });
  return mathPluginPromise;
}
