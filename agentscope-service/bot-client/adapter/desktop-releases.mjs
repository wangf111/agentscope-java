import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { requireEnterpriseRole } from "./enterprise-rbac.mjs";

const SEMVER_RE = /^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$/;
const DEFAULT_MAX_BYTES = 512 * 1024 * 1024; // 512 MB

function httpError(status, message) {
  const err = new Error(message);
  err.status = status;
  return err;
}

export function validateReleaseVersion(raw) {
  const trimmed = String(raw || "").trim().replace(/^v/i, "");
  if (!trimmed || !SEMVER_RE.test(trimmed)) {
    throw httpError(400, "版本号格式无效，请使用标准 SemVer（如 0.2.0）");
  }
  return trimmed;
}

export function validateExeFileName(raw) {
  const value = String(raw || "").trim();
  if (!value) {
    throw httpError(400, "缺少安装包文件名");
  }
  if (value.length > 180) {
    throw httpError(400, "文件名过长（最多 180 个字符）");
  }
  if (
    value.includes("..") ||
    value.includes("/") ||
    value.includes("\\") ||
    value.includes("\0") ||
    /[\x00-\x1f\x7f]/.test(value)
  ) {
    throw httpError(400, "文件名包含非法路径或控制字符");
  }
  if (path.basename(value) !== value) {
    throw httpError(400, "文件名不能包含路径分隔符");
  }
  if (!value.toLowerCase().endsWith(".exe")) {
    throw httpError(400, "仅支持上传 Windows .exe 安装包");
  }
  return value;
}

function decodeHeaderUtf8(raw) {
  if (!raw) return "";
  const str = String(Array.isArray(raw) ? raw[0] : raw).trim();
  if (!str) return "";
  try {
    return decodeURIComponent(str);
  } catch {
    return str;
  }
}

function decodeNotesHeader(req, url) {
  const b64 = req.headers["x-release-notes-base64"];
  if (b64) {
    try {
      const str = String(Array.isArray(b64) ? b64[0] : b64).trim();
      return Buffer.from(str, "base64").toString("utf8").trim().slice(0, 4000);
    } catch {
      return "";
    }
  }
  const plain = decodeHeaderUtf8(req.headers["x-release-notes"]);
  if (plain) return plain.slice(0, 4000);
  const queryNotes = url.searchParams.get("releaseNotes") || "";
  return String(queryNotes).trim().slice(0, 4000);
}

function writeFileAtomic(filePath, content) {
  const dir = path.dirname(filePath);
  fs.mkdirSync(dir, { recursive: true });
  const tmpPath = `${filePath}.${process.pid}.${Date.now()}.${Math.random().toString(16).slice(2)}.tmp`;
  fs.writeFileSync(tmpPath, content, "utf8");
  fs.renameSync(tmpPath, filePath);
}

export function buildLatestYml(release) {
  const lines = [
    `version: ${release.version}`,
    "files:",
    `  - url: ${release.fileName}`,
    `    sha512: ${release.sha512}`,
    `    size: ${release.size}`,
    `path: ${release.fileName}`,
    `sha512: ${release.sha512}`,
    `releaseDate: '${release.publishedAt}'`,
  ];
  const notes = String(release.releaseNotes || "").replace(/\r\n/g, "\n").trim();
  if (notes) {
    lines.push("releaseNotes: |");
    for (const line of notes.split("\n")) {
      lines.push(`  ${line}`);
    }
  }
  return `${lines.join("\n")}\n`;
}

