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

test("tabs and sidebar lists never enter or remain in drag state when the primary button is released", async ({
  page,
}) => {
  const { url, scope } = testFixture();
  await page.goto(url);
  await page.waitForURL((address) => !address.hash);

  for (const name of ["拖拽守卫 A", "拖拽守卫 B"]) {
    const response = await page.request.post("/api/agents", {
      data: {
        name,
        profile: {
          provider: "codex",
          roots: [{ id: "root", path: scope }],
          primaryRootId: "root",
        },
      },
    });
    expect(response.ok()).toBeTruthy();
    (await response.json()) as Agent;
  }

  await page.reload();

  // Open Agent A with two tabs (Files + Notes) so the main tab strip has reorderable tabs.
  await page
    .locator("#agent-sidebar .agent-select", { hasText: "拖拽守卫 A" })
    .click();
  const mainStrip = page.locator('.tab-strip[data-pane="main"]');
  await mainStrip.getByRole("button", { name: "文件", exact: true }).click();
  await mainStrip.getByRole("button", { name: "笔记", exact: true }).click();
  const tabs = mainStrip.locator(".workspace-tab [role=tab]");
  await expect(tabs).toHaveCount(2);

  // 1. Tabs (PointerSensor): out-of-order pointerup before pointerdown + hover move must not drag.
  const firstTab = tabs.first();
  const firstTabBox = (await firstTab.boundingBox())!;
  await firstTab.evaluate((button) => {
    const rect = button.getBoundingClientRect();
    const x = rect.left + rect.width / 2;
    const y = rect.top + rect.height / 2;
    const base = {
      pointerId: 1,
      pointerType: "mouse",
      isPrimary: true,
      button: 0,
      bubbles: true,
      cancelable: true,
      clientX: x,
      clientY: y,
    };
    const down = new PointerEvent("pointerdown", { ...base, buttons: 1 });
    const up = new PointerEvent("pointerup", { ...base, buttons: 0 });
    button.dispatchEvent(up);
    button.dispatchEvent(down);
    window.dispatchEvent(
      new PointerEvent("pointermove", {
        ...base,
        buttons: 0,
        clientX: x + 80,
        clientY: y,
      }),
    );
  });
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(0);

  // 2. Tabs (PointerSensor): Ctrl+Click must not enter drag.
  await firstTab.evaluate((button) => {
    const rect = button.getBoundingClientRect();
    const x = rect.left + rect.width / 2;
    const y = rect.top + rect.height / 2;
    const base = {
      pointerId: 1,
      pointerType: "mouse",
      isPrimary: true,
      button: 0,
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
      clientX: x,
      clientY: y,
    };
    button.dispatchEvent(
      new PointerEvent("pointerdown", { ...base, buttons: 1 }),
    );
    window.dispatchEvent(
      new PointerEvent("pointermove", {
        ...base,
        buttons: 1,
        clientX: x + 80,
        clientY: y,
      }),
    );
  });
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(0);

  // 3. Tabs (PointerSensor): active drag cancels immediately if pointermove arrives with buttons=0.
  await page.mouse.move(
    firstTabBox.x + firstTabBox.width / 2,
    firstTabBox.y + firstTabBox.height / 2,
  );
  await page.mouse.down();
  await page.mouse.move(
    firstTabBox.x + firstTabBox.width / 2 + 24,
    firstTabBox.y + firstTabBox.height / 2,
    { steps: 4 },
  );
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(1);
  await page.evaluate(
    ({ x, y }) => {
      window.dispatchEvent(
        new PointerEvent("pointermove", {
          pointerId: 1,
          pointerType: "mouse",
          isPrimary: true,
          button: 0,
          buttons: 0,
          bubbles: true,
          cancelable: true,
          clientX: x,
          clientY: y,
        }),
      );
    },
    {
      x: firstTabBox.x + firstTabBox.width / 2 + 48,
      y: firstTabBox.y + firstTabBox.height / 2,
    },
  );
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(0);
  await page.mouse.up();

  // 4. Tabs (PointerSensor): window blur cancels an active drag immediately.
  await page.mouse.move(
    firstTabBox.x + firstTabBox.width / 2,
    firstTabBox.y + firstTabBox.height / 2,
  );
  await page.mouse.down();
  await page.mouse.move(
    firstTabBox.x + firstTabBox.width / 2 + 24,
    firstTabBox.y + firstTabBox.height / 2,
    { steps: 4 },
  );
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(1);
  await page.evaluate(() => window.dispatchEvent(new Event("blur")));
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(0);
  await page.mouse.up();

  // 5. Tabs (PointerSensor): genuine hold-and-drag still reorders tabs cleanly.
  const tabIdsBefore = await tabs.evaluateAll((nodes) =>
    nodes.map((node) => node.getAttribute("id")),
  );
  const secondTabBox = (await tabs.nth(1).boundingBox())!;
  await page.mouse.move(
    firstTabBox.x + firstTabBox.width / 2,
    firstTabBox.y + firstTabBox.height / 2,
  );
  await page.mouse.down();
  await page.mouse.move(
    secondTabBox.x + secondTabBox.width * 0.75,
    secondTabBox.y + secondTabBox.height / 2,
    { steps: 8 },
  );
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(1);
  await page.mouse.up();
  await expect(mainStrip.locator(".workspace-tab.dragging")).toHaveCount(0);
  await expect
    .poll(() =>
      tabs.evaluateAll((nodes) => nodes.map((node) => node.getAttribute("id"))),
    )
    .toEqual([tabIdsBefore[1], tabIdsBefore[0]]);

  // 6. Agents sidebar (MouseSensor): out-of-order mouseup before mousedown + hover move must not drag.
  const sidebar = page.locator("#agent-sidebar");
  const groups = sidebar.locator(".agent-group");
  const firstAgentSelect = groups.first().locator(".agent-select");
  await firstAgentSelect.evaluate((button) => {
    const rect = button.getBoundingClientRect();
    const x = rect.left + rect.width / 2;
    const y = rect.top + rect.height / 2;
    const base = {
      button: 0,
      bubbles: true,
      cancelable: true,
      clientX: x,
      clientY: y,
    };
    const down = new MouseEvent("mousedown", { ...base, buttons: 1 });
    const up = new MouseEvent("mouseup", { ...base, buttons: 0 });
    button.dispatchEvent(up);
    button.dispatchEvent(down);
    window.dispatchEvent(
      new MouseEvent("mousemove", {
        ...base,
        buttons: 0,
        clientX: x,
        clientY: y + 60,
      }),
    );
  });
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(0);

  // 7. Agents sidebar (MouseSensor): Ctrl+Click must not enter drag.
  await firstAgentSelect.evaluate((button) => {
    const rect = button.getBoundingClientRect();
    const x = rect.left + rect.width / 2;
    const y = rect.top + rect.height / 2;
    const base = {
      button: 0,
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
      clientX: x,
      clientY: y,
    };
    button.dispatchEvent(new MouseEvent("mousedown", { ...base, buttons: 1 }));
    window.dispatchEvent(
      new MouseEvent("mousemove", {
        ...base,
        buttons: 1,
        clientX: x,
        clientY: y + 60,
      }),
    );
  });
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(0);

  // 8. Agents sidebar (MouseSensor): active drag cancels on mousemove with buttons=0 and on window blur.
  const firstAgentBox = (await firstAgentSelect.boundingBox())!;
  const secondAgentBox = (await groups
    .nth(1)
    .locator(".agent-select")
    .boundingBox())!;
  const dragX = firstAgentBox.x + firstAgentBox.width / 2;
  const dragY = firstAgentBox.y + firstAgentBox.height / 2;

  await page.mouse.move(dragX, dragY);
  await page.mouse.down();
  await page.mouse.move(dragX, dragY + 28, { steps: 5 });
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(1);
  await page.evaluate(
    ({ x, y }) => {
      window.dispatchEvent(
        new MouseEvent("mousemove", {
          button: 0,
          buttons: 0,
          bubbles: true,
          cancelable: true,
          clientX: x,
          clientY: y,
        }),
      );
    },
    { x: dragX, y: dragY + 50 },
  );
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(0);
  await page.mouse.up();
  await expect(groups.first()).toHaveCSS("transform", "none");

  await page.mouse.move(dragX, dragY);
  await page.mouse.down();
  await page.mouse.move(dragX, dragY + 28, { steps: 5 });
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(1);
  await page.evaluate(() => window.dispatchEvent(new Event("blur")));
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(0);
  await page.mouse.up();
  await expect(groups.first()).toHaveCSS("transform", "none");

  // 9. Agents sidebar (MouseSensor): genuine hold-and-drag still reorders agents cleanly.
  const agentIdsBefore = await groups.evaluateAll((nodes) =>
    nodes.map((node) => node.getAttribute("data-agent-id")),
  );
  await page.mouse.move(dragX, dragY);
  await page.mouse.down();
  await page.mouse.move(
    secondAgentBox.x + secondAgentBox.width / 2,
    secondAgentBox.y + secondAgentBox.height * 0.75,
    { steps: 8 },
  );
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(1);
  await page.mouse.up();
  await expect(sidebar.locator(".agent-group.dragging")).toHaveCount(0);
  await expect
    .poll(() =>
      groups.evaluateAll((nodes) =>
        nodes.map((node) => node.getAttribute("data-agent-id")),
      ),
    )
    .not.toEqual(agentIdsBefore);
});
