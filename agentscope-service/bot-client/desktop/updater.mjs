import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { isAllowedHttpOrHttpsUrl } from "./config-store.mjs";

const SEMVER_RE = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/;
const SHA256_RE = /^[a-fA-F0-9]{64}$/;
const BASE64_RE = /^[A-Za-z0-9+/]+={0,2}$/;

export function parseSemver(input) {
  const m = SEMVER_RE.exec(String(input || "").trim());
  if (!m) {
    throw new Error(`无效的 SemVer 版本号: ${String(input)}`);
  }
  return {
    major: Number(m[1]),
    minor: Number(m[2]),
    patch: Number(m[3]),
    prerelease: m[4] ? m[4].split(".") : [],
  };
}

export function compareSemver(a, b) {
  const pa = parseSemver(a);
  const pb = parseSemver(b);
  if (pa.major !== pb.major) return pa.major > pb.major ? 1 : -1;
  if (pa.minor !== pb.minor) return pa.minor > pb.minor ? 1 : -1;
  if (pa.patch !== pb.patch) return pa.patch > pb.patch ? 1 : -1;
  const aPre = pa.prerelease;
  const bPre = pb.prerelease;
  if (aPre.length === 0 && bPre.length === 0) return 0;
  if (aPre.length === 0) return 1;
  if (bPre.length === 0) return -1;
  const len = Math.max(aPre.length, bPre.length);
  for (let i = 0; i < len; i++) {
    if (i >= aPre.length) return -1;
    if (i >= bPre.length) return 1;
    const ai = aPre[i];
    const bi = bPre[i];
    const aNum = /^\d+$/.test(ai);
    const bNum = /^\d+$/.test(bi);
    if (aNum && bNum) {
      const diff = Number(ai) - Number(bi);
      if (diff !== 0) return diff > 0 ? 1 : -1;
    } else if (aNum !== bNum) {
      return aNum ? -1 : 1;
    } else if (ai !== bi) {
      return ai > bi ? 1 : -1;
    }
  }
  return 0;
}

export function isValidSha256(value) {
  return SHA256_RE.test(String(value || "").trim());
}

export function isValidSha512Base64(value) {
  const trimmed = String(value || "").trim();
  if (!trimmed || trimmed.length < 80 || !BASE64_RE.test(trimmed)) return false;
  try {
    return Buffer.from(trimmed, "base64").length === 64;
  } catch {
    return false;
  }
}

export function validateUpdateUrl(url, { allowInsecureIntranet = true } = {}) {
  if (!isAllowedHttpOrHttpsUrl(url, { allowInsecureIntranet })) {
    throw new Error(`更新地址不满足安全协议白名单（仅允许 https:// 或内网/回环 http://）: ${String(url || "")}`);
  }
  return String(url).trim();
}

export function currentPlatformKey(platform = process.platform, arch = process.arch) {
  return `${platform}-${arch}`;
}

function unquoteYamlValue(raw) {
  const trimmed = String(raw || "").trim();
  if (
    (trimmed.startsWith("'") && trimmed.endsWith("'") && trimmed.length >= 2) ||
    (trimmed.startsWith('"') && trimmed.endsWith('"') && trimmed.length >= 2)
  ) {
    return trimmed.slice(1, -1);
  }
  return trimmed;
}