function streamAndValidateExe(req, tmpPath, { maxBytes = DEFAULT_MAX_BYTES } = {}) {
  return new Promise((resolve, reject) => {
    const dir = path.dirname(tmpPath);
    fs.mkdirSync(dir, { recursive: true });

    const out = fs.createWriteStream(tmpPath);
    const hash = crypto.createHash("sha512");
    let totalSize = 0;
    let headerChecked = false;
    let headerBuf = Buffer.alloc(0);
    let settled = false;

    const cleanupTmp = () => {
      try {
        if (fs.existsSync(tmpPath)) fs.rmSync(tmpPath, { force: true });
      } catch {
        // ignore
      }
    };

    const abortWith = (err) => {
      if (settled) return;
      settled = true;
      req.pause();
      req.removeListener("data", onData);
      req.removeListener("end", onEnd);
      req.removeListener("error", onReqError);
      req.removeListener("aborted", onAborted);
      out.destroy();
      cleanupTmp();
      reject(err);
    };

    const onData = (chunk) => {
      if (settled) return;
      const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
      if (buf.length === 0) return;

      totalSize += buf.length;
      if (totalSize > maxBytes) {
        abortWith(httpError(413, `安装包体积超过限制（最大 ${Math.round(maxBytes / (1024 * 1024))} MB）`));
        return;
      }

      if (!headerChecked) {
        headerBuf = headerBuf.length === 0 ? buf.subarray(0, 2) : Buffer.concat([headerBuf, buf]).subarray(0, 2);
        if (headerBuf.length >= 2) {
          headerChecked = true;
          if (headerBuf[0] !== 0x4d || headerBuf[1] !== 0x5a) {
            abortWith(httpError(400, "无效的 Windows 安装包：文件头不是合法 PE/MZ 可执行格式"));
            return;
          }
        }
      }

      hash.update(buf);
      const ok = out.write(buf);
      if (!ok) {
        req.pause();
        out.once("drain", () => {
          if (!settled) req.resume();
        });
      }
    };

    const onEnd = () => {
      if (settled) return;
      if (totalSize < 2 || !headerChecked) {
        abortWith(httpError(400, "上传文件为空或体积过小，不是合法的 Windows .exe 安装包"));
        return;
      }
      out.end((err) => {
        if (settled) return;
        if (err) {
          settled = true;
          cleanupTmp();
          reject(httpError(500, `保存安装包失败：${err.message}`));
          return;
        }
        settled = true;
        resolve({
          size: totalSize,
          sha512: hash.digest("base64"),
        });
      });
    };

    const onReqError = (err) => {
      abortWith(httpError(400, `上传连接异常：${err?.message || "请求中断"}`));
    };

    const onAborted = () => {
      abortWith(httpError(499, "上传已被客户端中断"));
    };

    out.on("error", (err) => {
      abortWith(httpError(500, `写入安装包失败：${err?.message || String(err)}`));
    });

    req.on("data", onData);
    req.on("end", onEnd);
    req.on("error", onReqError);
    req.on("aborted", onAborted);
  });
}

