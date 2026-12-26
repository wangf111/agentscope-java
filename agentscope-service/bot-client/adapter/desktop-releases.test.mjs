import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { createDesktopReleaseManager } from "./desktop-releases.mjs";

function mkTmpDir(prefix) {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

async function startTestServer(updatesDir) {
  const manager = createDesktopReleaseManager({ updatesDir });

  const json = (res, status, payload) => {
    const text = JSON.stringify(payload);
    res.writeHead(status, { "Content-Type": "application/json; charset=utf-8" });
    res.end(text);
  };
  const fail = (res, status, message) => {
    json(res, status, { error: message, detail: message });
  };

  const TOKENS = {
    "admin-token": { id: "u-admin", username: "admin", display_name: "超管", enterprise_roles: ["member", "admin"] },
    "member-token": { id: "u-mem", username: "alice", display_name: "普通员工", enterprise_roles: ["member"] },
    "botadmin-token": { id: "u-bot", username: "bob", display_name: "Bot管理员", enterprise_roles: ["member", "bot_admin"] },
  };

  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, `http://${req.headers.host || "127.0.0.1"}`);
    const pathname = url.pathname;
    const method = req.method || "GET";
    try {
      if (await manager.handlePublicRoute({ req, res, pathname, method, json, fail })) {
        return;
      }

      const auth = String(req.headers.authorization || "");
      const token = auth.startsWith("Bearer ") ? auth.slice(7).trim() : "";
      const user = TOKENS[token];
      if (!user) {
        fail(res, 401, "未登录");
        return;
      }

      if (await manager.handleAdminRoute({ req, res, url, pathname, method, user, json, fail })) {
        return;
      }
      fail(res, 404, "Not Found");
    } catch (err) {
      fail(res, err?.status || 500, err?.message || "Internal Error");
    }
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address();
  return {
    baseUrl: `http://127.0.0.1:${port}`,
    manager,
    close: () => new Promise((resolve) => server.close(resolve)),
  };
}

