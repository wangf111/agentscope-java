import { useCallback, useEffect, useRef, useState, type ChangeEvent, type DragEvent, type FormEvent } from "react";
import { getToken } from "./api";

export interface DesktopReleaseItem {
  version: string;
  fileName: string;
  size: number;
  sha512: string;
  releaseNotes?: string;
  publishedAt: string;
  publishedBy?: string;
  isCurrent?: boolean;
}

interface DesktopReleaseListResponse {
  currentVersion: string;
  updateFeedPath: string;
  latestYmlReady: boolean;
  releases: DesktopReleaseItem[];
}

const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;

function formatSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

function formatUtc8Time(iso: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat("zh-CN", {
    timeZone: "Asia/Shanghai",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  }).format(d);
}

function encodeUtf8Base64(input: string): string {
  const bytes = new TextEncoder().encode(input);
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

function extractErrorMessage(text: string, fallback: string): string {
  if (!text) return fallback;
  try {
    const parsed = JSON.parse(text);
    if (typeof parsed?.error === "string" && parsed.error) return parsed.error;
    if (typeof parsed?.detail === "string" && parsed.detail) return parsed.detail;
  } catch {
    // ignore
  }
  return text || fallback;
}

export function DesktopReleaseView({ onBack }: { onBack: () => void }) {
  const [data, setData] = useState<DesktopReleaseListResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [dragActive, setDragActive] = useState(false);
  const [version, setVersion] = useState("");
  const [releaseNotes, setReleaseNotes] = useState("");
  const [uploading, setUploading] = useState(false);
  const [uploadPercent, setUploadPercent] = useState(0);

  const [confirmDeleteVersion, setConfirmDeleteVersion] = useState("");
  const [deletingVersion, setDeletingVersion] = useState("");

  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const fetchReleases = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const headers = new Headers();
      const token = getToken();
      if (token) headers.set("Authorization", `Bearer ${token}`);
      const res = await fetch("/bot-plaza/desktop-releases", { headers });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(extractErrorMessage(text, `加载发版记录失败（HTTP ${res.status}）`));
      }
      const json = (await res.json()) as DesktopReleaseListResponse;
      setData(json);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载发版记录失败");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    fetchReleases();
  }, [fetchReleases]);

  const normalizedVersion = version.trim().replace(/^v/i, "");
  const versionValid = !normalizedVersion || SEMVER_RE.test(normalizedVersion);

  function pickFile(file: File | null) {
    setError("");
    setNotice("");
    if (!file) {
      setSelectedFile(null);
      return;
    }
    if (!file.name.toLowerCase().endsWith(".exe")) {
      setError("仅支持选择 Windows .exe 安装包文件");
      return;
    }
    setSelectedFile(file);
    // If version input is empty, try to infer semver from filename (e.g. Setup-0.2.0.exe)
    if (!version.trim()) {
      const match = /(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)/.exec(file.name);
      if (match) setVersion(match[1]);
    }
  }

  function handleFileChange(e: ChangeEvent<HTMLInputElement>) {
    pickFile(e.target.files?.[0] || null);
  }

  function handleDrop(e: DragEvent<HTMLDivElement>) {
    e.preventDefault();
    setDragActive(false);
    pickFile(e.dataTransfer.files?.[0] || null);
  }

  async function handlePublish(e: FormEvent) {
    e.preventDefault();
    setError("");
    setNotice("");

    if (!selectedFile) {
      setError("请先选择要发布的 Windows .exe 安装包");
      return;
    }
    if (!normalizedVersion || !SEMVER_RE.test(normalizedVersion)) {
      setError("请填写合法的 SemVer 版本号（例如 0.2.0）");
      return;
    }

    setUploading(true);
    setUploadPercent(0);

    try {
      const result = await new Promise<DesktopReleaseListResponse>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        xhr.open("POST", "/bot-plaza/desktop-releases", true);
        const token = getToken();
        if (token) xhr.setRequestHeader("Authorization", `Bearer ${token}`);
        xhr.setRequestHeader("Content-Type", "application/octet-stream");
        xhr.setRequestHeader("X-Release-Version", normalizedVersion);
        xhr.setRequestHeader("X-Release-Filename", encodeURIComponent(selectedFile.name));
        if (releaseNotes.trim()) {
          xhr.setRequestHeader("X-Release-Notes-Base64", encodeUtf8Base64(releaseNotes.trim()));
        }

        xhr.upload.onprogress = (evt) => {
          if (evt.lengthComputable && evt.total > 0) {
            setUploadPercent(Math.min(100, Math.round((evt.loaded / evt.total) * 100)));
          }
        };

        xhr.onload = () => {
          if (xhr.status >= 200 && xhr.status < 300) {
            setUploadPercent(100);
            try {
              resolve(JSON.parse(xhr.responseText) as DesktopReleaseListResponse);
            } catch {
              reject(new Error("服务端返回数据格式异常"));
            }
          } else {
            reject(new Error(extractErrorMessage(xhr.responseText, `发布失败（HTTP ${xhr.status}）`)));
          }
        };

        xhr.onerror = () => reject(new Error("上传中断，请检查网络连接后重试"));
        xhr.onabort = () => reject(new Error("上传已取消"));
        xhr.send(selectedFile);
      });

      setData({
        currentVersion: result.currentVersion,
        updateFeedPath: result.updateFeedPath,
        latestYmlReady: result.latestYmlReady,
        releases: result.releases,
      });
      setSelectedFile(null);
      setVersion("");
      setReleaseNotes("");
      if (fileInputRef.current) fileInputRef.current.value = "";
      setNotice(`版本 v${normalizedVersion} 发布成功，桌面端将自动检测到新版本`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "上传发布失败");
    } finally {
      setUploading(false);
    }
  }

  async function handleDelete(targetVersion: string) {
    setDeletingVersion(targetVersion);
    setError("");
    setNotice("");
    try {
      const headers = new Headers();
      const token = getToken();
      if (token) headers.set("Authorization", `Bearer ${token}`);
      const res = await fetch(`/bot-plaza/desktop-releases/${encodeURIComponent(targetVersion)}`, {
        method: "DELETE",
        headers,
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(extractErrorMessage(text, `删除失败（HTTP ${res.status}）`));
      }
      const next = (await res.json()) as DesktopReleaseListResponse;
      setData({
        currentVersion: next.currentVersion,
        updateFeedPath: next.updateFeedPath,
        latestYmlReady: next.latestYmlReady,
        releases: next.releases,
      });
      setConfirmDeleteVersion("");
      setNotice(`已删除历史版本 v${targetVersion}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除历史版本失败");
    } finally {
      setDeletingVersion("");
    }
  }

  const releases = data?.releases || [];
  const currentVersion = data?.currentVersion || "";
  const feedPath = data?.updateFeedPath || "/desktop-updates/";

  return (
    <div className="dr-page">
      <div className="dr-container">
        <header className="dr-header">
          <div className="dr-header-left">
            <button type="button" className="dr-back-btn" onClick={onBack}>
              ← 返回
            </button>
            <div>
              <h1 className="dr-title">客户端发版</h1>
              <p className="dr-subtitle">
                上传 Windows 安装包（.exe），服务端自动计算校验摘要并生成更新清单，员工桌面端静默检测升级
              </p>
            </div>
          </div>
          <button
            type="button"
            className="dr-btn dr-btn-secondary"
            disabled={loading}
            onClick={fetchReleases}
          >
            {loading ? "刷新中…" : "刷新"}
          </button>
        </header>

        {error ? (
          <div className="dr-alert dr-alert-error" role="alert">
            {error}
          </div>
        ) : null}
        {notice ? <div className="dr-alert dr-alert-success">{notice}</div> : null}

        <section className="dr-stats" aria-label="发版概览">
          <div className="dr-stat-card">
            <span className="dr-stat-label">当前线上版本</span>
            <span className="dr-stat-value dr-stat-value-accent">
              {currentVersion ? `v${currentVersion}` : "暂未发布"}
            </span>
            <span className="dr-stat-sub">
              {data?.latestYmlReady ? "latest.yml 更新清单已生效" : "上传首个版本后自动启用"}
            </span>
          </div>
          <div className="dr-stat-card">
            <span className="dr-stat-label">内网更新通道</span>
            <span className="dr-stat-value dr-stat-mono">{feedPath}</span>
            <span className="dr-stat-sub">桌面端自动推导，员工零配置</span>
          </div>
          <div className="dr-stat-card">
            <span className="dr-stat-label">已发布版本</span>
            <span className="dr-stat-value">{releases.length}</span>
            <span className="dr-stat-sub">保留历史版本记录与安装包</span>
          </div>
        </section>

        <section className="dr-card" aria-label="发布新版本">
          <div className="dr-card-head">
            <h2 className="dr-card-title">发布新版本</h2>
            <span className="dr-card-hint">仅支持标准 Windows NSIS 安装包（.exe）</span>
          </div>

          <form className="dr-form" onSubmit={handlePublish}>
            <div
              className={`dr-dropzone${dragActive ? " dr-dropzone-active" : ""}${selectedFile ? " dr-dropzone-selected" : ""}`}
              onDragOver={(e) => {
                e.preventDefault();
                setDragActive(true);
              }}
              onDragLeave={() => setDragActive(false)}
              onDrop={handleDrop}
            >
              <input
                ref={fileInputRef}
                id="dr-exe-file"
                className="dr-file-input"
                type="file"
                accept=".exe"
                disabled={uploading}
                onChange={handleFileChange}
              />
              {selectedFile ? (
                <div className="dr-file-picked">
                  <div className="dr-file-name">{selectedFile.name}</div>
                  <div className="dr-file-meta">{formatSize(selectedFile.size)}</div>
                  <button
                    type="button"
                    className="dr-btn dr-btn-ghost dr-btn-sm"
                    disabled={uploading}
                    onClick={() => {
                      setSelectedFile(null);
                      if (fileInputRef.current) fileInputRef.current.value = "";
                    }}
                  >
                    重新选择
                  </button>
                </div>
              ) : (
                <label className="dr-dropzone-label" htmlFor="dr-exe-file">
                  <span className="dr-dropzone-primary">点击选择 .exe 安装包，或将文件拖拽至此处</span>
                  <span className="dr-dropzone-secondary">服务端流式落盘并自动校验 PE 文件头与 SHA512 完整性</span>
                </label>
              )}
            </div>

            <div className="dr-form-grid">
              <div className="dr-field">
                <label className="dr-label" htmlFor="dr-version-input">
                  版本号（SemVer）
                </label>
                <input
                  id="dr-version-input"
                  className={`dr-input${!versionValid ? " dr-input-invalid" : ""}`}
                  type="text"
                  placeholder="例如 0.2.0"
                  disabled={uploading}
                  value={version}
                  onChange={(e) => setVersion(e.target.value)}
                />
                {!versionValid ? (
                  <span className="dr-field-error">请输入标准 SemVer 格式（如 0.2.0）</span>
                ) : null}
              </div>

              <div className="dr-field dr-field-notes">
                <label className="dr-label" htmlFor="dr-notes-input">
                  更新说明（可选）
                </label>
                <textarea
                  id="dr-notes-input"
                  className="dr-textarea"
                  rows={2}
                  placeholder="向员工展示本次更新的亮点或修复内容"
                  disabled={uploading}
                  value={releaseNotes}
                  onChange={(e) => setReleaseNotes(e.target.value)}
                />
              </div>
            </div>

            {uploading ? (
              <div className="dr-progress-box">
                <div className="dr-progress-meta">
                  <span>正在上传并生成更新清单…</span>
                  <span>{uploadPercent}%</span>
                </div>
                <progress className="dr-progress" max={100} value={uploadPercent} />
              </div>
            ) : null}

            <div className="dr-form-actions">
              <button
                type="submit"
                className="dr-btn dr-btn-primary"
                disabled={uploading || !selectedFile || !normalizedVersion || !versionValid}
              >
                {uploading ? `正在发布 (${uploadPercent}%)…` : "上传并发布"}
              </button>
            </div>
          </form>
        </section>

        <section className="dr-card" aria-label="历史版本记录">
          <div className="dr-card-head">
            <h2 className="dr-card-title">历史版本记录</h2>
            <span className="dr-card-hint">当前线上版本受保护，仅可删除历史旧版</span>
          </div>

          {loading && !data ? (
            <div className="dr-empty">正在加载版本记录…</div>
          ) : releases.length === 0 ? (
            <div className="dr-empty">尚未发布任何桌面客户端版本</div>
          ) : (
            <div className="dr-table-wrap">
              <table className="dr-table">
                <thead>
                  <tr>
                    <th>版本</th>
                    <th>安装包文件名</th>
                    <th>体积</th>
                    <th>发布时间 (UTC+8)</th>
                    <th>更新说明</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {releases.map((item) => {
                    const isConfirming = confirmDeleteVersion === item.version;
                    const isDeleting = deletingVersion === item.version;
                    return (
                      <tr key={item.version}>
                        <td className="dr-cell-nowrap">
                          <div className="dr-ver-cell">
                            <span className="dr-ver-text">v{item.version}</span>
                            {item.isCurrent ? (
                              <span className="dr-badge-current">当前线上</span>
                            ) : (
                              <span className="dr-badge-history">历史版本</span>
                            )}
                          </div>
                        </td>
                        <td className="dr-cell-file" title={item.fileName}>
                          {item.fileName}
                        </td>
                        <td className="dr-cell-nowrap">{formatSize(item.size)}</td>
                        <td className="dr-cell-nowrap">{formatUtc8Time(item.publishedAt)}</td>
                        <td className="dr-cell-notes">{item.releaseNotes || "—"}</td>
                        <td className="dr-cell-nowrap">
                          {item.isCurrent ? (
                            <span className="dr-protected-label">线上生效中</span>
                          ) : isConfirming ? (
                            <div className="dr-inline-confirm">
                              <button
                                type="button"
                                className="dr-btn dr-btn-danger dr-btn-sm"
                                disabled={isDeleting}
                                onClick={() => handleDelete(item.version)}
                              >
                                {isDeleting ? "删除中…" : "确认删除"}
                              </button>
                              <button
                                type="button"
                                className="dr-btn dr-btn-ghost dr-btn-sm"
                                disabled={isDeleting}
                                onClick={() => setConfirmDeleteVersion("")}
                              >
                                取消
                              </button>
                            </div>
                          ) : (
                            <button
                              type="button"
                              className="dr-btn dr-btn-ghost dr-btn-sm dr-btn-danger-text"
                              onClick={() => setConfirmDeleteVersion(item.version)}
                            >
                              删除
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
