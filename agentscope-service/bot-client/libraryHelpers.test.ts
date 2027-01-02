import assert from "node:assert/strict";
import test from "node:test";
import {
  buildLibraryFiles,
  extractChatLinks,
  filterLibraryItems,
  isImagePath,
  librarySourceOfPath,
  parseLibraryShare,
  shareLibraryPath,
  sortLibraryFiles,
} from "./src/libraryHelpers.ts";

test("librarySourceOfPath distinguishes inbox uploads", () => {
  assert.equal(librarySourceOfPath("inbox/a.png"), "聊天上传");
  assert.equal(librarySourceOfPath("outbox/report.md"), "产出");
});

test("buildLibraryFiles hides removed and keeps sources", () => {
  const items = buildLibraryFiles(
    [
      { name: "a.md", path: "outbox/a.md" },
      { name: "b.png", path: "inbox/b.png" },
      { name: "gone.md", path: "outbox/gone.md" },
    ],
    ["outbox/gone.md"],
  );
  assert.equal(items.length, 2);
  assert.equal(items[0].source, "产出");
  assert.equal(items[1].source, "聊天上传");
});

test("extractChatLinks dedupes urls", () => {
  const links = extractChatLinks([
    { id: "1", text: "see https://example.com/sop and https://example.com/sop." },
    { id: "2", content: "also https://example.com/other" },
  ]);
  assert.equal(links.length, 2);
});

test("filter and star sort", () => {
  const files = buildLibraryFiles([
    { name: "z.md", path: "outbox/z.md" },
    { name: "a.md", path: "outbox/a.md" },
  ]);
  const sorted = sortLibraryFiles(files, ["outbox/z.md"]);
  assert.equal(sorted[0].path, "outbox/z.md");
  assert.equal(filterLibraryItems(sorted, "a.md").length, 1);
  assert.equal(isImagePath("inbox/x.PNG"), true);
  const share = shareLibraryPath("bot1", "outbox/a.md");
  assert.ok(share.includes("/library/share?"));
  assert.ok(!share.includes("/api/"));
  assert.ok(!share.includes("/artifacts/content"));
});

test("share link is a frontend page and parses back", () => {
  const url = new URL(shareLibraryPath("bot 1", "inbox/图.png"), "http://localhost");
  assert.equal(url.pathname, "/library/share");
  const parsed = parseLibraryShare(url.pathname, url.search);
  assert.deepEqual(parsed, { bot: "bot 1", path: "inbox/图.png" });
  assert.equal(parseLibraryShare("/api/plaza/bots/bot1/artifacts/content", "?path=outbox/a.md"), null);
  assert.equal(parseLibraryShare("/library/share", "?bot=bot1&path=../secret"), null);
  assert.equal(parseLibraryShare("/library/share", "?bot=bot1"), null);
});
