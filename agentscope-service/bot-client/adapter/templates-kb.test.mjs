import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import http from "node:http";
import {
  ALLOWED_KB_EXTENSIONS,
  MAX_KB_DOC_BYTES,
  MAX_KB_INJECT_CHARS,
  MAX_KB_PG_CONTENT_CHARS,
  prepareSharedKbContentText,
  validateSharedKbDocument,
  saveSharedKbFile,
  readSharedKbFile,
  deleteSharedKbFile,
  extractRelevantSnippets,
  injectSharedKnowledgeContextForTurn,
} from "./shared-kb-store.mjs";
import {
  createTemplatesKbControlClient,
  handleTemplatesKbRoute,
} from "./templates-kb-routes.mjs";

function makeTempDir(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "shared-kb-test-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test("shared-kb-store: allows whitelisted extensions and rejects disallowed extensions", () => {
  for (const ext of [".md", ".txt", ".json", ".csv", ".yaml", ".yml"]) {
    assert.equal(ALLOWED_KB_EXTENSIONS.has(ext), true);
    const out = validateSharedKbDocument({
      originalName: `guide${ext}`,
      contentBuffer: Buffer.from("合法 UTF-8 内容\nline2", "utf8"),
    });
    assert.equal(out.originalName, `guide${ext}`);
    assert.equal(out.ext, ext);
  }
  for (const bad of ["script.sh", "payload.exe", "doc.pdf", "img.png", "noext"]) {
    assert.throws(
      () => validateSharedKbDocument({ originalName: bad, contentBuffer: Buffer.from("ok", "utf8") }),
      (err) => err.status === 400 && /不支持的文件格式/.test(err.message),
    );
  }
});

test("shared-kb-store: rejects files exceeding 5 MB limit", () => {
  const tooBig = Buffer.alloc(MAX_KB_DOC_BYTES + 1, 0x61); // 'a'
  assert.throws(
    () => validateSharedKbDocument({ originalName: "huge.txt", contentBuffer: tooBig }),
    (err) => err.status === 400 && /5 MB/.test(err.message),
  );
});

test("shared-kb-store: rejects binary spoofing (NUL byte & invalid UTF-8)", () => {
  const withNul = Buffer.from([0x23, 0x20, 0x00, 0x41, 0x42]);
  assert.throws(
    () => validateSharedKbDocument({ originalName: "fake.md", contentBuffer: withNul }),
    (err) => err.status === 400 && /NUL|二进制/.test(err.message),
  );
  const badUtf8 = Buffer.from([0xff, 0xfe, 0x80, 0x81]);
  assert.throws(
    () => validateSharedKbDocument({ originalName: "fake.txt", contentBuffer: badUtf8 }),
    (err) => err.status === 400 && /UTF-8/.test(err.message),
  );
});

test("shared-kb-store: blocks path traversal in filename and storageKey", (t) => {
  const dir = makeTempDir(t);
  for (const badName of ["../secret.md", "sub/a.md", "a\\b.txt", ".."]) {
    assert.throws(
      () => saveSharedKbFile({ dataDir: dir, kbId: "kb1", originalName: badName, contentBuffer: Buffer.from("hi") }),
      (err) => err.status === 400 && /路径穿越|非法文件名/.test(err.message),
    );
  }
  for (const badKey of ["../etc/passwd", "a/b.md", "kb..1.md"]) {
    assert.throws(
      () => readSharedKbFile({ dataDir: dir, storageKey: badKey }),
      (err) => err.status === 400 && /路径穿越|非法存储键/.test(err.message),
    );
  }
});