export function createDesktopReleaseManager({
  dataDir = "",
  updatesDir = "",
  maxBytes = Number(process.env.DESKTOP_RELEASE_MAX_BYTES || DEFAULT_MAX_BYTES),
} = {}) {
  const rootDir = path.resolve(
    updatesDir || process.env.DESKTOP_UPDATES_DIR || path.join(dataDir || process.cwd(), "desktop-updates"),
  );
  const metadataPath = path.join(rootDir, "releases.json");
  const latestYmlPath = path.join(rootDir, "latest.yml");

  function readState() {
    try {
      const raw = fs.readFileSync(metadataPath, "utf8");
      const parsed = JSON.parse(raw);
      const releases = Array.isArray(parsed?.releases) ? parsed.releases : [];
      const currentVersion = typeof parsed?.currentVersion === "string" ? parsed.currentVersion : "";
      return { currentVersion, releases };
    } catch {
      return { currentVersion: "", releases: [] };
    }
  }

  function writeState(state) {
    writeFileAtomic(metadataPath, `${JSON.stringify(state, null, 2)}\n`);
  }

  function listReleases() {
    const state = readState();
    const latestYmlReady = Boolean(state.currentVersion && fs.existsSync(latestYmlPath));
    const releases = state.releases.map((item) => ({
      ...item,
      isCurrent: Boolean(state.currentVersion && item.version === state.currentVersion),
    }));
    return {
      currentVersion: state.currentVersion || "",
      updateFeedPath: "/desktop-updates/",
      latestYmlReady,
      releases,
    };
  }

  async function handlePublicRoute({ req, res, pathname, method, fail }) {
    const rawPathOnly = String(req.url || "").split("?")[0];
    const isUpdatePath =
      pathname === "/desktop-updates" ||
      pathname.startsWith("/desktop-updates/") ||
      rawPathOnly.startsWith("/desktop-updates/");

    if (!isUpdatePath) {
      return false;
    }

    if (method !== "GET" && method !== "HEAD") {
      fail(res, 405, "更新通道仅支持 GET 或 HEAD 请求");
      return true;
    }

    // Reject path traversal attempts in raw URL before normalization
    if (
      rawPathOnly.includes("..") ||
      /%2e%2e/i.test(rawPathOnly) ||
      /%2f/i.test(rawPathOnly.slice("/desktop-updates/".length)) ||
      /%5c/i.test(rawPathOnly) ||
      rawPathOnly.includes("\\") ||
      /%00/i.test(rawPathOnly)
    ) {
      fail(res, 400, "非法的更新文件路径");
      return true;
    }

    if (pathname === "/desktop-updates/latest.yml") {
      const state = readState();
      if (!state.currentVersion || !fs.existsSync(latestYmlPath)) {
        fail(res, 404, "尚未发布桌面客户端版本");
        return true;
      }
      const yaml = fs.readFileSync(latestYmlPath, "utf8");
      const bytes = Buffer.byteLength(yaml, "utf8");
      res.writeHead(200, {
        "Content-Type": "text/yaml; charset=utf-8",
        "Content-Length": String(bytes),
        "Cache-Control": "no-cache, no-store, must-revalidate",
      });
      res.end(method === "HEAD" ? undefined : yaml);
      return true;
    }

    if (!pathname.startsWith("/desktop-updates/")) {
      fail(res, 404, "未找到请求的更新资源");
      return true;
    }

    const rawSegment = pathname.slice("/desktop-updates/".length);
    if (!rawSegment || rawSegment.includes("/")) {
      fail(res, 400, "非法的更新文件名");
      return true;
    }

    let decodedName = "";
    try {
      decodedName = decodeURIComponent(rawSegment);
    } catch {
      fail(res, 400, "无法解析的文件名编码");
      return true;
    }

    if (
      decodedName.includes("..") ||
      decodedName.includes("/") ||
      decodedName.includes("\\") ||
      decodedName.includes("\0") ||
      path.basename(decodedName) !== decodedName
    ) {
      fail(res, 400, "非法的更新文件名");
      return true;
    }

    const state = readState();
    const matched = state.releases.find(
      (item) => item.fileName === decodedName && String(item.fileName || "").toLowerCase().endsWith(".exe"),
    );
    if (!matched) {
      fail(res, 404, "未找到指定的已发布安装包");
      return true;
    }

    const resolved = path.resolve(rootDir, decodedName);
    if (!resolved.startsWith(`${rootDir}${path.sep}`) || !fs.existsSync(resolved)) {
      fail(res, 404, "安装包文件不存在");
      return true;
    }

    const stat = fs.statSync(resolved);
    const encodedName = encodeURIComponent(decodedName);
    res.writeHead(200, {
      "Content-Type": "application/octet-stream",
      "Content-Length": String(stat.size),
      "Content-Disposition": `attachment; filename="${decodedName.replace(/[^a-zA-Z0-9._-]/g, "_")}"; filename*=UTF-8''${encodedName}`,
      "Cache-Control": "public, max-age=31536000, immutable",
    });
    if (method === "HEAD") {
      res.end();
      return true;
    }
    const stream = fs.createReadStream(resolved);
    stream.on("error", () => {
      if (!res.headersSent) {
        fail(res, 500, "读取安装包流失败");
      } else {
        res.destroy();
      }
    });
    stream.pipe(res);
    return true;
  }

  async function handleAdminRoute({ req, res, url, pathname, method, user, json, fail }) {
    if (pathname !== "/bot-plaza/desktop-releases" && !pathname.startsWith("/bot-plaza/desktop-releases/")) {
      return false;
    }

    requireEnterpriseRole(user, "admin");

    if (method === "GET" && pathname === "/bot-plaza/desktop-releases") {
      json(res, 200, listReleases());
      return true;
    }

    if (method === "POST" && pathname === "/bot-plaza/desktop-releases") {
      try {
        const rawVersion = req.headers["x-release-version"] || url.searchParams.get("version") || "";
        const rawFileName =
          decodeHeaderUtf8(req.headers["x-release-filename"]) || url.searchParams.get("fileName") || "";
        const releaseNotes = decodeNotesHeader(req, url);

        const version = validateReleaseVersion(rawVersion);
        const fileName = validateExeFileName(rawFileName);

        const state = readState();
        if (state.releases.some((item) => item.version === version)) {
          throw httpError(409, `版本号 v${version} 已存在，请使用新的版本号`);
        }
        if (state.releases.some((item) => item.fileName === fileName)) {
          throw httpError(409, `安装包文件名 ${fileName} 已被其他版本占用，请在文件名中包含版本号`);
        }

        fs.mkdirSync(rootDir, { recursive: true });
        const tmpPath = path.join(
          rootDir,
          `.upload.${process.pid}.${Date.now()}.${Math.random().toString(16).slice(2)}.tmp`,
        );
        const finalPath = path.resolve(rootDir, fileName);
        if (!finalPath.startsWith(`${rootDir}${path.sep}`)) {
          throw httpError(400, "非法的目标文件路径");
        }

        const { size, sha512 } = await streamAndValidateExe(req, tmpPath, { maxBytes });
        fs.renameSync(tmpPath, finalPath);

        const record = {
          version,
          fileName,
          size,
          sha512,
          releaseNotes,
          publishedAt: new Date().toISOString(),
          publishedBy: user?.display_name || user?.username || user?.id || "admin",
        };

        const nextState = {
          currentVersion: version,
          releases: [record, ...state.releases],
        };

        writeFileAtomic(latestYmlPath, buildLatestYml(record));
        writeState(nextState);

        json(res, 201, {
          release: { ...record, isCurrent: true },
          ...listReleases(),
        });
      } catch (err) {
        fail(res, err?.status || 400, err?.message || "上传发布失败");
      }
      return true;
    }

    const delMatch = pathname.match(/^\/bot-plaza\/desktop-releases\/([^/]+)$/);
    if (delMatch && method === "DELETE") {
      const targetVersion = decodeURIComponent(delMatch[1]).replace(/^v/i, "");
      const state = readState();
      const idx = state.releases.findIndex((item) => item.version === targetVersion);
      if (idx === -1) {
        fail(res, 404, `未找到版本 v${targetVersion}`);
        return true;
      }
      if (state.releases.length <= 1 || state.currentVersion === targetVersion) {
        fail(res, 409, "不能删除当前线上生效版本，请先发布新版本后再清理历史旧版");
        return true;
      }
      const [removed] = state.releases.splice(idx, 1);
      writeState(state);

      const stillReferenced = state.releases.some((item) => item.fileName === removed.fileName);
      if (!stillReferenced && removed.fileName) {
        const targetFile = path.resolve(rootDir, removed.fileName);
        if (targetFile.startsWith(`${rootDir}${path.sep}`) && fs.existsSync(targetFile)) {
          fs.rmSync(targetFile, { force: true });
        }
      }

      json(res, 200, {
        deleted: targetVersion,
        ...listReleases(),
      });
      return true;
    }

    fail(res, 405, "不支持的请求方法");
    return true;
  }

  return {
    rootDir,
    metadataPath,
    latestYmlPath,
    listReleases,
    handlePublicRoute,
    handleAdminRoute,
  };
}
