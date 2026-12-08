import assert from "node:assert/strict";
import test from "node:test";
import {
  formatCaptureError,
  type CaptureErrorKey,
} from "../src/features/diff/captureError.ts";

const messages: Record<CaptureErrorKey, string> = {
  "diff.captureFailed": "变更预览不可用",
  "diff.captureTimedOut": "变更预览不可用：扫描工作区超时（不影响对话和文件修改）",
  "diff.captureCloudIndex": "变更预览不可用：Git 索引尚未下载到本地",
};

const t = (key: CaptureErrorKey) => messages[key];

test("formatCaptureError translates timeout and cloud-only index errors", () => {
  assert.equal(
    formatCaptureError("capture workspace: context deadline exceeded", t),
    messages["diff.captureTimedOut"],
  );
  assert.equal(
    formatCaptureError(
      "capture workspace: Git index is stored only in the cloud",
      t,
    ),
    messages["diff.captureCloudIndex"],
  );
  assert.equal(
    formatCaptureError("capture tree: permission denied", t),
    "变更预览不可用: capture tree: permission denied",
  );
});