test("desktop-releases: RBAC enforces 401 unauthenticated and 403 non-admin", async () => {
  const dir = mkTmpDir("dr-rbac-");
  const srv = await startTestServer(dir);
  try {
    // 401 unauthenticated
    const r401 = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`);
    assert.equal(r401.status, 401);

    // 403 member
    const rMember = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      headers: { Authorization: "Bearer member-token" },
    });
    assert.equal(rMember.status, 403);

    // 403 bot_admin
    const rBotAdmin = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer botadmin-token",
        "X-Release-Version": "0.2.0",
        "X-Release-Filename": "app-0.2.0.exe",
      },
      body: Buffer.from("MZ-fake-exe"),
    });
    assert.equal(rBotAdmin.status, 403);

    // 200 admin
    const rAdmin = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      headers: { Authorization: "Bearer admin-token" },
    });
    assert.equal(rAdmin.status, 200);
    const data = await rAdmin.json();
    assert.equal(data.currentVersion, "");
    assert.equal(data.updateFeedPath, "/desktop-updates/");
    assert.equal(data.latestYmlReady, false);
    assert.deepEqual(data.releases, []);

    // Public latest.yml returns 404 JSON before first release
    const rYml = await fetch(`${srv.baseUrl}/desktop-updates/latest.yml`);
    assert.equal(rYml.status, 404);
    const ymlErr = await rYml.json();
    assert.match(ymlErr.error, /尚未发布/);
  } finally {
    await srv.close();
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("desktop-releases: rejects invalid ext, non-MZ header, invalid semver, and path traversal", async () => {
  const dir = mkTmpDir("dr-validate-");
  const srv = await startTestServer(dir);
  try {
    // Invalid extension
    const rExt = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer admin-token",
        "X-Release-Version": "0.2.0",
        "X-Release-Filename": "installer.zip",
      },
      body: Buffer.from("MZ-fake-zip"),
    });
    assert.equal(rExt.status, 400);

    // Non-MZ magic bytes
    const rMagic = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer admin-token",
        "X-Release-Version": "0.2.0",
        "X-Release-Filename": "fake-0.2.0.exe",
      },
      body: Buffer.from("PK\x03\x04-not-pe"),
    });
    assert.equal(rMagic.status, 400);
    assert.match((await rMagic.json()).error, /PE\/MZ/);

    // Invalid semver
    const rSemver = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer admin-token",
        "X-Release-Version": "not-a-version",
        "X-Release-Filename": "setup.exe",
      },
      body: Buffer.from("MZ-valid-header"),
    });
    assert.equal(rSemver.status, 400);

    // Traversal filename in upload header
    const rTravUpload = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer admin-token",
        "X-Release-Version": "0.2.0",
        "X-Release-Filename": encodeURIComponent("../evil.exe"),
      },
      body: Buffer.from("MZ-valid-header"),
    });
    assert.equal(rTravUpload.status, 400);

    // Traversal in public download route
    const rTrav1 = await fetch(`${srv.baseUrl}/desktop-updates/..%2Freleases.json`);
    assert.equal(rTrav1.status, 400);

    const rTrav2 = await fetch(`${srv.baseUrl}/desktop-updates/releases.json`);
    assert.equal(rTrav2.status, 404);
  } finally {
    await srv.close();
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("desktop-releases: streaming upload -> atomic latest.yml -> public download -> delete protection", async () => {
  const dir = mkTmpDir("dr-e2e-");
  const srv = await startTestServer(dir);
  try {
    const payloadV1 = Buffer.concat([Buffer.from([0x4d, 0x5a, 0x90, 0x00]), crypto.randomBytes(4096)]);
    const expectedSha512V1 = crypto.createHash("sha512").update(payloadV1).digest("base64");
    const notesV1 = "支持内网自动更新\n优化桌面启动速度";

    const up1 = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer admin-token",
        "Content-Type": "application/octet-stream",
        "X-Release-Version": "0.2.0",
        "X-Release-Filename": encodeURIComponent("Huada-Harness-Setup-0.2.0.exe"),
        "X-Release-Notes-Base64": Buffer.from(notesV1, "utf8").toString("base64"),
      },
      body: payloadV1,
    });
    assert.equal(up1.status, 201);
    const up1Json = await up1.json();
    assert.equal(up1Json.currentVersion, "0.2.0");
    assert.equal(up1Json.release.sha512, expectedSha512V1);
    assert.equal(up1Json.release.size, payloadV1.length);
    assert.equal(up1Json.release.releaseNotes, notesV1);

    // Duplicate version returns 409
    const dup = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer admin-token",
        "X-Release-Version": "0.2.0",
        "X-Release-Filename": "Huada-Harness-Setup-0.2.0-dup.exe",
      },
      body: payloadV1,
    });
    assert.equal(dup.status, 409);

    // Public latest.yml matches exact sha512 and size
    const ymlRes = await fetch(`${srv.baseUrl}/desktop-updates/latest.yml`);
    assert.equal(ymlRes.status, 200);
    const ymlText = await ymlRes.text();
    assert.match(ymlText, /version: 0\.2\.0/);
    assert.match(ymlText, /url: Huada-Harness-Setup-0\.2\.0\.exe/);
    assert.ok(ymlText.includes(`sha512: ${expectedSha512V1}`));
    assert.ok(ymlText.includes(`size: ${payloadV1.length}`));

    // Public exe streaming download matches exact bytes
    const dlRes = await fetch(`${srv.baseUrl}/desktop-updates/Huada-Harness-Setup-0.2.0.exe`);
    assert.equal(dlRes.status, 200);
    const downloadedBuf = Buffer.from(await dlRes.arrayBuffer());
    assert.deepEqual(downloadedBuf, payloadV1);

    // Deleting current / only active version is blocked with 409
    const delBlocked = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases/0.2.0`, {
      method: "DELETE",
      headers: { Authorization: "Bearer admin-token" },
    });
    assert.equal(delBlocked.status, 409);

    // Upload v0.2.1 -> becomes current -> now v0.2.0 can be deleted
    const payloadV2 = Buffer.concat([Buffer.from([0x4d, 0x5a, 0x90, 0x00]), crypto.randomBytes(2048)]);
    const up2 = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        Authorization: "Bearer admin-token",
        "X-Release-Version": "0.2.1",
        "X-Release-Filename": "Huada-Harness-Setup-0.2.1.exe",
      },
      body: payloadV2,
    });
    assert.equal(up2.status, 201);
    assert.equal((await up2.json()).currentVersion, "0.2.1");

    // Still cannot delete current v0.2.1
    const delCur = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases/0.2.1`, {
      method: "DELETE",
      headers: { Authorization: "Bearer admin-token" },
    });
    assert.equal(delCur.status, 409);

    // Can delete old v0.2.0
    const delOld = await fetch(`${srv.baseUrl}/bot-plaza/desktop-releases/0.2.0`, {
      method: "DELETE",
      headers: { Authorization: "Bearer admin-token" },
    });
    assert.equal(delOld.status, 200);
    const delOldJson = await delOld.json();
    assert.equal(delOldJson.deleted, "0.2.0");
    assert.equal(delOldJson.currentVersion, "0.2.1");
    assert.equal(delOldJson.releases.length, 1);
    assert.equal(fs.existsSync(path.join(dir, "Huada-Harness-Setup-0.2.0.exe")), false);
  } finally {
    await srv.close();
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
