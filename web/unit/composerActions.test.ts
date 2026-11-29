import assert from "node:assert/strict";
import { test } from "node:test";
import { runtimeOptions } from "../src/features/chat/composerActions.ts";

test("runtimeOptions filters enabled and disabled skills while keeping core and built-in commands", () => {
  const options = runtimeOptions(
    [
      { name: "grill-me", description: "Interview me to align on a plan." },
      { name: "compact", description: "Summarize the current conversation" },
      { name: "goal", argumentHint: "objective", description: "Work toward a goal" },
      { name: "agy-customizations", description: "Built-in customization guide" },
      { name: "internal-search", description: "Internal search skill" },
      { name: "Project-Skill", description: "Workspace skill" },
      { name: "disabled-skill", description: "Disabled user skill" },
      { name: "plugin:disabled-short", description: "Disabled namespaced skill" },
      { name: "model", description: "Reserved command" },
      { name: "GRILL-ME", description: "Case duplicate" },
    ],
    {
      skills: ["internal-search", "project-skill", "goal"],
      disabledSkills: ["disabled-skill", "disabled-short", "compact"],
    },
  );

  assert.deepEqual(
    options.map((option) => option.name),
    ["/compact", "/goal", "/grill-me", "/agy-customizations"],
  );
  assert.equal(options[1]?.description, "objective · Work toward a goal");
});
