import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  buildFileHint,
  fileNameFromPath,
  visibleUserMessage,
  visibleUserPreview,
} from "./src/attachmentHint.ts";

describe("attachment hint display", () => {
  it("keeps workspace paths for the bot and filenames for people", () => {
    const hint = buildFileHint(["inbox/picker-note.txt", "inbox/粘贴图片.png"]);
    const visible = visibleUserMessage(`请看这两个文件${hint}`);
    assert.equal(visible.text, "请看这两个文件");
    assert.deepEqual(visible.files, ["picker-note.txt", "粘贴图片.png"]);
    assert.equal(visibleUserPreview(`请看这两个文件${hint}`), "请看这两个文件（附件：picker-note.txt、粘贴图片.png）");
  });

  it("shows only attachment names when the user sent files without text", () => {
    const hint = buildFileHint(["inbox/全部项目列表_管理员视角.xlsx"]);
    assert.deepEqual(visibleUserMessage(hint.trim()).files, ["全部项目列表_管理员视角.xlsx"]);
    assert.equal(visibleUserMessage(hint.trim()).text, "");
  });

  it("leaves ordinary messages unchanged", () => {
    assert.deepEqual(visibleUserMessage("只回复两个字：收到"), {
      text: "只回复两个字：收到",
      files: [],
    });
    assert.equal(fileNameFromPath("inbox/note.txt"), "note.txt");
  });
});