test("shared-kb-store: Top-K keyword relevance extraction stays strictly <= 3000 chars with source attribution", () => {
  const longIrrelevant = "无关填充内容".repeat(400);
  const relevant = "华大基因测序平台 SOP：样本建库前需完成 Qubit 浓度质检，合格阈值 >= 2ng/uL。";
  const docs = [
    { kbName: "测序SOP库", originalName: "sop.md", content: `${longIrrelevant}\n\n${relevant}\n\n${longIrrelevant}` },
    { kbName: "全企业制度库", originalName: "policy.txt", content: "报销制度说明。".repeat(300) },
  ];
  const block = extractRelevantSnippets({ queryText: "测序平台 Qubit 质检阈值是多少", docs, maxChars: MAX_KB_INJECT_CHARS });
  assert.ok(block.length > 0 && block.length <= MAX_KB_INJECT_CHARS, `length was ${block.length}`);
  assert.ok(block.includes("测序SOP库 / sop.md"), "must include KB and filename attribution");
  assert.ok(block.includes("Qubit 浓度质检"), "must prioritize relevant snippet");
});

test("injectSharedKnowledgeContextForTurn: gracefully degrades when unbound and injects when bound", async (t) => {
  const dir = makeTempDir(t);
  const saved = saveSharedKbFile({
    dataDir: dir,
    kbId: "kb_bio",
    originalName: "qc.md",
    contentBuffer: Buffer.from("单细胞测序质控标准：线粒体基因比例应低于 15%。", "utf8"),
  });

  // Unbound -> 0 injection
  const unboundClient = { listBotSharedKBs: async () => ({ items: [] }) };
  const unchanged = await injectSharedKnowledgeContextForTurn({
    controlClient: unboundClient,
    dataDir: dir,
    user: { id: "u1" },
    agentId: "bot1",
    queryText: "线粒体基因比例标准",
    text: "请告诉我线粒体基因比例标准",
  });
  assert.equal(unchanged, "请告诉我线粒体基因比例标准");

  // Bound -> transparent injection <= 3000 chars
  const boundClient = {
    listBotSharedKBs: async () => ({
      items: [{
        agentId: "bot1",
        kbId: "kb_bio",
        kb: { id: "kb_bio", name: "生信质控库", status: "active", documents: [saved] },
      }],
    }),
  };
  const injected = await injectSharedKnowledgeContextForTurn({
    controlClient: boundClient,
    dataDir: dir,
    user: { id: "u1" },
    agentId: "bot1",
    queryText: "线粒体基因比例标准",
    text: "请告诉我线粒体基因比例标准",
  });
  assert.ok(injected.includes("生信质控库 / qc.md"));
  assert.ok(injected.includes("线粒体基因比例应低于 15%"));
  assert.ok(injected.endsWith("请告诉我线粒体基因比例标准"));
  deleteSharedKbFile({ dataDir: dir, storageKey: saved.storageKey });
});

test("createTemplatesKbControlClient: connects directly to PLAZA_CONTROL_BASE with Internal-Token + Real-Actor", async (t) => {
  const gwHits = [];
  const ctrlHits = [];
  const startMock = (bucket) => new Promise((resolve) => {
    const server = http.createServer((req, res) => {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => {
        bucket.push({ method: req.method, url: req.url, headers: req.headers, body });
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ ok: true, items: [] }));
      });
    });
    server.listen(0, "127.0.0.1", () => resolve({ server, url: `http://127.0.0.1:${server.address().port}` }));
  });
  const gw = await startMock(gwHits);
  const ctrl = await startMock(ctrlHits);

  const prevJava = process.env.JAVA_BASE;
  const prevCtrl = process.env.PLAZA_CONTROL_BASE;
  const prevTok = process.env.BUILDER_INTERNAL_TOKEN;
  process.env.JAVA_BASE = gw.url;
  process.env.PLAZA_CONTROL_BASE = ctrl.url;
  process.env.BUILDER_INTERNAL_TOKEN = "internal-secret-test-tok";

  t.after(async () => {
    if (prevJava === undefined) delete process.env.JAVA_BASE; else process.env.JAVA_BASE = prevJava;
    if (prevCtrl === undefined) delete process.env.PLAZA_CONTROL_BASE; else process.env.PLAZA_CONTROL_BASE = prevCtrl;
    if (prevTok === undefined) delete process.env.BUILDER_INTERNAL_TOKEN; else process.env.BUILDER_INTERNAL_TOKEN = prevTok;
    await new Promise((r) => gw.server.close(r));
    await new Promise((r) => ctrl.server.close(r));
  });

  const client = createTemplatesKbControlClient();
  await client.createTemplate({ name: "测试模板", scopeType: "personal" }, "user-real-actor-42");

  assert.equal(gwHits.length, 0, "must NOT route through JAVA_BASE gateway");
  assert.equal(ctrlHits.length, 1, "must hit PLAZA_CONTROL_BASE directly");
  assert.equal(ctrlHits[0].url, "/api/internal/plaza/bot-templates");
  assert.equal(ctrlHits[0].headers["x-builder-internal-token"], "internal-secret-test-tok");
  assert.equal(ctrlHits[0].headers["x-builder-real-actor"], "user-real-actor-42");
});