function resolveArtifactUrl(rawPathOrUrl, feedBaseUrl) {
  const value = String(rawPathOrUrl || "").trim();
  if (!value) return "";
  if (/^https?:\/\//i.test(value)) return value;
  const base = String(feedBaseUrl || "").trim();
  if (!base) return value;
  const normalizedBase = base.endsWith("/") ? base : `${base}/`;
  return new URL(value.replace(/^\/+/, ""), normalizedBase).toString();
}

export function deriveUpdateFeedUrl(config = {}, activeUrl = "") {
  const explicit = String(config?.updateFeedUrl || "").trim();
  if (explicit) {
    return explicit;
  }
  const mode = config?.mode === "embedded" ? "embedded" : "remote";
  const candidate =
    mode === "remote"
      ? String(config?.remoteUrl || activeUrl || "").trim()
      : String(config?.backendServiceUrl || activeUrl || "").trim();
  if (!candidate) return "";
  try {
    const parsed = new URL(candidate);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return "";
    const basePath = parsed.pathname.replace(/\/+$/, "");
    if (basePath.endsWith("/desktop-updates")) {
      return `${parsed.origin}${basePath}/`;
    }
    return `${parsed.origin}${basePath}/desktop-updates/`;
  } catch {
    return "";
  }
}

export function normalizeGenericFeedBaseUrl(feedUrl) {
  const trimmed = String(feedUrl || "").trim();
  if (!trimmed) return "";
  const parsed = new URL(trimmed);
  if (/\/(latest(?:-[a-z0-9._-]+)?\.ya?ml)$/i.test(parsed.pathname)) {
    parsed.pathname = parsed.pathname.replace(/\/(latest(?:-[a-z0-9._-]+)?\.ya?ml)$/i, "/");
  } else if (!parsed.pathname.endsWith("/")) {
    parsed.pathname = `${parsed.pathname}/`;
  }
  return parsed.toString();
}

export function resolveFeedManifestTarget(feedUrl) {
  const trimmed = String(feedUrl || "").trim();
  const parsed = new URL(trimmed);
  const lowerPath = parsed.pathname.toLowerCase();
  if (lowerPath.endsWith(".yml") || lowerPath.endsWith(".yaml")) {
    return {
      format: "yaml",
      manifestUrl: trimmed,
      feedBaseUrl: normalizeGenericFeedBaseUrl(trimmed),
    };
  }
  if (lowerPath.endsWith(".json") || lowerPath.endsWith("/releases/latest")) {
    return {
      format: "json",
      manifestUrl: trimmed,
      feedBaseUrl: trimmed,
    };
  }
  const base = normalizeGenericFeedBaseUrl(trimmed);
  return {
    format: "yaml",
    manifestUrl: new URL("latest.yml", base).toString(),
    feedBaseUrl: base,
  };
}

export function parseLatestYml(yamlText, feedBaseUrl = "", { platformKey = currentPlatformKey() } = {}) {
  const text = String(yamlText || "");
  if (!text.trim()) {
    throw new Error("latest.yml 内容为空");
  }
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  const root = {
    version: "",
    path: "",
    sha512: "",
    releaseDate: "",
    releaseNotes: "",
    files: [],
  };

  let inFiles = false;
  let currentFile = null;
  let blockKey = "";
  let blockIndent = 0;
  let blockLines = [];

  const flushBlock = () => {
    if (!blockKey) return;
    root[blockKey] = blockLines.join("\n").trim();
    blockKey = "";
    blockIndent = 0;
    blockLines = [];
  };

  for (const rawLine of lines) {
    if (blockKey) {
      const indentMatch = /^( *)/.exec(rawLine);
      const indent = indentMatch ? indentMatch[1].length : 0;
      if (rawLine.trim() === "" || indent > blockIndent) {
        blockLines.push(rawLine.slice(Math.min(indent, blockIndent + 2)));
        continue;
      }
      flushBlock();
    }

    const trimmed = rawLine.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;

    if (inFiles) {
      if (!rawLine.startsWith(" ") && !rawLine.startsWith("-")) {
        inFiles = false;
        currentFile = null;
      } else {
        const itemMatch = /^\s*-\s*([A-Za-z0-9_]+)\s*:\s*(.*)$/.exec(rawLine);
        if (itemMatch) {
          currentFile = {};
          root.files.push(currentFile);
          currentFile[itemMatch[1]] = unquoteYamlValue(itemMatch[2]);
          continue;
        }
        const propMatch = /^\s+([A-Za-z0-9_]+)\s*:\s*(.*)$/.exec(rawLine);
        if (propMatch && currentFile) {
          currentFile[propMatch[1]] = unquoteYamlValue(propMatch[2]);
          continue;
        }
      }
    }

    const topMatch = /^([A-Za-z0-9_]+)\s*:\s*(.*)$/.exec(rawLine);
    if (!topMatch) continue;
    const key = topMatch[1];
    const val = topMatch[2].trim();

    if (key === "files") {
      inFiles = true;
      currentFile = null;
      continue;
    }
    if (val === "|" || val === "|-" || val === ">" || val === ">-") {
      blockKey = key;
      blockIndent = 0;
      blockLines = [];
      continue;
    }
    if (key in root) {
      root[key] = unquoteYamlValue(val);
    }
  }
  flushBlock();

  const version = String(root.version || "").trim();
  parseSemver(version);

  const primaryFile = root.files[0] || {};
  const relPath = String(primaryFile.url || root.path || "").trim();
  const sha512 = String(primaryFile.sha512 || root.sha512 || "").trim();
  const size = Number(primaryFile.size || 0);
  const resolvedUrl = resolveArtifactUrl(relPath, feedBaseUrl);
  const fileName = relPath ? path.basename(relPath) : "";

  const platforms = {};
  if (resolvedUrl) {
    platforms[platformKey] = {
      platformKey,
      url: resolvedUrl,
      sha512,
      sha256: "",
      size: Number.isFinite(size) ? size : 0,
      fileName: fileName || path.basename(new URL(resolvedUrl).pathname),
    };
  }

  return {
    sourceFormat: "electron-builder-latest-yml",
    version,
    pubDate: root.releaseDate || "",
    notes: root.releaseNotes || "",
    path: relPath,
    sha512,
    files: root.files.map((f) => ({
      url: f.url || "",
      sha512: f.sha512 || "",
      size: Number(f.size || 0),
    })),
    platforms,
  };
}

function matchGithubAsset(assets, platformKey) {
  if (!Array.isArray(assets) || assets.length === 0) return null;
  const [platform, arch] = String(platformKey || "").split("-");
  const lower = assets.map((a) => ({ asset: a, name: String(a?.name || "").toLowerCase() }));

  const extMatchers =
    platform === "win32"
      ? [".exe", ".msi"]
      : platform === "darwin"
        ? [".dmg", ".zip"]
        : [".appimage", ".deb", ".tar.gz"];

  const candidates = lower.filter((entry) => extMatchers.some((ext) => entry.name.endsWith(ext)));
  if (candidates.length === 0) return null;
  if (arch) {
    const exactArch = candidates.find(
      (entry) =>
        entry.name.includes(arch.toLowerCase()) ||
        (arch === "x64" && (entry.name.includes("x86_64") || entry.name.includes("amd64"))),
    );
    if (exactArch) return exactArch.asset;
  }
  return candidates[0].asset;
}

function extractSha256FromGithubRelease(asset, body) {
  const digest = String(asset?.digest || "").trim();
  if (digest.toLowerCase().startsWith("sha256:")) {
    const hex = digest.slice(7).trim();
    if (isValidSha256(hex)) return hex.toLowerCase();
  }
  if (typeof body === "string" && asset?.name) {
    const escaped = asset.name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    const re = new RegExp(`([a-fA-F0-9]{64})\\s+[*]?.*?${escaped}`);
    const m = re.exec(body);
    if (m) return m[1].toLowerCase();
  }
  return "";
}

export function normalizeManifest(rawJson, { platformKey = currentPlatformKey() } = {}) {
  if (!rawJson || typeof rawJson !== "object") {
    throw new Error("更新清单格式无效：根节点必须为 JSON 对象");
  }

  // GitHub Releases API compatibility
  if (typeof rawJson.tag_name === "string" && Array.isArray(rawJson.assets)) {
    const version = rawJson.tag_name.replace(/^v/i, "").trim();
    parseSemver(version);
    const asset = matchGithubAsset(rawJson.assets, platformKey);
    const platforms = {};
    if (asset && asset.browser_download_url) {
      platforms[platformKey] = {
        platformKey,
        url: String(asset.browser_download_url).trim(),
        sha256: extractSha256FromGithubRelease(asset, rawJson.body || ""),
        sha512: "",
        size: Number(asset.size || 0),
        fileName: String(asset.name || path.basename(asset.browser_download_url)),
      };
    }
    return {
      sourceFormat: "github-release",
      version,
      pubDate: String(rawJson.published_at || ""),
      notes: String(rawJson.body || "").trim(),
      platforms,
    };
  }

  // Intranet latest.json format
  const version = String(rawJson.version || "").trim();
  parseSemver(version);
  const rawPlatforms = rawJson.platforms && typeof rawJson.platforms === "object" ? rawJson.platforms : {};
  const platforms = {};
  for (const [key, entry] of Object.entries(rawPlatforms)) {
    if (!entry || typeof entry !== "object") continue;
    const url = String(entry.url || "").trim();
    const sha256 = String(entry.sha256 || "").trim().toLowerCase();
    const sha512 = String(entry.sha512 || "").trim();
    platforms[key] = {
      platformKey: key,
      url,
      sha256,
      sha512,
      size: Number(entry.size || 0),
      fileName: String(entry.fileName || (url ? path.basename(new URL(url).pathname) : "")),
    };
  }

  return {
    sourceFormat: "intranet-json",
    version,
    pubDate: String(rawJson.pubDate || rawJson.publishedAt || ""),
    notes: String(rawJson.notes || "").trim(),
    platforms,
  };
}

export async function checkForUpdates({
  currentVersion,
  feedUrl,
  platformKey = currentPlatformKey(),
  allowInsecureIntranet = true,
  fetchImpl = globalThis.fetch,
  silentOnNetworkError = false,
  timeoutMs = 10000,
} = {}) {
  const trimmedFeed = String(feedUrl || "").trim();
  if (!trimmedFeed) {
    return {
      status: "unconfigured",
      currentVersion,
      message: "尚未配置企业内网更新源地址（generic latest.yml 或 latest.json）",
    };
  }

  validateUpdateUrl(trimmedFeed, { allowInsecureIntranet });
  parseSemver(currentVersion);

  const target = resolveFeedManifestTarget(trimmedFeed);
  validateUpdateUrl(target.manifestUrl, { allowInsecureIntranet });

  const controller = typeof AbortController !== "undefined" ? new AbortController() : null;
  const timer = controller && timeoutMs > 0 ? setTimeout(() => controller.abort(), timeoutMs) : null;

  let response;
  try {
    response = await fetchImpl(target.manifestUrl, {
      method: "GET",
      headers: {
        Accept: target.format === "yaml" ? "text/yaml, text/plain, */*" : "application/json",
      },
      ...(controller ? { signal: controller.signal } : {}),
    });
  } catch (err) {
    if (timer) clearTimeout(timer);
    if (silentOnNetworkError) {
      return {
        status: "offline-fallback",
        silent: true,
        currentVersion,
        message: "内网更新源暂不可达，已静默降级跳过本次检查",
      };
    }
    throw new Error(`无法连接更新源：${err?.message || String(err)}`);
  } finally {
    if (timer) clearTimeout(timer);
  }

  if (!response.ok) {
    if (silentOnNetworkError) {
      return {
        status: "offline-fallback",
        silent: true,
        currentVersion,
        message: `内网更新源暂不可用（HTTP ${response.status}），已静默降级`,
      };
    }
    throw new Error(`拉取更新清单失败（HTTP ${response.status}）`);
  }

  const manifest =
    target.format === "yaml"
      ? parseLatestYml(await response.text(), target.feedBaseUrl, { platformKey })
      : normalizeManifest(await response.json(), { platformKey });

  const cmp = compareSemver(manifest.version, currentVersion);
  if (cmp <= 0) {
    return {
      status: "up-to-date",
      currentVersion,
      latestVersion: manifest.version,
      downgradeBlocked: cmp < 0,
      pubDate: manifest.pubDate,
      notes: manifest.notes,
      sourceFormat: manifest.sourceFormat,
      message:
        cmp < 0
          ? `已拦截降级版本（远端 v${manifest.version} 低于当前 v${currentVersion}）`
          : `当前已是最新版本（v${currentVersion}）`,
    };
  }

  const artifact = manifest.platforms[platformKey];
  if (!artifact || !artifact.url) {
    throw new Error(`更新清单缺少当前平台（${platformKey}）的安装包信息`);
  }
  validateUpdateUrl(artifact.url, { allowInsecureIntranet });

  const hasValidSha256 = isValidSha256(artifact.sha256);
  const hasValidSha512 = isValidSha512Base64(artifact.sha512);
  if (!hasValidSha256 && !hasValidSha512) {
    throw new Error("更新清单缺少合法的 SHA512 或 SHA256 校验摘要，已拒绝更新");
  }

  return {
    status: "available",
    currentVersion,
    latestVersion: manifest.version,
    pubDate: manifest.pubDate,
    notes: manifest.notes,
    sourceFormat: manifest.sourceFormat,
    message: `发现新版本 v${manifest.version}`,
    artifact,
  };
}

export async function downloadAndVerifyUpdate({
  artifact,
  destDir,
  allowInsecureIntranet = true,
  fetchImpl = globalThis.fetch,
  onProgress,
} = {}) {
  if (!artifact || typeof artifact !== "object") {
    throw new Error("缺少待下载的更新包信息");
  }
  const url = validateUpdateUrl(artifact.url, { allowInsecureIntranet });
  const expectedSha256 = String(artifact.sha256 || "").trim().toLowerCase();
  const expectedSha512 = String(artifact.sha512 || "").trim();
  const useSha512 = isValidSha512Base64(expectedSha512);
  const useSha256 = isValidSha256(expectedSha256);
  if (!useSha256 && !useSha512) {
    throw new Error("无效的完整性校验摘要（需要合法 SHA512 或 SHA256），拒绝下载");
  }

  fs.mkdirSync(destDir, { recursive: true });
  const safeBaseName = path
    .basename(artifact.fileName || path.basename(new URL(url).pathname) || "update.bin")
    .replace(/[^a-zA-Z0-9._-]/g, "_");
  const tmpPath = path.join(destDir, `.${safeBaseName}.${process.pid}.${Date.now()}.part`);
  const finalPath = path.join(destDir, safeBaseName);

  const response = await fetchImpl(url, { method: "GET" });
  if (!response.ok || !response.body) {
    throw new Error(`下载更新包失败（HTTP ${response.status}）`);
  }

  const hash256 = useSha256 ? crypto.createHash("sha256") : null;
  const hash512 = useSha512 ? crypto.createHash("sha512") : null;
  const out = fs.createWriteStream(tmpPath);
  let downloaded = 0;
  const total = Number(response.headers?.get?.("content-length") || artifact.size || 0);

  try {
    for await (const chunk of response.body) {
      const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
      if (hash256) hash256.update(buf);
      if (hash512) hash512.update(buf);
      downloaded += buf.length;
      if (!out.write(buf)) {
        await new Promise((resolve) => out.once("drain", resolve));
      }
      if (typeof onProgress === "function") {
        onProgress({ downloaded, total });
      }
    }
    await new Promise((resolve, reject) => {
      out.end((err) => (err ? reject(err) : resolve()));
    });

    const actualSha256 = hash256 ? hash256.digest("hex").toLowerCase() : "";
    const actualSha512 = hash512 ? hash512.digest("base64") : "";

    if (useSha256 && actualSha256 !== expectedSha256) {
      fs.rmSync(tmpPath, { force: true });
      throw new Error(
        `SHA256 校验失败：期望 ${expectedSha256}，实际 ${actualSha256}；已自动删除临时文件并中止安装`,
      );
    }
    if (useSha512 && actualSha512 !== expectedSha512) {
      fs.rmSync(tmpPath, { force: true });
      throw new Error("SHA512 校验失败；已自动删除临时文件并中止安装");
    }

    fs.renameSync(tmpPath, finalPath);
    return {
      verified: true,
      filePath: finalPath,
      sha256: actualSha256,
      sha512: actualSha512,
      bytes: downloaded,
    };
  } catch (err) {
    try {
      out.destroy();
    } catch {
      // ignore
    }
    try {
      if (fs.existsSync(tmpPath)) fs.rmSync(tmpPath, { force: true });
    } catch {
      // ignore
    }
    throw err;
  }
}

export function createElectronAutoUpdaterBridge({
  autoUpdater,
  currentVersion,
  getConfig,
  getActiveUrl = () => "",
  onStatus = () => {},
} = {}) {
  if (!autoUpdater) {
    throw new Error("createElectronAutoUpdaterBridge requires autoUpdater instance");
  }
  autoUpdater.autoDownload = false;
  autoUpdater.autoInstallOnAppQuit = true;

  let latestStatus = {
    status: "idle",
    currentVersion,
    message: "",
  };

  const emit = (next) => {
    latestStatus = { currentVersion, ...next };
    try {
      onStatus(latestStatus);
    } catch {
      // ignore listener errors
    }
    return latestStatus;
  };

  autoUpdater.on("checking-for-update", () => {
    emit({ status: "checking", message: "正在检查企业内网更新源…" });
  });

  autoUpdater.on("update-available", (info) => {
    const version = String(info?.version || "").trim();
    const notes = typeof info?.releaseNotes === "string" ? info.releaseNotes : "";
    const fileEntry = Array.isArray(info?.files) && info.files[0] ? info.files[0] : null;
    emit({
      status: "available",
      latestVersion: version,
      pubDate: String(info?.releaseDate || ""),
      notes,
      sourceFormat: "electron-updater-generic",
      managedByElectronUpdater: true,
      message: version ? `发现新版本 v${version}` : "发现新版本",
      artifact: fileEntry
        ? {
            platformKey: currentPlatformKey(),
            url: String(fileEntry.url || info?.path || ""),
            sha512: String(fileEntry.sha512 || info?.sha512 || ""),
            sha256: "",
            size: Number(fileEntry.size || 0),
            fileName: path.basename(String(fileEntry.url || info?.path || "")),
          }
        : undefined,
    });
  });

  autoUpdater.on("update-not-available", (info) => {
    emit({
      status: "up-to-date",
      latestVersion: String(info?.version || currentVersion),
      sourceFormat: "electron-updater-generic",
      managedByElectronUpdater: true,
      message: `当前已是最新版本（v${currentVersion}）`,
    });
  });

  autoUpdater.on("download-progress", (progress) => {
    emit({
      status: "downloading",
      latestVersion: latestStatus.latestVersion,
      managedByElectronUpdater: true,
      percent: Math.round(Number(progress?.percent || 0)),
      transferred: Number(progress?.transferred || 0),
      total: Number(progress?.total || 0),
      message: `正在下载更新（${Math.round(Number(progress?.percent || 0))}%）`,
    });
  });

  autoUpdater.on("update-downloaded", (info) => {
    const version = String(info?.version || latestStatus.latestVersion || "");
    emit({
      status: "downloaded",
      latestVersion: version,
      managedByElectronUpdater: true,
      verified: true,
      message: version ? `新版本 v${version} 已下载并校验完成，可重启安装` : "新版本已下载并校验完成，可重启安装",
    });
  });

  autoUpdater.on("error", (err) => {
    emit({
      status: "offline-fallback",
      silent: true,
      managedByElectronUpdater: true,
      message: `内网更新源暂不可用，已优雅降级（${err?.message || "网络不可达"}）`,
    });
  });

  async function checkUpdates({ silent = false } = {}) {
    const config = typeof getConfig === "function" ? getConfig() : {};
    const activeUrl = typeof getActiveUrl === "function" ? getActiveUrl() : "";
    const rawFeed = deriveUpdateFeedUrl(config, activeUrl);
    if (!rawFeed) {
      return emit({
        status: "unconfigured",
        message: "尚未配置企业内网更新源地址",
      });
    }
    const allowInsecure = config?.allowInsecureIntranetUpdate !== false;
    if (!isAllowedHttpOrHttpsUrl(rawFeed, { allowInsecureIntranet: allowInsecure })) {
      const msg = "更新源地址不满足安全协议白名单（仅允许 https:// 或内网/回环 http://）";
      if (silent) {
        return emit({ status: "offline-fallback", silent: true, message: msg });
      }
      throw new Error(msg);
    }

    const feedBase = normalizeGenericFeedBaseUrl(rawFeed);
    try {
      autoUpdater.setFeedURL({ provider: "generic", url: feedBase });
      const res = await autoUpdater.checkForUpdates();
      const remoteVer = String(res?.updateInfo?.version || "").trim();
      if (remoteVer && compareSemver(remoteVer, currentVersion) > 0) {
        if (latestStatus.status !== "available") {
          return emit({
            status: "available",
            latestVersion: remoteVer,
            pubDate: String(res?.updateInfo?.releaseDate || ""),
            notes: typeof res?.updateInfo?.releaseNotes === "string" ? res.updateInfo.releaseNotes : "",
            sourceFormat: "electron-updater-generic",
            managedByElectronUpdater: true,
            message: `发现新版本 v${remoteVer}`,
          });
        }
        return latestStatus;
      }
      if (latestStatus.status === "offline-fallback") {
        return latestStatus;
      }
      return emit({
        status: "up-to-date",
        latestVersion: remoteVer || currentVersion,
        sourceFormat: "electron-updater-generic",
        managedByElectronUpdater: true,
        message: `当前已是最新版本（v${currentVersion}）`,
      });
    } catch (err) {
      return emit({
        status: "offline-fallback",
        silent: true,
        managedByElectronUpdater: true,
        message: `内网更新源暂不可达，已静默降级（${err?.message || "连接失败"}）`,
      });
    }
  }

  async function downloadUpdate() {
    await autoUpdater.downloadUpdate();
    return latestStatus;
  }

  function quitAndInstall() {
    autoUpdater.quitAndInstall(false, true);
    return { restarting: true };
  }

  return {
    checkForUpdates: checkUpdates,
    downloadUpdate,
    quitAndInstall,
    getLatestStatus: () => latestStatus,
  };
}
