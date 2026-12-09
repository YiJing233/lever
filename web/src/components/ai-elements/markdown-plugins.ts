import { cjk, type CjkPlugin } from "@streamdown/cjk";
import { defaultRemarkPlugins, type StreamdownProps } from "streamdown";

type RemarkPlugins = NonNullable<StreamdownProps["remarkPlugins"]>;
type RemarkPluginEntry = RemarkPlugins[number];

function withSingleTildeDisabled(plugin: RemarkPluginEntry): RemarkPluginEntry {
  if (Array.isArray(plugin)) {
    const [fn, options, ...rest] = plugin;
    const nextOptions =
      options && typeof options === "object"
        ? { ...options, singleTilde: false }
        : { singleTilde: false };
    return [fn, nextOptions, ...rest] as RemarkPluginEntry;
  }
  return [plugin, { singleTilde: false }] as RemarkPluginEntry;
}

// Disable GFM single-tilde strikethrough (`~text~`) so paths (`iCloud~md~obsidian`)
// and ranges (`10~20 ... 30~40`) render literally, while `~~text~~` still works.
export const defaultMarkdownRemarkPlugins: RemarkPlugins = Object.entries(
  defaultRemarkPlugins,
).map(([key, plugin]) =>
  key === "gfm" ? withSingleTildeDisabled(plugin) : plugin,
);

const cjkRemarkPluginsAfter = cjk.remarkPluginsAfter.map(
  withSingleTildeDisabled,
);

export const markdownCjkPlugin: CjkPlugin = {
  ...cjk,
  remarkPluginsAfter: cjkRemarkPluginsAfter,
  remarkPlugins: [...cjk.remarkPluginsBefore, ...cjkRemarkPluginsAfter],
};
