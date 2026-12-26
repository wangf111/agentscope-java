import test from "node:test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import {
  APP_DISPLAY_NAME,
  createConfigStore,
  DEFAULT_CONFIG,
  INVALID_UPDATE_FEED_URL_ERROR,
  isAllowedHttpOrHttpsUrl,
  sanitizeWindowBounds,
  validateUpdateFeedUrl,
} from "../config-store.mjs";
import { startEmbeddedServer } from "../embedded-server.mjs";
import {
  checkForUpdates,
  compareSemver,
  downloadAndVerifyUpdate,
  normalizeManifest,
  validateUpdateUrl,
} from "../updater.mjs";

function mkTmpDir(prefix) {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

test("config-store: defaults leave updateFeedUrl empty and persist sanitized changes", () => {
  const dir = mkTmpDir("harness-cfg-");
  try {
    assert.equal(APP_DISPLAY_NAME, "华大智能体工作台");
    assert.equal(DEFAULT_CONFIG.updateFeedUrl, "");
    const store = createConfigStore(path.join(dir, "desktop-config.json"));
    const initial = store.load();
    assert.equal(initial.mode, "embedded");
    assert.equal(initial.updateFeedUrl, "");
    assert.equal(initial.minimizeToTray, true);

    const saved = store.save({
      mode: "remote",
      remoteUrl: "  http://10.1.2.3:52774  ",
      updateFeedUrl: "http://192.168.10.5/releases/latest.json",
      minimizeToTray: false,
      unknownSecretToken: "should-be-dropped",
    });
    assert.equal(saved.mode, "remote");
    assert.equal(saved.remoteUrl, "http://10.1.2.3:52774");
    assert.equal(saved.updateFeedUrl, "http://192.168.10.5/releases/latest.json");
    assert.equal(saved.minimizeToTray, false);
    assert.equal("unknownSecretToken" in saved, false);

    const reloaded = store.load();
    assert.deepEqual(reloaded, saved);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("config-store: sanitizeWindowBounds enforces min size and corrects off-screen coordinates", () => {
  const displays = [{ workArea: { x: 0, y: 0, width: 1920, height: 1080 } }];
  const tooSmall = sanitizeWindowBounds({ width: 320, height: 200, x: 100, y: 100 }, displays);
  assert.equal(tooSmall.width, 960);
  assert.equal(tooSmall.height, 640);
  assert.equal(tooSmall.x, 100);
  assert.equal(tooSmall.y, 100);

  const offscreen = sanitizeWindowBounds({ width: 1200, height: 800, x: 5000, y: -3000 }, displays);
  assert.equal(offscreen.x, null);
  assert.equal(offscreen.y, null);
});

test("config-store: URL whitelist allows https and intranet http, rejects public http and dangerous schemes", () => {
  assert.equal(isAllowedHttpOrHttpsUrl("https://updates.example.com/latest.json"), true);
  assert.equal(isAllowedHttpOrHttpsUrl("http://127.0.0.1:8080/latest.json"), true);
  assert.equal(isAllowedHttpOrHttpsUrl("http://10.20.30.40/latest.json"), true);
  assert.equal(isAllowedHttpOrHttpsUrl("http://192.168.1.10/latest.json"), true);
  assert.equal(isAllowedHttpOrHttpsUrl("http://172.20.0.5/latest.json"), true);
  assert.equal(isAllowedHttpOrHttpsUrl("http://intranet.local/latest.json"), true);
  assert.equal(isAllowedHttpOrHttpsUrl("http://public-site.example.com/latest.json"), false);
  assert.equal(isAllowedHttpOrHttpsUrl("file:///etc/passwd"), false);
  assert.equal(isAllowedHttpOrHttpsUrl("javascript:alert(1)"), false);
  assert.equal(isAllowedHttpOrHttpsUrl("http://127.0.0.1/latest.json", { allowInsecureIntranet: false }), false);
});

test("embedded-server: serves static dist files, SPA fallback, /healthz, and proxies API routes", async () => {
  const dir = mkTmpDir("harness-emb-");
  const distDir = path.join(dir, "dist");
  fs.mkdirSync(distDir, { recursive: true });
  fs.writeFileSync(path.join(distDir, "index.html"), "<!doctype html><html><body>OK-SPA</body></html>");
  fs.writeFileSync(path.join(distDir, "app.js"), "console.log('ok');");

  // Mock upstream adapter
  const mockAdapter = http.createServer((req, res) => {
    if (req.url === "/health") {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ ok: true, mock: true }));
      return;
    }
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ proxiedPath: req.url }));
  });
  await new Promise((resolve) => mockAdapter.listen(0, "127.0.0.1", resolve));
  const mockPort = mockAdapter.address().port;

  const srv = await startEmbeddedServer({
    distDir,
    startAdapter: false,
    proxyPort: mockPort,
  });

  try {
    const healthRes = await fetch(`${srv.baseUrl}/healthz`);
    assert.equal(healthRes.status, 200);
    const healthJson = await healthRes.json();
    assert.equal(healthJson.ok, true);
    assert.equal(healthJson.mode, "embedded");
    assert.equal(healthJson.adapterPort, mockPort);

    const indexRes = await fetch(`${srv.baseUrl}/`);
    assert.equal(indexRes.status, 200);
    assert.match(await indexRes.text(), /OK-SPA/);

    const spaRes = await fetch(`${srv.baseUrl}/some/client/route`);
    assert.equal(spaRes.status, 200);
    assert.match(await spaRes.text(), /OK-SPA/);

    const apiRes = await fetch(`${srv.baseUrl}/bot-plaza/home`);
    assert.equal(apiRes.status, 200);
    const apiJson = await apiRes.json();
    assert.equal(apiJson.proxiedPath, "/bot-plaza/home");
  } finally {
    await srv.close();
    await new Promise((resolve) => mockAdapter.close(resolve));
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("updater: semver comparison and GitHub Releases manifest normalization", () => {
  assert.equal(compareSemver("0.2.0", "0.1.0"), 1);
  assert.equal(compareSemver("0.1.0", "0.1.0"), 0);
  assert.equal(compareSemver("0.1.0", "0.2.0"), -1);
  assert.equal(compareSemver("1.0.0", "1.0.0-beta.1"), 1);

  const digestHex = "a".repeat(64);
  const ghNormalized = normalizeManifest(
    {
      tag_name: "v0.3.0",
      published_at: "2026-12-26T08:00:00Z",
      body: "Release notes for 0.3.0",
      assets: [
        {
          name: "huada-harness-desktop-0.3.0-x64.AppImage",
          browser_download_url: "https://intranet.genomics.local/releases/huada-harness-desktop-0.3.0-x64.AppImage",
          size: 1024,
          digest: `sha256:${digestHex}`,
        },
      ],
    },
    { platformKey: "linux-x64" },
  );
  assert.equal(ghNormalized.sourceFormat, "github-release");
  assert.equal(ghNormalized.version, "0.3.0");
  assert.equal(ghNormalized.platforms["linux-x64"].sha256, digestHex);
});

test("updater E2E over local HTTP: unconfigured, available + SHA256 pass, downgrade blocked, illegal URL blocked, SHA256 tamper deleted", async () => {
  const dir = mkTmpDir("harness-upd-");
  const goodPayload = Buffer.from("huada-harness-desktop-installer-v0.2.0-valid-binary");
  const goodSha = crypto.createHash("sha256").update(goodPayload).digest("hex");
  const tamperedPayload = Buffer.from("TAMPERED-MALICIOUS-BINARY-BYTES");

  let mode = "good";
  const server = http.createServer((req, res) => {
    const port = server.address().port;
    const base = `http://127.0.0.1:${port}`;
    if (req.url === "/latest.json") {
      res.writeHead(200, { "Content-Type": "application/json" });
      if (mode === "downgrade") {
        res.end(
          JSON.stringify({
            version: "0.0.9",
            pubDate: "2026-12-20T00:00:00Z",
            notes: "older build",
            platforms: {
              "linux-x64": { url: `${base}/pkg-good.AppImage`, sha256: goodSha, size: goodPayload.length },
            },
          }),
        );
        return;
      }
      if (mode === "bad-url") {
        res.end(
          JSON.stringify({
            version: "0.2.0",
            notes: "bad public http url",
            platforms: {
              "linux-x64": { url: "http://evil-public.example.com/pkg.AppImage", sha256: goodSha, size: 10 },
            },
          }),
        );
        return;
      }
      res.end(
        JSON.stringify({
          version: "0.2.0",
          pubDate: "2026-12-26T09:00:00Z",
          notes: "新增托盘快捷导入与内网 SHA256 校验",
          platforms: {
            "linux-x64": {
              url: mode === "tampered" ? `${base}/pkg-tampered.AppImage` : `${base}/pkg-good.AppImage`,
              sha256: goodSha,
              size: goodPayload.length,
            },
          },
        }),
      );
      return;
    }
    if (req.url === "/pkg-good.AppImage") {
      res.writeHead(200, { "Content-Type": "application/octet-stream", "Content-Length": String(goodPayload.length) });
      res.end(goodPayload);
      return;
    }
    if (req.url === "/pkg-tampered.AppImage") {
      res.writeHead(200, { "Content-Type": "application/octet-stream", "Content-Length": String(tamperedPayload.length) });
      res.end(tamperedPayload);
      return;
    }
    res.writeHead(404);
    res.end();
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const feedUrl = `http://127.0.0.1:${server.address().port}/latest.json`;

  try {
    // 1. Unconfigured
    const unconf = await checkForUpdates({ currentVersion: "0.1.0", feedUrl: "" });
    assert.equal(unconf.status, "unconfigured");

    // 2. Available + verified download
    mode = "good";
    const avail = await checkForUpdates({ currentVersion: "0.1.0", feedUrl, platformKey: "linux-x64" });
    assert.equal(avail.status, "available");
    assert.equal(avail.latestVersion, "0.2.0");
    assert.equal(avail.artifact.sha256, goodSha);

    const downloaded = await downloadAndVerifyUpdate({ artifact: avail.artifact, destDir: dir });
    assert.equal(downloaded.verified, true);
    assert.equal(downloaded.sha256, goodSha);
    assert.equal(fs.existsSync(downloaded.filePath), true);

    // 3. Downgrade blocked
    mode = "downgrade";
    const down = await checkForUpdates({ currentVersion: "0.1.0", feedUrl, platformKey: "linux-x64" });
    assert.equal(down.status, "up-to-date");
    assert.equal(down.downgradeBlocked, true);

    // 4. Illegal URL blocked
    mode = "bad-url";
    await assert.rejects(
      () => checkForUpdates({ currentVersion: "0.1.0", feedUrl, platformKey: "linux-x64" }),
      /安全协议白名单/,
    );
    assert.throws(() => validateUpdateUrl("ftp://127.0.0.1/latest.json"), /安全协议白名单/);

    // 5. SHA256 tamper -> rejected AND temp file deleted
    mode = "tampered";
    const tamperCheck = await checkForUpdates({ currentVersion: "0.1.0", feedUrl, platformKey: "linux-x64" });
    const tamperDir = path.join(dir, "tamper-test");
    await assert.rejects(
      () => downloadAndVerifyUpdate({ artifact: tamperCheck.artifact, destDir: tamperDir }),
      /SHA256 校验失败/,
    );
    const remainingFiles = fs.existsSync(tamperDir) ? fs.readdirSync(tamperDir) : [];
    assert.deepEqual(remainingFiles, []);
  } finally {
    await new Promise((resolve) => server.close(resolve));
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("config-store: validateUpdateFeedUrl allows empty, http, https and rejects invalid URLs", () => {
  assert.deepEqual(validateUpdateFeedUrl(""), { ok: true, normalized: "" });
  assert.deepEqual(validateUpdateFeedUrl("   "), { ok: true, normalized: "" });
  assert.deepEqual(validateUpdateFeedUrl("http://10.0.0.12:8080/latest.json"), {
    ok: true,
    normalized: "http://10.0.0.12:8080/latest.json",
  });
  assert.deepEqual(validateUpdateFeedUrl("https://intranet.local/releases/latest.json"), {
    ok: true,
    normalized: "https://intranet.local/releases/latest.json",
  });

  for (const bad of [
    "ftp://intranet.local/latest.json",
    "javascript:alert(1)",
    "not-a-url",
    "http://",
    "https://",
  ]) {
    const res = validateUpdateFeedUrl(bad);
    assert.equal(res.ok, false, `expected invalid for ${bad}`);
    assert.equal(res.error, INVALID_UPDATE_FEED_URL_ERROR);
  }
});

test("config-store: save rejects invalid updateFeedUrl without overwriting persisted config", () => {
  const dir = mkTmpDir("harness-cfg-validate-");
  const cfgPath = path.join(dir, "config.json");
  const store = createConfigStore(cfgPath);

  const okSaved = store.save({ updateFeedUrl: "https://intranet.local/latest.json" });
  assert.equal(okSaved.updateFeedUrl, "https://intranet.local/latest.json");

  for (const bad of ["ftp://intranet.local/latest.json", "javascript:alert(1)", "not-a-url", "http://"]) {
    assert.throws(
      () => store.save({ updateFeedUrl: bad }),
      (err) => err instanceof Error && err.message === INVALID_UPDATE_FEED_URL_ERROR,
    );
  }

  // Persisted value on disk must remain unchanged
  assert.equal(store.load().updateFeedUrl, "https://intranet.local/latest.json");

  // Clearing to empty string is allowed
  const cleared = store.save({ updateFeedUrl: "   " });
  assert.equal(cleared.updateFeedUrl, "");
  assert.equal(store.load().updateFeedUrl, "");
});
