import assert from "node:assert/strict";
import test from "node:test";
import {
  resolveHtmlPreviewFrameTarget,
  resolveHtmlPreviewNavigation,
} from "../src/features/files/preview/htmlPreviewNavigation.ts";

const origin = "http://127.0.0.1:4123";

test("resolveHtmlPreviewNavigation switches run preview options including current option and fragment", () => {
  const current =
    "/api/runs/run-1/preview?kind=html&path=docs%2Fmockups%2Fagent-profile%2Foption-1-linear-sheet.html";

  assert.deepEqual(
    resolveHtmlPreviewNavigation(
      current,
      "?kind=html&path=docs%2Fmockups%2Fagent-profile%2Foption-2-layered-blueprint.html#tab=2",
      origin,
    ),
    {
      src: "/api/runs/run-1/preview?kind=html&path=docs%2Fmockups%2Fagent-profile%2Foption-2-layered-blueprint.html#tab=2",
      path: "docs/mockups/agent-profile/option-2-layered-blueprint.html",
      hash: "#tab=2",
      title: "option-2-layered-blueprint.html",
    },
  );

  assert.deepEqual(
    resolveHtmlPreviewNavigation(
      current,
      "?kind=html&path=docs%2Fmockups%2Fagent-profile%2Foption-1-linear-sheet.html",
      origin,
    ),
    {
      src: current,
      path: "docs/mockups/agent-profile/option-1-linear-sheet.html",
      hash: "",
      title: "option-1-linear-sheet.html",
    },
  );

  assert.equal(
    resolveHtmlPreviewNavigation(
      current,
      "?kind=html&path=docs%2Fmockups%2Ftopic-composer-toggle%2Findex.html",
      origin,
    )?.title,
    "topic-composer-toggle/index.html",
  );
});

test("resolveHtmlPreviewNavigation preserves endpoint query scope and ignores forged mode overrides", () => {
  const current =
    "/api/agents/agent-1/file?root=root-1&rootPath=%2Frepo&path=docs%2Foption-1.html&preview=html&revision=3&version=v9";
  const next = resolveHtmlPreviewNavigation(
    current,
    "?root=other&download=true&raw=true&info=true&path=docs%2Foption-2.html",
    origin,
  );
  assert.deepEqual(next, {
    src: "/api/agents/agent-1/file?root=root-1&rootPath=%2Frepo&path=docs%2Foption-2.html&preview=html",
    path: "docs/option-2.html",
    hash: "",
    title: "option-2.html",
  });

  // Hub/node proxied run previews work with the same query-only href.
  const remote =
    "/api/spaces/s1/nodes/n1/runs/r1/preview?kind=html&path=docs%2Foption-1.html";
  assert.equal(
    resolveHtmlPreviewNavigation(
      remote,
      "?kind=image&path=docs%2Foption-2.html",
      origin,
    )?.src,
    "/api/spaces/s1/nodes/n1/runs/r1/preview?kind=html&path=docs%2Foption-2.html",
  );
});

test("resolveHtmlPreviewNavigation enforces attachment, scoped file, and host directory boundaries", () => {
  const attachment =
    "/api/attachments/att-1/preview?kind=html&path=report.html";
  assert.equal(
    resolveHtmlPreviewNavigation(
      attachment,
      "?kind=html&path=report.html#top",
      origin,
    )?.src,
    "/api/attachments/att-1/preview?kind=html&path=report.html#top",
  );
  assert.equal(
    resolveHtmlPreviewNavigation(
      attachment,
      "?kind=html&path=other.html",
      origin,
    ),
    null,
  );

  const scopedFile =
    "/api/agents/a1/file?root=r1&path=docs%2Foption-1.html&preview=html";
  for (const bad of [
    "?path=/etc/passwd.html",
    "?path=../outside.html",
    "?path=docs//option-2.html",
    "?path=docs/notes.txt",
    "?path=docs/sub.html/",
    "https://evil.example/?path=docs/option-2.html",
    "/api/other?path=docs/option-2.html",
  ]) {
    assert.equal(resolveHtmlPreviewNavigation(scopedFile, bad, origin), null);
  }

  const hostFile =
    "/api/host-file?path=%2Ftmp%2Fmockups%2Foption-1.html&preview=html";
  assert.equal(
    resolveHtmlPreviewNavigation(
      hostFile,
      "?preview=html&path=%2Ftmp%2Fmockups%2Fsub%2Foption-2.html",
      origin,
      "/tmp/mockups/option-1.html",
    )?.path,
    "/tmp/mockups/sub/option-2.html",
  );
  for (const escaped of [
    "?preview=html&path=%2Ftmp%2Fother.html",
    "?preview=html&path=%2Ftmp%2Fmockups-2%2Fevil.html",
    "?preview=html&path=%2Ftmp%2Fmockups%2F..%2Fsecret.html",
  ]) {
    assert.equal(
      resolveHtmlPreviewNavigation(
        hostFile,
        escaped,
        origin,
        "/tmp/mockups/option-1.html",
      ),
      null,
    );
  }
});

