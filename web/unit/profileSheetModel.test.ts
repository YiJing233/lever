import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  applyProjectToAgent,
  countActiveSetupCommands,
  mergeProfileSkills,
  projectContentSignature,
  snapshotProjectFields,
  toggleDisabledSkillName,
} from "../src/features/agents/profileSheetModel.ts";
import type { Agent, Project, SkillSource } from "../src/api/types.gen.ts";

describe("profileSheetModel", () => {
  it("merges user, scope, extra, and orphan disabled skills case-insensitively", () => {
    const sources: SkillSource[] = [
      {
        path: "/workspace/user/.agents/skills",
        skills: [
          {
            id: "u1",
            name: "execute",
            title: "Execute",
            description: "User execute",
            path: "/workspace/user/.agents/skills/execute",
            available: true,
            managed: false,
            agents: [],
          },
          {
            id: "u2",
            name: "ui",
            title: "UI",
            description: "User ui",
            path: "/workspace/user/.agents/skills/ui",
            available: true,
            managed: false,
            agents: [],
          },
          {
            id: "u3",
            name: "check-ideas",
            title: "Check Ideas",
            description: "",
            path: "/workspace/user/.agents/skills/check-ideas",
            available: true,
            managed: false,
            agents: [],
          },
        ],
      },
      {
        path: "/repo/.agents/skills",
        scopeRootId: "r1",
        skills: [
          {
            id: "s1",
            name: "UI",
            title: "Project UI",
            description: "Project override",
            path: "/repo/.agents/skills/ui",
            available: true,
            managed: false,
            agents: [],
          },
        ],
      },
    ];

    const merged = mergeProfileSkills({
      sources,
      attachedPaths: ["/opt/extra/release-publisher"],
      disabledNames: ["Check-Ideas", "legacy-skill"],
    });

    assert.deepEqual(
      merged.map((item) => [item.name, item.origin, item.enabled]),
      [
        ["release-publisher", "extra", true],
        ["UI", "scope", true],
        ["execute", "user", true],
        ["check-ideas", "user", false],
        ["legacy-skill", "disabled", false],
      ],
    );
    assert.equal(merged[0].attachedPath, "/opt/extra/release-publisher");
  });

  it("toggles disabled skill names without duplicates regardless of casing", () => {
    const afterDisable = toggleDisabledSkillName(["Alpha"], "beta", false);
    assert.deepEqual(afterDisable, ["Alpha", "beta"]);

    const deduped = toggleDisabledSkillName(afterDisable, "ALPHA", false);
    assert.deepEqual(deduped, ["beta", "ALPHA"]);

    const afterEnable = toggleDisabledSkillName(deduped, "alpha", true);
    assert.deepEqual(afterEnable, ["beta"]);
  });

  it("produces normalized project signatures and deep-copies shared fields to linked agents", () => {
    const project: Project = {
      id: "p1",
      name: "  lever-core  ",
      roots: [{ id: "r1", path: "/workspace/dev/lever" }],
      primaryRootId: "r1",
      worktreeSetup: { b: " go test ", a: "pnpm i", empty: "   " },
      changeActions: [
        {
          id: "a1",
          label: " Deploy ",
          prompt: " deploy {{branch}} ",
          mode: "send",
          enabled: true,
        },
      ],
      createdAt: "2026-01-01T00:00:00Z",
      updatedAt: "2026-01-01T00:00:00Z",
    };

    const reordered: Project = {
      ...project,
      name: "lever-core",
      updatedAt: "2026-02-02T00:00:00Z",
      worktreeSetup: { a: "pnpm i", b: "go test" },
      changeActions: [
        {
          id: "a1",
          label: "Deploy",
          prompt: "deploy {{branch}}",
          mode: "send",
          enabled: true,
        },
      ],
    };

    const fmt = (raw: string) => raw.replace("/workspace/dev", "~");
    assert.equal(
      projectContentSignature(project, fmt),
      projectContentSignature(reordered, fmt),
    );
    assert.equal(countActiveSetupCommands(project.worktreeSetup), 2);

    const snap = snapshotProjectFields(project);
    snap.roots[0].path = "/mutated";
    assert.equal(project.roots[0].path, "/workspace/dev/lever");

    const linkedAgent: Agent = {
      id: "ag1",
      name: "Coder",
      archived: false,
      createdAt: "",
      updatedAt: "",
      profile: {
        projectId: "p1",
        instructions: "stay sharp",
        provider: "claude",
        model: "",
        permission: "",
        roots: [{ id: "old", path: "/old" }],
        primaryRootId: "old",
        skills: [],
        delegations: [],
      },
    };
    const otherAgent: Agent = {
      ...linkedAgent,
      id: "ag2",
      profile: { ...linkedAgent.profile, projectId: "p2" },
    };

    const synced = applyProjectToAgent(linkedAgent, reordered);
    assert.equal(synced.profile.roots[0].path, "/workspace/dev/lever");
    assert.equal(synced.profile.changeActions?.[0].label, "Deploy");
    assert.equal(synced.profile.instructions, "stay sharp");
    assert.equal(applyProjectToAgent(otherAgent, reordered), otherAgent);
  });
});
