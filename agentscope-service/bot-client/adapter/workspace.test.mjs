import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { prepareWorkspace, readMemory, rememberTurn } from "./workspace.mjs";

test("never creates or writes legacy disk Memory/ files after prepareWorkspace or rememberTurn", () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "bot-memory-"));
  prepareWorkspace(root);
  rememberTurn(root, {
    userText: "请记住我喜欢先给结论",
    assistantText: "结论：已记下你的偏好。",
  });
  assert.equal(fs.existsSync(path.join(root, "Memory")), false);
  assert.equal(fs.existsSync(path.join(root, "Memory", "MEMORY.md")), false);
  assert.equal(fs.existsSync(path.join(root, "Memory", "conversation.md")), false);
  const memory = readMemory(root);
  assert.equal(memory.index, "");
  assert.deepEqual(memory.files, []);
});
