import * as React from "react";

import { loadHighlighter } from "@/lib/highlighter";

export function useHighlightedCode(value: string, language: string) {
  // A trailing newline would render as an extra empty line.
  const code = value.endsWith("\n") ? value.slice(0, -1) : value;
  const [loaded, setLoaded] = React.useState<{
    language: string;
    highlighter: Awaited<ReturnType<typeof loadHighlighter>>;
  } | null>(null);
  const highlighter = loaded?.language === language ? loaded.highlighter : null;

  React.useEffect(() => {
    let cancelled = false;

    loadHighlighter(language)
      .then((next) => {
        if (!cancelled) {
          React.startTransition(() => {
            setLoaded({ language, highlighter: next });
          });
        }
      })
      .catch(() => {});

    return () => {
      cancelled = true;
    };
  }, [language]);

  // Cache completed highlighted lines in a ref so streaming appends mutate the
  // cache in amortized O(1) without calling setState during render (avoiding
  // double-renders per newline and O(L^2) array copying).
  const cacheRef = React.useRef<{
    highlighter: typeof highlighter;
    text: string;
    lines: React.ReactNode[];
    state?: Parameters<NonNullable<typeof highlighter>["highlight"]>[1];
  }>({ highlighter: null, text: "", lines: [] });

  return React.useMemo(() => {
    if (!highlighter) {
      return code.split("\n");
    }

    const cache = cacheRef.current;
    if (cache.highlighter !== highlighter || !code.startsWith(cache.text)) {
      cache.highlighter = highlighter;
      cache.text = "";
      cache.lines = [];
      cache.state = undefined;
    }

    const end = code.lastIndexOf("\n") + 1;
    if (end > cache.text.length) {
      const result = highlighter.highlight(
        code.slice(cache.text.length, end - 1),
        cache.state,
      );
      cache.text = code.slice(0, end);
      cache.lines.push(...result.lines);
      cache.state = result.state;
    }

    // The last line is still being written, so it is tokenized on demand.
    const tail = code.slice(end);
    return [...cache.lines, highlighter.highlight(tail, cache.state).lines[0]];
  }, [code, highlighter]);
}
