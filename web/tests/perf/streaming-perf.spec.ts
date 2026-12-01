import { randomUUID } from "node:crypto";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import type { Agent, Overview, Run } from "../../src/api/types.gen";

// Streaming responsiveness benchmark. Run with `pnpm test:perf`.
// Four chats stream "[stream-load]" runs from fakeruntime while the page types
// into a fifth chat's composer and switches between seeded conversations.

const streamSeconds = 60;
const seedTurns = 4;
const seedSeconds = 4;
const switches = 10;
const typed =
  "the quick brown fox jumps over the lazy dog while the agents keep streaming long answers, " +
  "tool output and code blocks into the background chats right now ok";

type Span = { start: number; end: number };

declare global {
  interface Window {
    __perf: {
      longTasks: { start: number; duration: number }[];
      events: { name: string; start: number; duration: number }[];
      sse: { at: number; chars: number }[];
      keyLatency: { at: number; latency: number }[];
      clickAt: number;
    };
  }
}

function fixtureContext() {
  return JSON.parse(
    readFileSync(
      process.env.LEVER_TEST_CONTEXT ?? "../output/e2e/context.json",
      "utf8",
    ),
  ) as { url: string; scope: string };
}

// Collects long tasks, slow events, keystroke-to-frame latency and SSE
// traffic from page start; windows are selected afterwards by timestamp.
function instrument() {
  const perf: Window["__perf"] = {
    longTasks: [],
    events: [],
    sse: [],
    keyLatency: [],
    clickAt: 0,
  };
  window.__perf = perf;
  new PerformanceObserver((list) => {
    for (const entry of list.getEntries())
      perf.longTasks.push({ start: entry.startTime, duration: entry.duration });
  }).observe({ type: "longtask", buffered: true });
  new PerformanceObserver((list) => {
    for (const entry of list.getEntries())
      perf.events.push({
        name: entry.name,
        start: entry.startTime,
        duration: entry.duration,
      });
  }).observe({
    type: "event",
    buffered: true,
    durationThreshold: 16,
  } as PerformanceObserverInit);
  addEventListener(
    "keydown",
    (event) => {
      const at = event.timeStamp;
      requestAnimationFrame(() =>
        setTimeout(() =>
          perf.keyLatency.push({ at, latency: performance.now() - at }),
        ),
      );
    },
    { capture: true },
  );
  addEventListener(
    "pointerdown",
    (event) => {
      perf.clickAt = event.timeStamp;
    },
    { capture: true },
  );
  const Native = window.EventSource;
  window.EventSource = class extends Native {
    constructor(url: string | URL, init?: EventSourceInit) {
      super(url, init);
      if (!String(url).includes("/api/events")) return;
      const record = (event: MessageEvent<string>) => {
        perf.sse.push({ at: performance.now(), chars: event.data.length });
      };
      this.addEventListener("message", record);
      this.addEventListener("run-progress", record);
    }
  };
}

function stats(values: number[]) {
  const sorted = [...values].sort((a, b) => a - b);
  const pick = (q: number) =>
    sorted.length
      ? Math.round(
          sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))],
        )
      : 0;
  return {
    count: sorted.length,
    p50: pick(0.5),
    p95: pick(0.95),
    max: Math.round(sorted.at(-1) ?? 0),
  };
}

async function summarize(page: Page, span: Span) {
  const perf = await page.evaluate(() => window.__perf);
  const inside = (at: number) => at >= span.start && at <= span.end;
  const longTasks = perf.longTasks.filter((task) => inside(task.start));
  const keyEvents = perf.events.filter(
    (event) =>
      inside(event.start) &&
      ["keydown", "keypress", "input", "keyup", "beforeinput"].includes(
        event.name,
      ),
  );
  const sse = perf.sse.filter((message) => inside(message.at));
  const seconds = (span.end - span.start) / 1000;
  return {
    durationMs: Math.round(span.end - span.start),
    longTasks: {
      count: longTasks.length,
      totalMs: Math.round(longTasks.reduce((sum, t) => sum + t.duration, 0)),
      maxMs: Math.round(Math.max(0, ...longTasks.map((t) => t.duration))),
    },
    // Event Timing only reports events of at least 16ms.
    slowKeyEvents: stats(keyEvents.map((event) => event.duration)),
    keyToFrame: stats(
      perf.keyLatency
        .filter((entry) => inside(entry.at))
        .map((entry) => entry.latency),
    ),
    sse: {
      messages: sse.length,
      chars: sse.reduce((sum, m) => sum + m.chars, 0),
      charsPerSecond: Math.round(
        sse.reduce((sum, m) => sum + m.chars, 0) / seconds,
      ),
    },
  };
}

