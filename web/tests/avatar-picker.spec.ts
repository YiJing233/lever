import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import type { Agent } from "../src/api/types.gen";

function testFixture() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as { url: string; scope: string };
}

test("avatar picker opens without loading full icon catalog, supports icon search, skips scope refetches, and resizes oversized uploads", async ({
  page,
}) => {
  const { url, scope } = testFixture();
  await page.setViewportSize({ width: 1360, height: 860 });
  await page.goto(url);

  const agentName = `Avatar Fast ${randomUUID().slice(0, 6)}`;
  const seedRes = await page.request.post("/api/agents", {
    data: {
      name: agentName,
      avatar: { kind: "lucide", value: "Bot", color: "gradient-prism" },
      profile: {
        provider: "codex",
        roots: [{ id: "root", path: scope }],
        primaryRootId: "root",
      },
    },
  });
  expect(seedRes.ok()).toBeTruthy();
  const seeded = (await seedRes.json()) as Agent;

  const avatarIconRequests: string[] = [];
  page.on("request", (req) => {
    if (req.url().includes("avatarIcons-")) {
      avatarIconRequests.push(req.url());
    }
  });

  await page.reload();

  // 1. Sidebar popular Lucide avatar ("Bot") renders SVG without downloading avatarIcons-*.js.
  const sidebarRow = page.locator(`#agent-sidebar [data-agent-id="${seeded.id}"]`);
  await expect(sidebarRow.locator(".agent-avatar svg")).toBeVisible();
  expect(avatarIconRequests).toHaveLength(0);

  // 2. Open Profile and switch to Emoji avatar first so opening the picker starts on Emoji tab.
  await sidebarRow
    .getByRole("button", { name: `打开 ${agentName} 的配置`, exact: true })
    .click();

  const extraRefetches: string[] = [];
  page.on("request", (req) => {
    const reqUrl = req.url();
    if (
      req.method() === "GET" &&
      (reqUrl.includes(`/api/agents/${seeded.id}/copies`) ||
        reqUrl.includes(`/api/agents/${seeded.id}/worktree-options`))
    ) {
      extraRefetches.push(reqUrl);
    }
  });

  await page.getByRole("button", { name: "选择头像", exact: true }).click();
  const picker = page.getByRole("dialog", { name: "选择头像", exact: true });
  await expect(picker).toBeVisible();
  await expect(picker.locator(".loading")).toHaveCount(0);

  // Popular icons tab renders 24 SVGs immediately; switching to Emoji and closing on a fresh
  // reload confirms Emoji/Image picker opens never fetch avatarIcons-*.js.
  await expect(picker.locator(".avatar-option-grid svg")).toHaveCount(24);

  // Search a non-popular Lucide icon ("Compass"), select it, and verify no worktree/copies refetch.
  extraRefetches.length = 0;
  await picker.getByRole("searchbox", { name: "搜索图标", exact: true }).fill("compass");
  const compassBtn = picker.getByRole("button", { name: "Compass", exact: true });
  await expect(compassBtn.locator("svg")).toBeVisible();

  const saveIcon = page.waitForResponse(
    (res) =>
      res.url().endsWith(`/api/agents/${seeded.id}`) &&
      res.request().method() === "PUT",
  );
  await compassBtn.click();
  const savedIconAgent = (await (await saveIcon).json()) as Agent;
  expect(savedIconAgent.avatar?.kind).toBe("image");
  expect(savedIconAgent.avatar?.value).toMatch(/^[a-f0-9]{64}$/);
  expect(savedIconAgent.avatar?.source).toEqual({
    kind: "lucide",
    value: "Compass",
    color: "gradient-prism",
  });
  expect(extraRefetches).toHaveLength(0);

  const bakedSidebarImg = page.locator(
    `#agent-sidebar [data-agent-id="${seeded.id}"] .agent-avatar img`,
  );
  await expect(bakedSidebarImg).toHaveAttribute(
    "src",
    `/api/avatars/${savedIconAgent.avatar!.value}`,
  );
  await expect
    .poll(() =>
      bakedSidebarImg.evaluate((el: HTMLImageElement) => ({
        w: el.naturalWidth,
        h: el.naturalHeight,
      })),
    )
    .toEqual({ w: 256, h: 256 });

  // Switch to Emoji so we can verify reload + opening picker echoes Emoji tab without downloading avatarIcons.
  await picker.getByRole("tab", { name: "表情", exact: true }).click();
  const saveEmoji = page.waitForResponse(
    (res) =>
      res.url().endsWith(`/api/agents/${seeded.id}`) &&
      res.request().method() === "PUT",
  );
  await picker.getByRole("button", { name: "选择头像 🦊", exact: true }).click();
  const savedEmojiAgent = (await (await saveEmoji).json()) as Agent;
  expect(savedEmojiAgent.avatar?.kind).toBe("image");
  expect(savedEmojiAgent.avatar?.source).toEqual({
    kind: "emoji",
    value: "🦊",
    color: "gradient-prism",
  });
  await page.keyboard.press("Escape");

  avatarIconRequests.length = 0;
  await page.reload();
  await page
    .locator(`#agent-sidebar [data-agent-id="${seeded.id}"]`)
    .getByRole("button", { name: `打开 ${agentName} 的配置`, exact: true })
    .click();
  await page.getByRole("button", { name: "选择头像", exact: true }).click();
  const reloadedPicker = page.getByRole("dialog", { name: "选择头像", exact: true });
  await expect(reloadedPicker).toBeVisible();
  await expect(
    reloadedPicker.getByRole("button", { name: "选择头像 🦊", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(reloadedPicker.locator(".loading")).toHaveCount(0);
  expect(avatarIconRequests).toHaveLength(0);

  // Recoloring an already-baked avatar keeps the emoji recipe and bakes a new PNG hash.
  const saveRecolored = page.waitForResponse(
    (res) =>
      res.url().endsWith(`/api/agents/${seeded.id}`) &&
      res.request().method() === "PUT",
  );
  await reloadedPicker.getByRole("radio", { name: "纯黑", exact: true }).click();
  const recoloredAgent = (await (await saveRecolored).json()) as Agent;
  expect(recoloredAgent.avatar?.kind).toBe("image");
  expect(recoloredAgent.avatar?.value).not.toBe(savedEmojiAgent.avatar?.value);
  expect(recoloredAgent.avatar?.source).toEqual({
    kind: "emoji",
    value: "🦊",
    color: "black",
  });

  // 3. Upload an oversized 800x600 PNG and verify client-side crop/resize to 512x512.
  await reloadedPicker.getByRole("tab", { name: "图片", exact: true }).click();
  const largePngBase64 = await page.evaluate(async () => {
    const canvas = document.createElement("canvas");
    canvas.width = 800;
    canvas.height = 600;
    const ctx = canvas.getContext("2d")!;
    ctx.fillStyle = "#2b6cb0";
    ctx.fillRect(0, 0, 800, 600);
    const blob = await new Promise<Blob>((resolve) =>
      canvas.toBlob((b) => resolve(b!), "image/png"),
    );
    const bytes = new Uint8Array(await blob.arrayBuffer());
    let binary = "";
    for (const byte of bytes) binary += String.fromCharCode(byte);
    return btoa(binary);
  });

  const savedImageEdit = page.waitForResponse(
    (res) =>
      res.url().endsWith(`/api/agents/${seeded.id}`) &&
      res.request().method() === "PUT",
  );
  await reloadedPicker.locator('input[type="file"]').setInputFiles({
    name: "oversized.png",
    mimeType: "image/png",
    buffer: Buffer.from(largePngBase64, "base64"),
  });
  const savedImageAgent = (await (await savedImageEdit).json()) as Agent;
  expect(savedImageAgent.avatar?.kind).toBe("image");

  const sidebarImg = page.locator(
    `#agent-sidebar [data-agent-id="${seeded.id}"] .agent-avatar img`,
  );
  await expect(sidebarImg).toHaveAttribute(
    "src",
    `/api/avatars/${savedImageAgent.avatar!.value}`,
  );
  await expect
    .poll(() =>
      sidebarImg.evaluate((el: HTMLImageElement) => ({
        w: el.naturalWidth,
        h: el.naturalHeight,
      })),
    )
    .toEqual({ w: 512, h: 512 });
});
