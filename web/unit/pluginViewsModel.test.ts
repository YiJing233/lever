import assert from "node:assert/strict";
import test from "node:test";
import type { Plugin } from "../src/api/types.gen.ts";
import {
  collectEnabledPluginViews,
  orderPrimaryPluginViews,
  parsePluginPrimaryPage,
  pluginPrimaryPage,
  pluginViewKey,
} from "../src/features/plugins/views/pluginViewsModel.ts";

function makePlugin(
  id: string,
  enabled: boolean,
  views: NonNullable<Plugin["manifest"]["contributes"]["views"]>,
): Plugin {
  return {
    id,
    enabled,
    installed: true,
    builtin: false,
    revision: 2,
    manifest: {
      manifestVersion: 1,
      id: `example.${id}`,
      name: `Plugin ${id}`,
      version: "1.0.0",
      contributes: {
        providers: [],
        views,
      },
    },
  };
}

test("collectEnabledPluginViews separates primary and workspaceTab views and skips disabled plugins", () => {
  const plugins: Plugin[] = [
    makePlugin("p1", true, [
      { id: "desk", title: "Desk", surface: "primary", entry: "ui/desk.html" },
      {
        id: "kit",
        title: "Kit",
        surface: "workspaceTab",
        entry: "ui/kit.html",
      },
    ]),
    makePlugin("p2", false, [
      {
        id: "hidden",
        title: "Hidden",
        surface: "primary",
        entry: "ui/hidden.html",
      },
    ]),
  ];

  const result = collectEnabledPluginViews(plugins);
  assert.equal(result.all.length, 2);
  assert.equal(result.primary.length, 1);
  assert.equal(result.workspaceTabs.length, 1);
  assert.equal(result.primary[0].key, pluginViewKey("p1", "desk"));
  assert.equal(result.workspaceTabs[0].key, pluginViewKey("p1", "kit"));
  assert.equal(result.byKey.has(pluginViewKey("p2", "hidden")), false);
});

test("orderPrimaryPluginViews auto-pins newly installed views, respects unpin and custom order", () => {
  const collected = collectEnabledPluginViews([
    makePlugin("a", true, [
      { id: "one", title: "One", surface: "primary", entry: "ui/1.html" },
    ]),
    makePlugin("b", true, [
      { id: "two", title: "Two", surface: "primary", entry: "ui/2.html" },
    ]),
    makePlugin("c", true, [
      { id: "three", title: "Three", surface: "primary", entry: "ui/3.html" },
    ]),
  ]);

  const defaultResult = orderPrimaryPluginViews(collected.primary, [], []);
  assert.deepEqual(
    defaultResult.pinned.map((item) => item.key),
    ["a:one", "b:two", "c:three"],
  );
  assert.equal(defaultResult.unpinnedViews.length, 0);

  const customResult = orderPrimaryPluginViews(
    collected.primary,
    ["c:three", "a:one"],
    ["b:two"],
  );
  assert.deepEqual(
    customResult.pinned.map((item) => item.key),
    ["c:three", "a:one"],
  );
  assert.deepEqual(
    customResult.unpinnedViews.map((item) => item.key),
    ["b:two"],
  );
});

test("pluginPrimaryPage and parsePluginPrimaryPage round-trip cleanly", () => {
  const page = pluginPrimaryPage("inst-1", "desk.main");
  assert.equal(page, "plugin:inst-1:desk.main");
  assert.deepEqual(parsePluginPrimaryPage(page), {
    pluginId: "inst-1",
    viewId: "desk.main",
    key: "inst-1:desk.main",
  });
  assert.equal(parsePluginPrimaryPage("agents"), null);
  assert.equal(parsePluginPrimaryPage("plugin:missing"), null);
});