test("resolveHtmlPreviewNavigation resolves dynamic relative HTML paths and nested bases", () => {
  const runIndex =
    "/api/runs/run-1/preview?kind=html&path=docs%2Fmockups%2Fbrowser-computer-mcp%2Findex.html";

  assert.deepEqual(
    resolveHtmlPreviewNavigation(
      runIndex,
      "option-a-settings-first.html#s2",
      origin,
    ),
    {
      src: "/api/runs/run-1/preview?kind=html&path=docs%2Fmockups%2Fbrowser-computer-mcp%2Foption-a-settings-first.html#s2",
      path: "docs/mockups/browser-computer-mcp/option-a-settings-first.html",
      hash: "#s2",
      title: "option-a-settings-first.html",
    },
  );

  assert.deepEqual(
    resolveHtmlPreviewNavigation(
      runIndex,
      "./sub/option%20%232.HTM?v=1#tab=2",
      origin,
    ),
    {
      src: "/api/runs/run-1/preview?kind=html&path=docs%2Fmockups%2Fbrowser-computer-mcp%2Fsub%2Foption+%232.HTM#tab=2",
      path: "docs/mockups/browser-computer-mcp/sub/option #2.HTM",
      hash: "#tab=2",
      title: "option #2.HTM",
    },
  );

  // Nested iframe resolves relative links against its own validated base query.
  const nested = resolveHtmlPreviewNavigation(
    runIndex,
    "detail.html#top",
    origin,
    undefined,
    "?kind=html&path=docs%2Fmockups%2Fbrowser-computer-mcp%2Fsub%2Fchild.html",
  );
  assert.equal(
    nested?.path,
    "docs/mockups/browser-computer-mcp/sub/detail.html",
  );
  assert.equal(nested?.hash, "#top");

  // Host-file directory boundary still holds for nested bases and parent traversals.
  const hostIndex =
    "/api/host-file?path=%2Ftmp%2Fmockups%2Findex.html&preview=html";
  assert.equal(
    resolveHtmlPreviewNavigation(
      hostIndex,
      "../sibling.html",
      origin,
      "/tmp/mockups/index.html",
      "?preview=html&path=%2Ftmp%2Fmockups%2Fsub%2Fchild.html",
    )?.path,
    "/tmp/mockups/sibling.html",
  );
  assert.equal(
    resolveHtmlPreviewNavigation(
      hostIndex,
      "../../outside.html",
      origin,
      "/tmp/mockups/index.html",
      "?preview=html&path=%2Ftmp%2Fmockups%2Fsub%2Fchild.html",
    ),
    null,
  );

  // Rejects escaping, encoded separators, schemes, and non-HTML files.
  for (const bad of [
    "",
    "   ",
    "#hash",
    "/abs.html",
    "//evil.example/a.html",
    "~/home.html",
    "https://evil.example/a.html",
    "javascript:alert(1)//.html",
    "data:text/html,hi",
    "../../../../outside.html",
    "%2e%2e/%2e%2e/%2e%2e/%2e%2e/outside.html",
    "sub%2fa.html",
    "sub%5ca.html",
    "sub\\a.html",
    "C:/a.html",
    "bad%ZZ.html",
    "dir.html/",
    "notes.txt",
  ]) {
    assert.equal(resolveHtmlPreviewNavigation(runIndex, bad, origin), null, bad);
  }
});

test("resolveHtmlPreviewFrameTarget strips hash for fetch and blocks attachments and visualizations", () => {
  const fileIndex =
    "/api/agents/a1/file?root=r1&path=docs%2Findex.html&preview=html&revision=4&version=v2";
  assert.deepEqual(
    resolveHtmlPreviewFrameTarget(fileIndex, "option-a.html#s1", origin),
    {
      src: "/api/agents/a1/file?root=r1&path=docs%2Foption-a.html&preview=html#s1",
      fetchSrc:
        "/api/agents/a1/file?root=r1&path=docs%2Foption-a.html&preview=html",
      base: "?root=r1&path=docs%2Foption-a.html&preview=html",
      path: "docs/option-a.html",
      hash: "#s1",
      title: "option-a.html",
    },
  );

  assert.equal(
    resolveHtmlPreviewFrameTarget(
      "/api/attachments/att-1/preview?kind=html&path=report.html",
      "report.html",
      origin,
    ),
    null,
  );
  assert.equal(
    resolveHtmlPreviewFrameTarget(
      "/api/visualizations?run=r1&path=docs%2Findex.html",
      "option-a.html",
      origin,
    ),
    null,
  );
  assert.equal(
    resolveHtmlPreviewFrameTarget(
      "/api/runs/r1/preview?kind=visualization&path=docs%2Findex.html",
      "option-a.html",
      origin,
    ),
    null,
  );
});
