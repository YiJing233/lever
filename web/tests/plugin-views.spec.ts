import { expect, test } from "@playwright/test";
import { readFileSync } from "node:fs";
import path from "node:path";

function readContext() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as { url: string; token?: string };
}

test("plugin views support isolated primary nav, action-stdio-v1 backend, storage, chat compose, workspace tab, and pin/uninstall lifecycle", async ({
  page,
}) => {
  const { url } = readContext();
  const exampleDir = path.resolve(
    process.cwd(),
    "../examples/plugins/workbench-desk",
  );
  let installedId = "";

  await page.goto(url);
  const nav = page.getByRole("navigation", { name: "主导航" });

  // Clean up any leftover installation if a previous run was aborted.
  const existingPlugins = await page.evaluate(async () => {
    const res = await fetch("/api/plugins");
    return res.json();
  });
  for (const item of existingPlugins) {
    if (item.manifest?.id === "example.workbench-desk") {
      await page.evaluate(
        (id) => fetch(`/api/plugins/${id}`, { method: "DELETE" }),
        item.id,
      );
    }
  }

  try {
    // Install the reference view plugin from local directory through the UI.
    await nav.getByRole("button", { name: "插件", exact: true }).click();
    const pluginsMain = page.getByRole("main", { name: "插件" });
    await pluginsMain.getByRole("button", { name: "安装插件" }).first().click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("radio", { name: "插件目录" }).click();
    await dialog.getByLabel("插件目录").fill(exampleDir);

    const installResponse = page.waitForResponse(
      (res) =>
        res.request().method() === "POST" &&
        res.url().endsWith("/api/plugins") &&
        res.ok(),
    );
    await dialog.getByRole("button", { name: "安装插件" }).click();
    const installed = await (await installResponse).json();
    installedId = installed.id;

    // Newly installed primary view is automatically pinned in left navigation.
    const primaryNavBtn = nav.getByRole("button", {
      name: "工作台示例",
      exact: true,
    });
    await expect(primaryNavBtn).toBeVisible();

    // Open the primary plugin view and verify origin isolation + bridge handshake.
    await primaryNavBtn.click();
    const viewMain = page.getByRole("main", { name: "工作台示例" });
    await expect(viewMain).toBeVisible();
    const iframe = viewMain.locator("iframe.plugin-view-frame");
    await expect(iframe).toBeVisible();
    const iframeSrc = await iframe.getAttribute("src");
    expect(iframeSrc).toBeTruthy();
    expect(new URL(iframeSrc!).origin).not.toBe(new URL(page.url()).origin);

    const frame = viewMain.frameLocator("iframe.plugin-view-frame");
    await expect(frame.locator("#meta")).toContainText("视图: desk");

    // Verify action-stdio-v1 backend execution.
    await frame.locator("#runBackend").click();
    await expect(frame.locator("#backendOut")).toContainText("pluginDir");

    // Verify plugin KV storage persists.
    await frame.locator("#noteInput").fill("测试插件持久化条目");
    await frame.locator("#addNote").click();
    await expect(frame.locator("#notesList")).toContainText(
      "测试插件持久化条目",
    );

    // Switch to Agents and back: keep-alive retains backend output in DOM.
    await nav.getByRole("button", { name: "智能体", exact: true }).click();
    await primaryNavBtn.click();
    await expect(frame.locator("#backendOut")).toContainText("pluginDir");

    // Verify chat:compose switches to Agents and prefills the composer without sending.
    await frame.locator("#composeBtn").click();
    await expect(
      page.getByRole("textbox", { name: "发送消息", exact: true }),
    ).toContainText("帮我梳理当前项目的核心架构与待办风险");

    // Open the workspaceTab view from the Agent workspace overflow menu.
    await page.getByRole("button", { name: "更多工具" }).click();
    await page.getByRole("menuitem", { name: "快捷提示词" }).click();
    const tabFrame = page
      .locator('.tab-panel[data-visible="true"] iframe.plugin-view-frame')
      .contentFrame();
    await expect(tabFrame.locator("#ctx")).toContainText("当前 Agent:");
    await expect(tabFrame.locator("#cards")).toContainText("代码变更审查");

    // Verify unpinning & re-pinning from Plugin detail Switch + connectOrigins visibility.
    await nav.getByRole("button", { name: "插件", exact: true }).click();
    await pluginsMain
      .getByRole("group", { name: "Workbench Desk", exact: true })
      .getByRole("button")
      .click();
    await expect(page.getByText("直连 https://api.github.com")).toBeVisible();
    const pinSwitch = page.getByRole("switch", {
      name: "将「工作台示例」固定到左侧导航",
    });
    await expect(pinSwitch).toBeChecked();
    await pinSwitch.click();
    await expect(pinSwitch).not.toBeChecked();
    await expect(primaryNavBtn).toHaveCount(0);

    await pinSwitch.click();
    await expect(pinSwitch).toBeChecked();
    await expect(primaryNavBtn).toBeVisible();
  } finally {
    if (installedId) {
      await page.evaluate(
        (id) => fetch(`/api/plugins/${id}`, { method: "DELETE" }),
        installedId,
      );
    }
  }

  // Verify uninstall removes the primary navigation button.
  await expect(
    nav.getByRole("button", { name: "工作台示例", exact: true }),
  ).toHaveCount(0);
});
