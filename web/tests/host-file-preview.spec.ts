import { expect, test, type Page } from "@playwright/test";
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { pathToFileURL } from "node:url";

function context() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as {
    url: string;
    scope: string;
  };
}

const onePixelPng = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+w2S8AAAAASUVORK5CYII=",
  "base64",
);

async function createAgent(page: Page, name: string, scope: string) {
  await page.goto(context().url);
  await page
    .getByRole("button", { name: "创建 Agent", exact: true })
    .first()
    .click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("名称", { exact: true }).fill(name);
  await dialog.getByRole("textbox", { name: "工作范围目录" }).fill(scope);
  await dialog.getByRole("button", { name: "创建 Agent", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "发送消息", exact: true }),
  ).toBeVisible();
}

async function send(page: Page, text: string) {
  const mode = page.getByRole("button", { name: "话题", exact: true });
  if ((await mode.getAttribute("aria-pressed")) === "true") await mode.click();
  const input = page.getByRole("textbox", { name: "发送消息", exact: true });
  await input.click();
  await input.fill(text);
  await page.getByRole("button", { name: "发送", exact: true }).click();
  await expect(page.locator(".run-content").last()).toHaveAttribute(
    "data-status",
    "completed",
    { timeout: 15_000 },
  );
}

test("chat opens read-only host Markdown artifacts with absolute images, carousels, and workspace links", async ({
  page,
}) => {
  const { scope } = context();
  const realScope = realpathSync(scope);
  const workspaceNote = join(realScope, "host-link-target.txt");
  writeFileSync(workspaceNote, "line 1\nline 2 target\nline 3\n");

  const hostDir = realpathSync(mkdtempSync(join(tmpdir(), "lever-brain-")));
  const beforeAfter = join(hostDir, "01-before-after.png");
  const slideOne = join(hostDir, "02-states.png");
  const slideTwo = join(hostDir, "04-dark.png");
  const designDoc = join(hostDir, "workspace-search-ux-design.md");
  writeFileSync(beforeAfter, onePixelPng);
  writeFileSync(slideOne, onePixelPng);
  writeFileSync(slideTwo, onePixelPng);
  writeFileSync(
    designDoc,
    [
      "# WorkspaceSearch 优化方案",
      "",
      `对应文件：[host-link-target.txt](${pathToFileURL(workspaceNote).href}#L2-L3)`,
      "",
      `![Before / After 对比](${beforeAfter})`,
      "",
      "````carousel",
      `![状态总览](${slideOne})`,
      "<!-- slide -->",
      `![深色模式](${slideTwo})`,
      "````",
      "",
    ].join("\n"),
  );

  try {
    await createAgent(page, "宿主机预览 Agent", scope);
    await page.route(
      "**/api/messages",
      async (route) => {
        const response = await route.fetch({
          postData: {
            ...route.request().postDataJSON(),
            text: `详见设计文档：[workspace-search-ux-design.md](${pathToFileURL(designDoc).href})`,
          },
        });
        await route.fulfill({ response });
      },
      { times: 1 },
    );

    await send(page, "查看设计文档");

    const response = page.locator(".run-content").last().locator(".chat-response");
    const docLink = response.getByRole("link", {
      name: "workspace-search-ux-design.md",
    });
    await expect(docLink).toBeVisible();
    await expect(docLink).toHaveAttribute("title", designDoc);
    await docLink.click();

    const preview = page.getByRole("tabpanel", {
      name: "workspace-search-ux-design.md",
      exact: true,
    });
    await expect(preview).toBeVisible();
    await expect(preview.locator(".file-save-status")).toHaveText("只读");
    await expect(
      preview.getByRole("button", { name: "在文件中搜索" }),
    ).toHaveCount(0);
    await expect(
      preview.getByRole("button", { name: "显示文件目录" }),
    ).toHaveCount(0);
    await expect(
      preview.getByRole("heading", { name: "WorkspaceSearch 优化方案" }),
    ).toBeVisible();

    await expect
      .poll(() =>
        preview
          .getByAltText("Before / After 对比")
          .evaluate((node) => (node as HTMLImageElement).naturalWidth),
      )
      .toBe(1);

    await expect
      .poll(() =>
        preview
          .getByAltText("状态总览")
          .evaluate((node) => (node as HTMLImageElement).naturalWidth),
      )
      .toBe(1);
    await expect(preview.locator(".file-markdown-carousel")).toContainText(
      "1 / 2",
    );
    await preview.getByRole("button", { name: "下一页" }).click();
    await expect
      .poll(() =>
        preview
          .getByAltText("深色模式")
          .evaluate((node) => (node as HTMLImageElement).naturalWidth),
      )
      .toBe(1);
    await expect(preview.locator(".file-markdown-carousel")).toContainText(
      "2 / 2",
    );

    await preview.getByRole("link", { name: "host-link-target.txt" }).click();
    const targetPanel = page.getByRole("tabpanel", {
      name: "host-link-target.txt",
      exact: true,
    });
    await expect(targetPanel).toBeVisible();
    await expect(targetPanel.locator(".file-save-status")).toHaveCount(0);
  } finally {
    rmSync(hostDir, { recursive: true, force: true });
    rmSync(workspaceNote, { force: true });
  }
});