test("streaming responsiveness benchmark", async ({ page }) => {
  const { url, scope } = fixtureContext();
  await page.addInitScript(instrument);
  await page.goto(url);

  const agentResponse = await page.request.post("/api/agents", {
    data: {
      name: "Perf Agent",
      profile: {
        provider: "codex",
        roots: [{ id: "root", path: scope }],
        primaryRootId: "root",
        permission: "ask",
        instructions: "",
        skills: [],
        delegations: [],
      },
    },
  });
  expect(agentResponse.ok()).toBe(true);
  const agent = (await agentResponse.json()) as Agent;
  const createChat = async (title: string) => {
    const res = await page.request.post("/api/chats", {
      data: { agentId: agent.id, title },
    });
    expect(res.ok()).toBe(true);
    return ((await res.json()) as { id: string }).id;
  };
  const send = async (chatId: string, text: string, sessionId?: string) => {
    const res = await page.request.post("/api/messages", {
      data: {
        chatId,
        sessionId,
        commandId: randomUUID(),
        operation: "main",
        text,
      },
    });
    expect(res.ok()).toBe(true);
    return (await res.json()) as Run;
  };
  const completed = async (run: Run) => {
    await expect
      .poll(
        async () => {
          const data = (await (
            await page.request.get(`/api/sessions/${run.sessionId}/runs`)
          ).json()) as { runs: Run[] };
          return data.runs.find((item) => item.id === run.id)?.status;
        },
        { intervals: [250], timeout: 60_000 },
      )
      .toBe("completed");
    return run;
  };

  // Seed history: several long turns per chat, plus a short one for typing.
  const history = await Promise.all(
    Array.from({ length: 4 }, async (_, index) => {
      const chatId = await createChat(`History ${index + 1}`);
      let last: Run | undefined;
      for (let turn = 1; turn <= seedTurns; turn++)
        last = await completed(
          await send(
            chatId,
            `[stream-load:${seedSeconds}] Seed turn ${turn}`,
            last?.sessionId,
          ),
        );
      return { chatId, sessionId: last!.sessionId, lastRunId: last!.id };
    }),
  );
  const typingChat = await createChat("Typing");
  const typingRun = await completed(await send(typingChat, "Hello"));

  // Mark everything read so opening a chat lands on its latest message.
  const overview = (await (
    await page.request.get("/api/overview")
  ).json()) as Overview;
  const readRes = await page.request.post("/api/sessions/read", {
    data: {
      items: overview.conversations.map((item) => ({
        sessionId: item.id,
        sequence: item.unreadSequence,
      })),
    },
  });
  expect(readRes.ok()).toBe(true);

  await page.reload();
  const sidebar = page.locator("#agent-sidebar");
  const agentGroup = sidebar.locator(`[data-agent-id="${agent.id}"]`);
  await expect(agentGroup).toBeVisible();
  if ((await agentGroup.getAttribute("aria-expanded")) === "false")
    await agentGroup.getByRole("button").first().click();
  const row = (sessionId: string) =>
    sidebar.locator(`button[data-session-id="${sessionId}"]`);

  const switchTo = async (target: (typeof history)[number]) => {
    const button = row(target.sessionId);
    await button.scrollIntoViewIfNeeded();
    await button.click();
    const handle = await page.waitForFunction(
      ({ chatId, runId }) => {
        const panel = document.getElementById(`panel-${chatId}`);
        if (panel?.dataset.visible !== "true") return false;
        const run = panel.querySelector(`[data-run-id="${runId}"]`);
        const scroller = panel.querySelector(".chat-scroll");
        if (!run || !scroller) return false;
        if (!run.textContent?.includes("Stream load finished")) return false;
        const a = run.getBoundingClientRect();
        const b = scroller.getBoundingClientRect();
        if (a.height === 0 || a.bottom <= b.top || a.top >= b.bottom)
          return false;
        return performance.now() - window.__perf.clickAt;
      },
      { chatId: target.chatId, runId: target.lastRunId },
      { polling: "raf", timeout: 30_000 },
    );
    return (await handle.jsonValue()) as number;
  };
  const now = () => page.evaluate(() => performance.now());
  // PERF_CPU_THROTTLE=4 approximates a slower machine or a busier webview.
  const throttle = Number(process.env.PERF_CPU_THROTTLE ?? 1);
  if (throttle > 1)
    await (await page.context().newCDPSession(page)).send(
      "Emulation.setCPUThrottlingRate",
      { rate: throttle },
    );
  // PERF_CPU_PROFILE=1 saves a .cpuprofile per phase. Summarize one with
  // `node tests/perf/top-functions.mjs test-results-perf/typing.cpuprofile`.
  const cdp = process.env.PERF_CPU_PROFILE
    ? await page.context().newCDPSession(page)
    : undefined;
  if (cdp) {
    await cdp.send("Profiler.enable");
    await cdp.send("Profiler.setSamplingInterval", { interval: 200 });
  }
  const profiled = async <T,>(name: string, phase: () => Promise<T>) => {
    if (!cdp) return phase();
    await cdp.send("Profiler.start");
    const result = await phase();
    const { profile } = await cdp.send("Profiler.stop");
    mkdirSync("test-results-perf", { recursive: true });
    writeFileSync(`test-results-perf/${name}.cpuprofile`, JSON.stringify(profile));
    return result;
  };

  // Start concurrent long runs in four other chats.
  const loadRuns = await Promise.all(
    Array.from({ length: 4 }, async (_, index) =>
      send(
        await createChat(`Load ${index + 1}`),
        `[stream-load:${streamSeconds}] Load ${index + 1}`,
      ),
    ),
  );
  await page.waitForTimeout(3_000);
  const loadStart = await now();

  // First visit of each seeded chat under load.
  const firstVisit: number[] = [];
  for (const target of history) firstVisit.push(await switchTo(target));

  // Type into the composer of a fifth chat.
  await row(typingRun.sessionId).click();
  const composer = page
    .locator(`#panel-${typingChat}`)
    .getByRole("textbox", { name: "发送消息", exact: true });
  await composer.click();
  const typingStart = await now();
  await profiled("typing", async () => {
    await page.keyboard.type(typed, { delay: 30 });
    await page.waitForTimeout(200);
  });
  const typingEnd = await now();
  await expect(composer).toContainText(typed.slice(-20));

  // Switch between already visited conversations.
  const switchStart = await now();
  const switchLatency: number[] = [];
  await profiled("switching", async () => {
    for (let index = 0; index < switches; index++)
      switchLatency.push(await switchTo(history[index % history.length]));
  });
  const switchEnd = await now();

  const runs = await Promise.all(
    loadRuns.map(async (run) => {
      const data = (await (
        await page.request.get(`/api/sessions/${run.sessionId}/runs`)
      ).json()) as { runs: Run[] };
      return data.runs.find((item) => item.id === run.id)?.status;
    }),
  );
  expect(runs.every((status) => status === "running")).toBe(true);

  const result = {
    throttle,
    typing: await summarize(page, { start: typingStart, end: typingEnd }),
    switching: {
      firstVisit: stats(firstVisit),
      revisit: stats(switchLatency),
      samples: switchLatency.map(Math.round),
      ...(await summarize(page, { start: switchStart, end: switchEnd })),
    },
    underLoad: await summarize(page, { start: loadStart, end: switchEnd }),
  };
  const line = JSON.stringify(result);
  console.log(`PERF_RESULT ${line}`);
  mkdirSync("test-results-perf", { recursive: true });
  writeFileSync("test-results-perf/result.json", `${line}\n`);
});