test("handleTemplatesKbRoute: rolls back saved disk file when control plane returns 403", async (t) => {
  const dir = makeTempDir(t);
  let capturedStatus = 0;
  let capturedPayload = null;
  const fakeClient = {
    createSharedKBDocument: async () => {
      const err = new Error("没有权限管理该资料库");
      err.status = 403;
      throw err;
    },
  };
  const handled = await handleTemplatesKbRoute({
    req: {},
    res: {},
    url: new URL("http://localhost/bot-plaza/shared-kb/kb1/documents"),
    pathname: "/bot-plaza/shared-kb/kb1/documents",
    method: "POST",
    user: { id: "u-member" },
    controlClient: fakeClient,
    dataDir: dir,
    json: (_res, status, payload) => {
      capturedStatus = status;
      capturedPayload = payload;
    },
    fail: () => {},
    readJson: async () => ({ fileName: "test.md", content: "# hello" }),
  });
  assert.equal(handled, true);
  assert.equal(capturedStatus, 403);
  assert.ok(capturedPayload.error.includes("权限"));
  const root = path.join(dir, "shared-knowledge");
  const leftover = fs.existsSync(root) ? fs.readdirSync(root) : [];
  assert.equal(leftover.length, 0, "orphan file must be rolled back on 403");
});

test("shared-kb-store & handleTemplatesKbRoute: syncs UTF-8 contentText (with cap) to control plane PG on upload", async (t) => {
  const dir = makeTempDir(t);
  const longText = "正文首段-隔离检索关键词-ALPHA-99\n" + "x".repeat(MAX_KB_PG_CONTENT_CHARS + 500);
  const capped = prepareSharedKbContentText(longText);
  assert.equal(capped.length, MAX_KB_PG_CONTENT_CHARS);
  assert.ok(capped.includes("ALPHA-99"));
  assert.equal(prepareSharedKbContentText("bad\u0000binary"), "");

  let receivedPayload = null;
  let capturedStatus = 0;
  const fakeClient = {
    createSharedKBDocument: async (_kbId, payload) => {
      receivedPayload = payload;
      return { id: "doc-pg-1", ...payload };
    },
  };
  const handled = await handleTemplatesKbRoute({
    req: {},
    res: {},
    url: new URL("http://localhost/bot-plaza/shared-kb/kb-pg/documents"),
    pathname: "/bot-plaza/shared-kb/kb-pg/documents",
    method: "POST",
    user: { id: "u-admin" },
    controlClient: fakeClient,
    dataDir: dir,
    json: (_res, status) => {
      capturedStatus = status;
    },
    fail: () => {},
    readJson: async () => ({
      fileName: "sop.md",
      content: "# 测序质控手册\n独立关键词：OMEGA-CROSS-CONTAINER-7788",
    }),
  });
  assert.equal(handled, true);
  assert.equal(capturedStatus, 201);
  assert.ok(receivedPayload && typeof receivedPayload.contentText === "string");
  assert.ok(receivedPayload.contentText.includes("OMEGA-CROSS-CONTAINER-7788"));
});
