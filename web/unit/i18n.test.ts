import assert from "node:assert/strict";
import { test } from "node:test";
import { enUS } from "../src/i18n/en-US.ts";
import { zhCN } from "../src/i18n/zh-CN.ts";

test("hub.* translation keys have full zh-CN and en-US parity", () => {
  const zhHub = Object.keys(zhCN).filter((k) => k.startsWith("hub.")).sort();
  const enHub = Object.keys(enUS).filter((k) => k.startsWith("hub.")).sort();

  assert.ok(zhHub.length > 80, `expected >80 hub.* keys, got ${zhHub.length}`);
  assert.deepEqual(zhHub, enHub);

  for (const key of zhHub) {
    const zhVal = zhCN[key as keyof typeof zhCN];
    const enVal = enUS[key as keyof typeof enUS];
    assert.ok(zhVal.trim().length > 0, `empty zh-CN value for ${key}`);
    assert.ok(enVal.trim().length > 0, `empty en-US value for ${key}`);
  }
});
