import test from "node:test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import { EventEmitter } from "node:events";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createDesktopReleaseManager } from "../../adapter/desktop-releases.mjs";
import {
  APP_DISPLAY_NAME,
  createConfigStore,
  DEFAULT_CONFIG,
  INVALID_UPDATE_FEED_URL_ERROR,
  isAllowedHttpOrHttpsUrl,
  loadEnterpriseDefaults,
  sanitizeWindowBounds,
  validateRemoteServerUrl,
  validateUpdateFeedUrl,
} from "../config-store.mjs";
import { startEmbeddedServer } from "../embedded-server.mjs";
import {
  checkForUpdates,
  compareSemver,
  deriveUpdateFeedUrl,
  createElectronAutoUpdaterBridge,
  downloadAndVerifyUpdate,
  normalizeManifest,
  parseLatestYml,
  validateUpdateUrl,
} from "../updater.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const DESKTOP_ROOT = path.resolve(__dirname, "..");
const BOT_CLIENT_ROOT = path.resolve(DESKTOP_ROOT, "..");

function mkTmpDir(prefix) {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}

test("config-store: defaults use remote mode with empty URLs and persist sanitized changes", () => {
  const dir = mkTmpDir("harness-cfg-");
  try {
    assert.equal(APP_DISPLAY_NAME, "华大智能体工作台");
    assert.equal(DEFAULT_CONFIG.mode, "remote");
    assert.equal(DEFAULT_CONFIG.remoteUrl, "");
    assert.equal(DEFAULT_CONFIG.backendServiceUrl, "");
    assert.equal(DEFAULT_CONFIG.updateFeedUrl, "");
    const store = createConfigStore(path.join(dir, "desktop-config.json"));
    const initial = store.load();
    assert.equal(initial.mode, "remote");
    assert.equal(initial.remoteUrl, "");
    assert.equal(initial.updateFeedUrl, "");
    assert.equal(initial.minimizeToTray, true);

    const saved = store.save({
      mode: "remote",
      remoteUrl: "  http://10.1.2.3:52774  ",
      updateFeedUrl: "http://192.168.10.5/releases/latest.yml",
      minimizeToTray: false,
      unknownSecretToken: "should-be-dropped",
    });
    assert.equal(saved.mode, "remote");
    assert.equal(saved.remoteUrl, "http://10.1.2.3:52774");
    assert.equal(saved.updateFeedUrl, "http://192.168.10.5/releases/latest.yml");
    assert.equal(saved.minimizeToTray, false);
    assert.equal("unknownSecretToken" in saved, false);

    const reloaded = store.load();
    assert.deepEqual(reloaded, saved);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("config-store: loadEnterpriseDefaults strictly whitelists 6 non-secret fields and respects merge priority", () => {
  const dir = mkTmpDir("harness-ent-");
  try {
    const defaultsPath = path.join(dir, "enterprise-defaults.json");
    fs.writeFileSync(
      defaultsPath,
      JSON.stringify({
        mode: "remote",
        remoteUrl: "  https://harness.example.internal  ",
        updateFeedUrl: "https://updates.example.internal/desktop/",
        minimizeToTray: false,
        apiKey: "MUST_BE_DROPPED",
        appSecret: "MUST_BE_DROPPED",
        token: "MUST_BE_DROPPED",
        windowBounds: { width: 100 },
      }),
    );

    const loaded = loadEnterpriseDefaults(defaultsPath);
    assert.deepEqual(loaded, {
      mode: "remote",
      remoteUrl: "https://harness.example.internal",
      updateFeedUrl: "https://updates.example.internal/desktop/",
      minimizeToTray: false,
    });
    assert.equal("apiKey" in loaded, false);
    assert.equal("appSecret" in loaded, false);
    assert.equal("token" in loaded, false);
    assert.equal("windowBounds" in loaded, false);

    const cfgPath = path.join(dir, "desktop-config.json");
    const store = createConfigStore(cfgPath, { enterpriseDefaultsPath: defaultsPath });

    // Before user saves: enterprise defaults override DEFAULT_CONFIG
    const fromDefaults = store.load();
    assert.equal(fromDefaults.remoteUrl, "https://harness.example.internal");
    assert.equal(fromDefaults.updateFeedUrl, "https://updates.example.internal/desktop/");
    assert.equal(fromDefaults.minimizeToTray, false);

    // After user saves: user desktop-config.json overrides enterprise-defaults.json
    store.save({ remoteUrl: "https://custom.example.internal", minimizeToTray: true });
    const overridden = store.load();
    assert.equal(overridden.remoteUrl, "https://custom.example.internal");
    assert.equal(overridden.minimizeToTray, true);
    assert.equal(overridden.updateFeedUrl, "https://updates.example.internal/desktop/");
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("config-store: validateRemoteServerUrl enforces safe http/https URLs", () => {
  assert.equal(validateRemoteServerUrl("").ok, false);
  assert.deepEqual(validateRemoteServerUrl("", { allowEmpty: true }), { ok: true, normalized: "" });
  assert.deepEqual(validateRemoteServerUrl("https://harness.example.internal"), {
    ok: true,
    normalized: "https://harness.example.internal",
  });
  assert.deepEqual(validateRemoteServerUrl("http://10.0.1.5:52774"), {
    ok: true,
    normalized: "http://10.0.1.5:52774",
  });
  assert.equal(validateRemoteServerUrl("http://public-untrusted.example.com").ok, false);
  assert.equal(validateRemoteServerUrl("javascript:alert(1)").ok, false);
  assert.equal(validateRemoteServerUrl("file:///C:/Windows/System32").ok, false);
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

test("updater: parseLatestYml parses generic provider latest.yml with SHA512 and resolves artifact URL", () => {
  const payload = Buffer.from("fake-windows-nsis-installer-bytes");
  const sha512 = crypto.createHash("sha512").update(payload).digest("base64");
  const yml = [
    "version: 0.2.0",
    "files:",
    "  - url: huada-harness-desktop-0.2.0-x64.exe",
    `    sha512: ${sha512}`,
    `    size: ${payload.length}`,
    "path: huada-harness-desktop-0.2.0-x64.exe",
    `sha512: ${sha512}`,
    "releaseDate: '2026-12-26T12:00:00.000Z'",
    "releaseNotes: |",
    "  - 支持 Windows NSIS 安装包",
    "  - 支持内网 generic latest.yml 自动更新",
  ].join("\n");

  const parsed = parseLatestYml(yml, "http://10.0.0.8:8080/releases/", { platformKey: "win32-x64" });
  assert.equal(parsed.sourceFormat, "electron-builder-latest-yml");
  assert.equal(parsed.version, "0.2.0");
  assert.equal(parsed.pubDate, "2026-12-26T12:00:00.000Z");
  assert.match(parsed.notes, /Windows NSIS/);
  assert.equal(parsed.platforms["win32-x64"].url, "http://10.0.0.8:8080/releases/huada-harness-desktop-0.2.0-x64.exe");
  assert.equal(parsed.platforms["win32-x64"].sha512, sha512);
  assert.equal(parsed.platforms["win32-x64"].size, payload.length);
});

test("updater: generic latest.yml E2E over local HTTP (available + SHA512 verify + offline graceful fallback)", async () => {
  const dir = mkTmpDir("harness-yml-");
  const exePayload = Buffer.from("MZ-simulated-nsis-installer-payload-v0.2.0");
  const sha512 = crypto.createHash("sha512").update(exePayload).digest("base64");
  const latestYml = [
    "version: 0.2.0",
    "files:",
    "  - url: huada-harness-desktop-0.2.0-x64.exe",
    `    sha512: ${sha512}`,
    `    size: ${exePayload.length}`,
    "path: huada-harness-desktop-0.2.0-x64.exe",
    `sha512: ${sha512}`,
    "releaseDate: '2026-12-26T13:30:00.000Z'",
  ].join("\n");

  const server = http.createServer((req, res) => {
    if (req.url === "/releases/latest.yml") {
      res.writeHead(200, { "Content-Type": "text/yaml; charset=utf-8" });
      res.end(latestYml);
      return;
    }
    if (req.url === "/releases/huada-harness-desktop-0.2.0-x64.exe") {
      res.writeHead(200, { "Content-Type": "application/octet-stream", "Content-Length": String(exePayload.length) });
      res.end(exePayload);
      return;
    }
    res.writeHead(404);
    res.end();
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const port = server.address().port;
  const feedDirUrl = `http://127.0.0.1:${port}/releases/`;

  try {
    // Generic directory URL automatically resolves to /releases/latest.yml
    const check = await checkForUpdates({
      currentVersion: "0.1.0",
      feedUrl: feedDirUrl,
      platformKey: "win32-x64",
      silentOnNetworkError: true,
    });
    assert.equal(check.status, "available");
    assert.equal(check.latestVersion, "0.2.0");
    assert.equal(check.artifact.sha512, sha512);

    const downloaded = await downloadAndVerifyUpdate({ artifact: check.artifact, destDir: dir });
    assert.equal(downloaded.verified, true);
    assert.equal(downloaded.sha512, sha512);
    assert.equal(fs.existsSync(downloaded.filePath), true);
  } finally {
    await new Promise((resolve) => server.close(resolve));
  }

  // Server is now closed -> offline graceful fallback without throwing
  const offline = await checkForUpdates({
    currentVersion: "0.1.0",
    feedUrl: feedDirUrl,
    platformKey: "win32-x64",
    silentOnNetworkError: true,
  });
  assert.equal(offline.status, "offline-fallback");
  assert.equal(offline.silent, true);
  fs.rmSync(dir, { recursive: true, force: true });
});

test("updater: createElectronAutoUpdaterBridge skips network when unconfigured, handles available and offline fallback", async () => {
  let feedCalls = 0;
  let checkCalls = 0;
  const mockUpdater = new EventEmitter();
  mockUpdater.autoDownload = true;
  mockUpdater.autoInstallOnAppQuit = false;
  mockUpdater.setFeedURL = (opts) => {
    feedCalls++;
    mockUpdater.lastFeed = opts;
  };
  mockUpdater.checkForUpdates = async () => {
    checkCalls++;
    if (mockUpdater.failMode) {
      throw new Error("ECONNREFUSED intranet update host");
    }
    const info = {
      version: "0.2.0",
      releaseDate: "2026-12-26T13:00:00.000Z",
      files: [{ url: "huada-harness-desktop-0.2.0-x64.exe", sha512: "x".repeat(88), size: 12345 }],
    };
    mockUpdater.emit("update-available", info);
    return { updateInfo: info };
  };
  mockUpdater.downloadUpdate = async () => {
    mockUpdater.emit("download-progress", { percent: 50, transferred: 500, total: 1000 });
    mockUpdater.emit("update-downloaded", { version: "0.2.0" });
  };
  mockUpdater.quitAndInstall = () => {};

  const statuses = [];
  let cfg = { updateFeedUrl: "", allowInsecureIntranetUpdate: true };
  const bridge = createElectronAutoUpdaterBridge({
    autoUpdater: mockUpdater,
    currentVersion: "0.1.0",
    getConfig: () => cfg,
    onStatus: (s) => statuses.push(s),
  });

  assert.equal(mockUpdater.autoDownload, false);
  assert.equal(mockUpdater.autoInstallOnAppQuit, true);

  // 1. Unconfigured -> 0 network requests
  const unconf = await bridge.checkForUpdates({ silent: true });
  assert.equal(unconf.status, "unconfigured");
  assert.equal(feedCalls, 0);
  assert.equal(checkCalls, 0);

  // 2. Configured -> finds 0.2.0 and strips trailing latest.yml for generic feed URL
  cfg = { updateFeedUrl: "http://10.0.0.8:8080/releases/latest.yml", allowInsecureIntranetUpdate: true };
  const avail = await bridge.checkForUpdates({ silent: true });
  assert.equal(avail.status, "available");
  assert.equal(avail.latestVersion, "0.2.0");
  assert.deepEqual(mockUpdater.lastFeed, { provider: "generic", url: "http://10.0.0.8:8080/releases/" });

  // 3. Download + downloaded event
  const dl = await bridge.downloadUpdate();
  assert.equal(dl.status, "downloaded");
  assert.equal(dl.verified, true);

  // 4. Offline error -> graceful offline-fallback, no throw
  mockUpdater.failMode = true;
  const offline = await bridge.checkForUpdates({ silent: true });
  assert.equal(offline.status, "offline-fallback");
  assert.equal(offline.silent, true);
  assert.ok(statuses.some((s) => s.status === "available"));
  assert.ok(statuses.some((s) => s.status === "offline-fallback"));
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
    const unconf = await checkForUpdates({ currentVersion: "0.1.0", feedUrl: "" });
    assert.equal(unconf.status, "unconfigured");

    mode = "good";
    const avail = await checkForUpdates({ currentVersion: "0.1.0", feedUrl, platformKey: "linux-x64" });
    assert.equal(avail.status, "available");
    assert.equal(avail.latestVersion, "0.2.0");
    assert.equal(avail.artifact.sha256, goodSha);

    const downloaded = await downloadAndVerifyUpdate({ artifact: avail.artifact, destDir: dir });
    assert.equal(downloaded.verified, true);
    assert.equal(downloaded.sha256, goodSha);
    assert.equal(fs.existsSync(downloaded.filePath), true);

    mode = "downgrade";
    const down = await checkForUpdates({ currentVersion: "0.1.0", feedUrl, platformKey: "linux-x64" });
    assert.equal(down.status, "up-to-date");
    assert.equal(down.downgradeBlocked, true);

    mode = "bad-url";
    await assert.rejects(
      () => checkForUpdates({ currentVersion: "0.1.0", feedUrl, platformKey: "linux-x64" }),
      /安全协议白名单/,
    );
    assert.throws(() => validateUpdateUrl("ftp://127.0.0.1/latest.json"), /安全协议白名单/);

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

  assert.equal(store.load().updateFeedUrl, "https://intranet.local/latest.json");

  const cleared = store.save({ updateFeedUrl: "   " });
  assert.equal(cleared.updateFeedUrl, "");
  assert.equal(store.load().updateFeedUrl, "");
  fs.rmSync(dir, { recursive: true, force: true });
});

test("assets: brand icons, favicon.ico, index.html link, and clean enterprise-defaults.json exist", () => {
  const faviconPath = path.join(BOT_CLIENT_ROOT, "public", "favicon.ico");
  const icoPath = path.join(DESKTOP_ROOT, "build", "icon.ico");
  const pngPath = path.join(DESKTOP_ROOT, "build", "icon.png");
  const indexHtmlPath = path.join(BOT_CLIENT_ROOT, "index.html");
  const defaultsPath = path.join(DESKTOP_ROOT, "enterprise-defaults.json");

  assert.equal(fs.existsSync(faviconPath), true, "public/favicon.ico must exist");
  assert.equal(fs.existsSync(icoPath), true, "desktop/build/icon.ico must exist");
  assert.equal(fs.existsSync(pngPath), true, "desktop/build/icon.png must exist");
  assert.ok(fs.statSync(faviconPath).size > 500);
  assert.ok(fs.statSync(icoPath).size > 5000);
  assert.ok(fs.statSync(pngPath).size > 5000);

  const html = fs.readFileSync(indexHtmlPath, "utf8");
  assert.match(html, /rel="icon"[^>]*href="\/favicon\.ico"/);

  const defaults = JSON.parse(fs.readFileSync(defaultsPath, "utf8"));
  assert.equal(defaults.mode, "remote");
  assert.equal(defaults.remoteUrl, "");
  assert.equal(defaults.backendServiceUrl, "");
  assert.equal(defaults.updateFeedUrl, "");
});


test("updater: deriveUpdateFeedUrl automatically derives <serverUrl>/desktop-updates/ and respects explicit override", () => {
  assert.equal(
    deriveUpdateFeedUrl({ mode: "remote", remoteUrl: "https://harness.example.internal" }),
    "https://harness.example.internal/desktop-updates/",
  );
  assert.equal(
    deriveUpdateFeedUrl({ mode: "remote", remoteUrl: "https://harness.example.internal/" }),
    "https://harness.example.internal/desktop-updates/",
  );
  assert.equal(
    deriveUpdateFeedUrl({ mode: "remote", remoteUrl: "http://10.0.1.5:52774/app/" }),
    "http://10.0.1.5:52774/app/desktop-updates/",
  );
  assert.equal(
    deriveUpdateFeedUrl({ mode: "embedded", backendServiceUrl: "http://10.0.1.5:52775" }),
    "http://10.0.1.5:52775/desktop-updates/",
  );
  assert.equal(
    deriveUpdateFeedUrl({ mode: "remote", remoteUrl: "https://harness.example.internal", updateFeedUrl: "https://cdn.example.internal/custom/" }),
    "https://cdn.example.internal/custom/",
  );
  assert.equal(deriveUpdateFeedUrl({ mode: "remote", remoteUrl: "" }, ""), "");
});

test("updater: full E2E with real adapter desktop-releases server (auto-derived /desktop-updates/ -> check -> download -> SHA512 verify)", async () => {
  const serverDir = mkTmpDir("harness-e2e-srv-");
  const downloadDir = mkTmpDir("harness-e2e-dl-");
  const manager = createDesktopReleaseManager({ updatesDir: serverDir });
  const adminUser = { id: "u-admin", username: "admin", enterprise_roles: ["member", "admin"] };
  const json = (res, status, payload) => {
    res.writeHead(status, { "Content-Type": "application/json; charset=utf-8" });
    res.end(JSON.stringify(payload));
  };
  const fail = (res, status, message) => json(res, status, { error: message, detail: message });

  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, `http://${req.headers.host || "127.0.0.1"}`);
    const pathname = url.pathname;
    const method = req.method || "GET";
    try {
      if (await manager.handlePublicRoute({ req, res, pathname, method, json, fail })) return;
      if (await manager.handleAdminRoute({ req, res, url, pathname, method, user: adminUser, json, fail })) return;
      fail(res, 404, "Not Found");
    } catch (err) {
      fail(res, err?.status || 500, err?.message || "err");
    }
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const serverUrl = `http://127.0.0.1:${server.address().port}`;

  try {
    // 1. Before any release: auto-derived feed gracefully degrades without throwing
    const derivedFeed = deriveUpdateFeedUrl({ mode: "remote", remoteUrl: serverUrl });
    assert.equal(derivedFeed, `${serverUrl}/desktop-updates/`);

    const beforeRelease = await checkForUpdates({
      currentVersion: "0.1.0",
      feedUrl: derivedFeed,
      platformKey: "win32-x64",
      silentOnNetworkError: true,
    });
    assert.equal(beforeRelease.status, "offline-fallback");
    assert.equal(beforeRelease.silent, true);

    // 2. Admin uploads v0.2.0 Windows PE (.exe) installer
    const exeBytes = Buffer.concat([Buffer.from([0x4d, 0x5a, 0x90, 0x00]), crypto.randomBytes(8192)]);
    const expectedSha512 = crypto.createHash("sha512").update(exeBytes).digest("base64");
    const uploadRes = await fetch(`${serverUrl}/bot-plaza/desktop-releases`, {
      method: "POST",
      headers: {
        "Content-Type": "application/octet-stream",
        "X-Release-Version": "0.2.0",
        "X-Release-Filename": "Huada-Harness-Setup-0.2.0.exe",
        "X-Release-Notes-Base64": Buffer.from("极简零配置自动更新测试版", "utf8").toString("base64"),
      },
      body: exeBytes,
    });
    assert.equal(uploadRes.status, 201);

    // 3. Desktop client checks auto-derived /desktop-updates/ and discovers v0.2.0
    const checkRes = await checkForUpdates({
      currentVersion: "0.1.0",
      feedUrl: derivedFeed,
      platformKey: "win32-x64",
      silentOnNetworkError: true,
    });
    assert.equal(checkRes.status, "available");
    assert.equal(checkRes.latestVersion, "0.2.0");
    assert.equal(checkRes.notes, "极简零配置自动更新测试版");
    assert.equal(checkRes.artifact.sha512, expectedSha512);

    // 4. Desktop client downloads .exe and verifies SHA512 100% match
    const dlRes = await downloadAndVerifyUpdate({
      artifact: checkRes.artifact,
      destDir: downloadDir,
    });
    assert.equal(dlRes.verified, true);
    assert.equal(dlRes.sha512, expectedSha512);
    assert.equal(dlRes.bytes, exeBytes.length);
    assert.deepEqual(fs.readFileSync(dlRes.filePath), exeBytes);
  } finally {
    await new Promise((resolve) => server.close(resolve));
    fs.rmSync(serverDir, { recursive: true, force: true });
    fs.rmSync(downloadDir, { recursive: true, force: true });
  }
});
