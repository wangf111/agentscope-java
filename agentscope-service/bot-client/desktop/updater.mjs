import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { isAllowedHttpOrHttpsUrl } from "./config-store.mjs";

const SEMVER_RE = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/;
const SHA256_RE = /^[a-fA-F0-9]{64}$/;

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

export function validateUpdateUrl(url, { allowInsecureIntranet = true } = {}) {
  if (!isAllowedHttpOrHttpsUrl(url, { allowInsecureIntranet })) {
    throw new Error(`更新地址不满足安全协议白名单（仅允许 https:// 或内网/回环 http://）: ${String(url || "")}`);
  }
  return String(url).trim();
}

export function currentPlatformKey(platform = process.platform, arch = process.arch) {
  return `${platform}-${arch}`;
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
    const matched = matchGithubAsset(rawJson.assets, platformKey);
    const sha256 = matched ? extractSha256FromGithubRelease(matched, rawJson.body || "") : "";
    const platforms = {};
    if (matched) {
      platforms[platformKey] = {
        url: String(matched.browser_download_url || "").trim(),
        sha256,
        size: Number(matched.size || 0),
        fileName: String(matched.name || "").trim(),
      };
    }
    return {
      sourceFormat: "github-release",
      version,
      pubDate: String(rawJson.published_at || rawJson.created_at || ""),
      notes: String(rawJson.body || rawJson.name || "").trim(),
      platforms,
    };
  }

  // Standard enterprise latest.json
  const version = String(rawJson.version || "").replace(/^v/i, "").trim();
  parseSemver(version);
  const rawPlatforms = rawJson.platforms && typeof rawJson.platforms === "object" ? rawJson.platforms : {};
  const platforms = {};
  for (const [k, v] of Object.entries(rawPlatforms)) {
    if (!v || typeof v !== "object") continue;
    platforms[k] = {
      url: String(v.url || "").trim(),
      sha256: String(v.sha256 || "").trim().toLowerCase(),
      size: Number(v.size || 0),
      fileName: String(v.fileName || "").trim(),
    };
  }
  return {
    sourceFormat: "latest-json",
    version,
    pubDate: String(rawJson.pubDate || rawJson.pub_date || ""),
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
} = {}) {
  const trimmedFeed = String(feedUrl || "").trim();
  if (!trimmedFeed) {
    return {
      status: "unconfigured",
      currentVersion,
      message: "尚未配置企业内网更新源地址（latest.json）",
    };
  }

  validateUpdateUrl(trimmedFeed, { allowInsecureIntranet });
  parseSemver(currentVersion);

  const response = await fetchImpl(trimmedFeed, {
    method: "GET",
    headers: { Accept: "application/json" },
  });
  if (!response.ok) {
    throw new Error(`拉取更新清单失败（HTTP ${response.status}）`);
  }
  const rawJson = await response.json();
  const manifest = normalizeManifest(rawJson, { platformKey });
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
      message: cmp < 0
        ? `已拦截降级版本（远端 v${manifest.version} 低于当前 v${currentVersion}）`
        : `当前已是最新版本（v${currentVersion}）`,
    };
  }

  const artifact = manifest.platforms[platformKey];
  if (!artifact || !artifact.url) {
    throw new Error(`更新清单缺少当前平台（${platformKey}）的安装包信息`);
  }
  validateUpdateUrl(artifact.url, { allowInsecureIntranet });
  if (!isValidSha256(artifact.sha256)) {
    throw new Error("更新清单缺少合法的 64 位 SHA256 校验摘要，已拒绝更新");
  }

  return {
    status: "available",
    currentVersion,
    latestVersion: manifest.version,
    pubDate: manifest.pubDate,
    notes: manifest.notes,
    sourceFormat: manifest.sourceFormat,
    artifact: {
      platformKey,
      url: artifact.url,
      sha256: artifact.sha256.toLowerCase(),
      size: artifact.size || 0,
      fileName: artifact.fileName || path.basename(new URL(artifact.url).pathname) || `update-${manifest.version}`,
    },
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
  if (!isValidSha256(expectedSha256)) {
    throw new Error("无效的 SHA256 校验摘要，拒绝下载");
  }

  fs.mkdirSync(destDir, { recursive: true });
  const safeBaseName = path.basename(artifact.fileName || path.basename(new URL(url).pathname) || "update.bin").replace(/[^a-zA-Z0-9._-]/g, "_");
  const tmpPath = path.join(destDir, `.${safeBaseName}.${process.pid}.${Date.now()}.part`);
  const finalPath = path.join(destDir, safeBaseName);

  const response = await fetchImpl(url, { method: "GET" });
  if (!response.ok || !response.body) {
    throw new Error(`下载更新包失败（HTTP ${response.status}）`);
  }

  const hash = crypto.createHash("sha256");
  const out = fs.createWriteStream(tmpPath);
  let downloaded = 0;
  const total = Number(response.headers?.get?.("content-length") || artifact.size || 0);

  try {
    for await (const chunk of response.body) {
      const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
      hash.update(buf);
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

    const actualSha256 = hash.digest("hex").toLowerCase();
    if (actualSha256 !== expectedSha256) {
      fs.rmSync(tmpPath, { force: true });
      throw new Error(
        `SHA256 校验失败：期望 ${expectedSha256}，实际 ${actualSha256}；已自动删除临时文件并中止安装`,
      );
    }

    fs.renameSync(tmpPath, finalPath);
    return {
      verified: true,
      filePath: finalPath,
      sha256: actualSha256,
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
