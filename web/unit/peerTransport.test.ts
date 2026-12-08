import assert from "node:assert/strict";
import test from "node:test";
import {
  apiBaseUrl,
  apiUrl,
  peerEventsUrl,
  peerRealtimeConfig,
  setPeerNode,
} from "../src/api/peerTransport.ts";

const sampleNode = {
  nodeId: "node-ssh-1",
  name: "devbox-1",
  online: true,
  draining: false,
  accessLevel: "admin" as const,
  features: ["peer_v1", "fs_v1", "terminal_v1", "agent_manage_v1"],
  exposedCount: 1,
};

test("peerRealtimeConfig uses local /api/realtime when spaceId is empty (Desktop SSH/LAN mode)", () => {
  try {
    setPeerNode({
      nodeId: sampleNode.nodeId,
      node: sampleNode,
      spaceId: "",
    });
    const cfg = peerRealtimeConfig();
    assert.equal(cfg.wsPath, "/api/realtime");
    assert.equal(cfg.overviewChannel, "node:node-ssh-1:overview");
    assert.equal(cfg.worksChannel, "node:node-ssh-1:works");
    assert.equal(cfg.chatChannel("c1"), "node:node-ssh-1:chat:c1");
    assert.equal(cfg.liveChannel("c1"), "node:node-ssh-1:live:c1");
    assert.equal(apiBaseUrl(), "/api/nodes/node-ssh-1");
    assert.equal(apiUrl("/avatars/abc"), "/api/nodes/node-ssh-1/avatars/abc");
    assert.equal(
      apiUrl("/nodes/other/overview"),
      "/api/nodes/other/overview",
    );
    assert.equal(
      peerEventsUrl(42),
      "/api/nodes/node-ssh-1/events?live=1&toolOutput=lazy&after=42",
    );
  } finally {
    setPeerNode(null);
  }
});

test("peerRealtimeConfig uses space realtime endpoint when spaceId is set (Hub mode)", () => {
  try {
    setPeerNode({
      nodeId: sampleNode.nodeId,
      node: sampleNode,
      spaceId: "space-42",
    });
    const cfg = peerRealtimeConfig();
    assert.equal(cfg.wsPath, "/api/spaces/space-42/realtime");
    assert.equal(cfg.overviewChannel, "node:node-ssh-1:overview");
  } finally {
    setPeerNode(null);
  }
});

test("peerRealtimeConfig falls back to local channels when no peer is active", () => {
  setPeerNode(null);
  const cfg = peerRealtimeConfig();
  assert.equal(cfg.wsPath, "/api/realtime");
  assert.equal(cfg.overviewChannel, "local:overview");
  assert.equal(cfg.worksChannel, "local:works");
  assert.equal(cfg.chatChannel("c1"), "local:chat:c1");
  assert.equal(cfg.liveChannel("c1"), "local:live:c1");
});