test("chat opens workspace and host directory links as browsable trees", async ({
  page,
}) => {
  const { scope, url } = context();
  const realScope = realpathSync(scope);
  const subDir = join(realScope, "hybrid_config_dir");
  mkdirSync(subDir, { recursive: true });
  writeFileSync(join(subDir, "README.md"), "# Hybrid Config\n\nWorkspace directory file.\n");

  const hostDir = realpathSync(mkdtempSync(join(tmpdir(), "lever-host-dir-")));
  const hostNested = join(hostDir, "nested");
  mkdirSync(hostNested, { recursive: true });
  writeFileSync(join(hostNested, "note.md"), "# Host Note\n\nInside host directory.\n");

  try {
    await createAgent(page, "目录链接预览 Agent", scope);
    const origin = new URL(url).origin;
    await page.route(
      "**/api/messages",
      async (route) => {
        const response = await route.fetch({
          postData: {
            ...route.request().postDataJSON(),
            text: [
              `工作区目录：[hybrid_config_dir](${origin}${subDir})`,
              `工作区根目录：[workspace-root](${origin}${realScope})`,
              `宿主机目录：[host-dir](${pathToFileURL(hostDir).href})`,
            ].join("\n\n"),
          },
        });
        await route.fulfill({ response });
      },
      { times: 1 },
    );

    await send(page, "查看目录链接");
    const response = page.locator(".run-content").last().locator(".chat-response");

    // 1. Workspace subdirectory link opens a browsable tree without an error banner.
    await response.getByRole("link", { name: "hybrid_config_dir" }).click();
    const subPanel = page.getByRole("tabpanel", {
      name: "hybrid_config_dir",
      exact: true,
    });
    await expect(subPanel).toBeVisible();
    await expect(subPanel.locator(".error-notice")).toHaveCount(0);
    await expect(
      subPanel.getByRole("button", { name: /自动换行/ }),
    ).toHaveCount(0);
    const readmeItem = subPanel.getByRole("treeitem", {
      name: "README.md",
      exact: true,
    });
    await expect(readmeItem).toBeVisible();
    await readmeItem.click();
    await expect(
      subPanel.getByRole("heading", { name: "Hybrid Config" }),
    ).toBeVisible();

    // 2. Workspace root directory link resolves inside the workspace and lists its root.
    await response.getByRole("link", { name: "workspace-root" }).click();
    const rootPanel = page.getByRole("tabpanel", {
      name: basename(realScope),
      exact: true,
    });
    await expect(rootPanel).toBeVisible();
    await expect(rootPanel.locator(".error-notice")).toHaveCount(0);
    await expect(
      rootPanel.getByRole("treeitem", {
        name: "hybrid_config_dir",
        exact: true,
      }),
    ).toBeVisible();

    // 3. Host directory link opens a read-only browsable tree and lets breadcrumbs navigate back up.
    await response.getByRole("link", { name: "host-dir" }).click();
    const hostPanel = page.getByRole("tabpanel", {
      name: basename(hostDir),
      exact: true,
    });
    await expect(hostPanel).toBeVisible();
    await expect(hostPanel.locator(".error-notice")).toHaveCount(0);
    await expect(hostPanel.locator(".file-save-status")).toHaveText("只读");
    await hostPanel
      .getByRole("treeitem", { name: "nested", exact: true })
      .click();
    await hostPanel
      .getByRole("treeitem", { name: "note.md", exact: true })
      .click();
    await expect(
      hostPanel.getByRole("heading", { name: "Host Note" }),
    ).toBeVisible();
    await hostPanel
      .getByRole("button", { name: `浏览 ${basename(hostDir)}`, exact: true })
      .click();
    await expect(
      hostPanel.getByRole("treeitem", { name: "nested", exact: true }),
    ).toBeVisible();
  } finally {
    rmSync(subDir, { recursive: true, force: true });
    rmSync(hostDir, { recursive: true, force: true });
  }
});
