import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  findArtifactForFilename,
  isWorkspaceFilename,
  splitWorkspaceFilenames,
} from "./src/workspaceFileLink.ts";

describe("workspace file links in chat", () => {
  it("recognizes the Excel filename from the bot reply", () => {
    assert.equal(isWorkspaceFilename("项目列表_我负责_20261231.xlsx"), true);
    assert.equal(isWorkspaceFilename("随便一段话"), false);
    assert.equal(isWorkspaceFilename("report.xlsx.exe"), false);
  });

  it("splits a backticked filename out of surrounding text", () => {
    const parts = splitWorkspaceFilenames("文件：`项目列表_我负责_20261231.xlsx`（约 6KB）");
    assert.deepEqual(parts, [
      { type: "text", text: "文件：" },
      { type: "file", text: "项目列表_我负责_20261231.xlsx" },
      { type: "text", text: "（约 6KB）" },
    ]);
  });

  it("matches an artifact by file name even when the path has a folder", () => {
    const hit = findArtifactForFilename(
      [
        { name: "项目列表_我负责_20261231.xlsx", path: "sess_b99289e80bb5/项目列表_我负责_20261231.xlsx" },
        { name: "other.csv", path: "other.csv" },
      ],
      "项目列表_我负责_20261231.xlsx",
    );
    assert.equal(hit?.path, "sess_b99289e80bb5/项目列表_我负责_20261231.xlsx");
    assert.equal(findArtifactForFilename([], "项目列表_我负责_20261231.xlsx"), null);
  });
});
