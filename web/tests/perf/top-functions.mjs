// Prints the top self-time functions of a .cpuprofile, and with --total the
// top inclusive-time functions (each function counted once per stack).
// Usage: node tests/perf/top-functions.mjs test-results-perf/typing.cpuprofile [limit] [--total]
import { readFileSync } from "node:fs";

const args = process.argv.slice(2);
const inclusive = args.includes("--total");
const [file, limit = "25"] = args.filter((arg) => arg !== "--total");
const profile = JSON.parse(readFileSync(file, "utf8"));
const byId = new Map(profile.nodes.map((node) => [node.id, node]));
const parent = new Map();
for (const node of profile.nodes)
  for (const child of node.children ?? []) parent.set(child, node.id);
const label = ({ functionName, url, lineNumber }) =>
  `${functionName || "(anonymous)"} ${url.split("/").pop() || ""}:${lineNumber + 1}`;
const time = new Map();
let total = 0;
profile.samples.forEach((id, index) => {
  const delta = (profile.timeDeltas[index] ?? 0) / 1000;
  total += delta;
  const names = new Set();
  for (let node = id; node !== undefined; node = inclusive ? parent.get(node) : undefined) {
    names.add(label(byId.get(node).callFrame));
    if (!inclusive) break;
  }
  for (const name of names) time.set(name, (time.get(name) ?? 0) + delta);
});
console.log(`${file}: ${total.toFixed(0)}ms sampled (${inclusive ? "inclusive" : "self"})`);
for (const [name, ms] of [...time].sort((a, b) => b[1] - a[1]).slice(0, Number(limit)))
  console.log(`${ms.toFixed(1).padStart(9)}ms ${((ms / total) * 100).toFixed(1).padStart(5)}%  ${name}`);
