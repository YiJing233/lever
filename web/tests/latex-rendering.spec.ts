import { expect, test, type Page } from "@playwright/test";
import {
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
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

test("renders LaTeX formulas in chat responses and Markdown previews without mangling currency or code", async ({
  page,
}) => {
  const { scope } = context();
  const hostDir = realpathSync(mkdtempSync(join(tmpdir(), "lever-latex-")));
  const docPath = join(hostDir, "formulas.md");
  writeFileSync(
    docPath,
    [
      "# 热度与衰减模型",
      "",
      String.raw`$$\text{Heat} = \exp\left(-\frac{\text{now} - \text{last\_used\_at}}{\text{stability\_hours}}\right)$$`,
      "",
      String.raw`当 $x > 0$ 且 \(\alpha + \beta = 1\) 时，价格区间 $5-$10 与路径 $HOME/$USER 保持纯文本。`,
      "",
      String.raw`\[`,
      String.raw`\begin{aligned}`,
      String.raw`f(x) &= \sum_{i=1}^{n} w_i \cdot \exp\left(-\frac{t - t_i}{\tau_i}\right) + \frac{\alpha_1 + \alpha_2 + \alpha_3 + \alpha_4 + \alpha_5 + \alpha_6 + \alpha_7 + \alpha_8}{\beta_1 + \beta_2 + \beta_3 + \beta_4 + \beta_5 + \beta_6} \\`,
      String.raw`g(x) &= \int_0^{\infty} e^{-sx} \, dx`,
      String.raw`\end{aligned}`,
      String.raw`\]`,
      "",
      "| 名称 | 公式 |",
      "| --- | --- |",
      String.raw`| 衰减 | $\exp(-t/\tau)$ |`,
      "",
      "```latex",
      String.raw`$$\text{raw\_code} = 1$$`,
      "```",
      "",
    ].join("\n"),
  );

  try {
    await createAgent(page, "LaTeX 渲染 Agent", scope);
    const chatPayload = [
      "热度公式：",
      "",
      String.raw`$$\text{Heat} = \exp\left(-\frac{\text{now} - \text{last\_used\_at}}{\text{stability\_hours}}\right)$$`,
      "",
      String.raw`行内公式 $O(n \log n)$ 与 \(\alpha + \beta = 1\)，价格 $5 和 $10 保持原样。`,
      "",
      `完整推导：[formulas.md](${pathToFileURL(docPath).href})`,
    ].join("\n");

    await page.route(
      "**/api/messages",
      async (route) => {
        const response = await route.fetch({
          postData: {
            ...route.request().postDataJSON(),
            text: chatPayload,
          },
        });
        await route.fulfill({ response });
      },
      { times: 1 },
    );

    await send(page, "展示公式");

    const response = page
      .locator(".run-content")
      .last()
      .locator(".chat-response");
    await expect(response.locator(".katex-display")).toHaveCount(1);
    await expect(response.locator(".katex")).toHaveCount(3);
    await expect(response.locator(".katex-error")).toHaveCount(0);
    await expect(response).toContainText("$5 和 $10 保持原样");
    await expect(response).not.toContainText(String.raw`\frac{`, {
      useInnerText: true,
    });

    // Verify KaTeX CSS is loaded: hidden MathML is 1px clipped and fraction bar uses foreground color.
    const readMathStyle = (root: Element) => {
      const display = root.querySelector(".katex-display") as HTMLElement;
      const mathml = display.querySelector(".katex-mathml") as HTMLElement;
      const fracLine = display.querySelector(".frac-line") as HTMLElement;
      const displayStyle = getComputedStyle(display);
      const fracStyle = getComputedStyle(fracLine);
      const mathmlRect = mathml.getBoundingClientRect();
      return {
        mathmlWidth: mathmlRect.width,
        mathmlHeight: mathmlRect.height,
        fracBorderStyle: fracStyle.borderBottomStyle,
        fracBorderColor: fracStyle.borderBottomColor,
        textColor: displayStyle.color,
      };
    };
    const chatMetrics = await response.evaluate(readMathStyle);
    expect(chatMetrics.mathmlWidth).toBeLessThanOrEqual(2);
    expect(chatMetrics.mathmlHeight).toBeLessThanOrEqual(2);
    expect(chatMetrics.fracBorderStyle).toBe("solid");
    expect(chatMetrics.fracBorderColor).toBe(chatMetrics.textColor);

    // Open the Markdown file preview and verify display, inline, table, code, and overflow handling.
    await response.getByRole("link", { name: "formulas.md" }).click();
    const preview = page.getByRole("tabpanel", {
      name: "formulas.md",
      exact: true,
    });
    await expect(preview).toBeVisible();
    await expect(preview.locator(".katex-display")).toHaveCount(2);
    await expect(preview.locator(".katex")).toHaveCount(5);
    await expect(preview.locator(".katex-error")).toHaveCount(0);
    await expect(preview).toContainText("$5-$10");
    await expect(preview).toContainText("$HOME/$USER");
    await expect(preview.locator("pre")).toContainText(
      String.raw`$$\text{raw\_code} = 1$$`,
    );

    // Wide equations scroll inside .katex-display rather than overflowing the Markdown pane.
    const overflowMetrics = await preview.evaluate((root) => {
      const pane = root.querySelector(".file-markdown") as HTMLElement;
      const displays = Array.from(
        root.querySelectorAll<HTMLElement>(".katex-display"),
      );
      return {
        paneOverflows: pane.scrollWidth > pane.clientWidth + 1,
        displaysOverflowX: displays.map((el) => getComputedStyle(el).overflowX),
      };
    });
    expect(overflowMetrics.paneOverflows).toBe(false);
    expect(overflowMetrics.displaysOverflowX).toEqual(["auto", "auto"]);

    // Verify dark theme keeps fraction bars and math legible against dark surfaces.
    await page.evaluate(() => document.documentElement.classList.add("dark"));
    const darkMetrics = await preview.evaluate(readMathStyle);
    expect(darkMetrics.fracBorderStyle).toBe("solid");
    expect(darkMetrics.fracBorderColor).toBe(darkMetrics.textColor);
    expect(darkMetrics.textColor).not.toBe(chatMetrics.textColor);
  } finally {
    rmSync(hostDir, { recursive: true, force: true });
  }
});
