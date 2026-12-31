import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  clipboardUploadFiles,
  namedPasteFile,
  uploadErrorMessage,
  uploadTooLarge,
} from "./src/composerPaste.ts";

describe("composer paste uploads", () => {
  it("renames unnamed clipboard images", () => {
    const file = new File([Uint8Array.from([1, 2, 3])], "", { type: "image/png" });
    assert.equal(namedPasteFile(file).name, "粘贴图片.png");
  });

  it("keeps a real filename from the clipboard", () => {
    const file = new File(["hello"], "note.txt", { type: "text/plain" });
    assert.equal(namedPasteFile(file).name, "note.txt");
  });

  it("reads image files from clipboard data", () => {
    const file = new File([Uint8Array.from([137, 80])], "", { type: "image/png" });
    const data = {
      files: [file],
      items: [],
    } as unknown as DataTransfer;
    const files = clipboardUploadFiles(data);
    assert.equal(files.length, 1);
    assert.equal(files[0].name, "粘贴图片.png");
  });

  it("hides raw not found upload errors", () => {
    assert.equal(uploadErrorMessage(new Error('{"error":"not found"}')), "上传失败，请重试");
    assert.equal(uploadErrorMessage(new Error("文件是空的")), "文件是空的");
  });

  it("flags files over 20MB", () => {
    const file = { size: 20 * 1024 * 1024 + 1 } as File;
    assert.equal(uploadTooLarge(file), true);
  });
});
