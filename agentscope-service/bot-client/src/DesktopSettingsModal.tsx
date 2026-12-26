import { useEffect, useState, type FormEvent } from "react";
import { validateUpdateFeedUrl } from "./desktopConfigValidation";

export interface DesktopInfo {
  appName: string;
  version: string;
  platform: string;
  arch: string;
  platformKey: string;
  mode: "embedded" | "remote";
  activeUrl: string;
  adapterReady: boolean;
  isPackaged: boolean;
}

export interface DesktopConfig {
  mode: "embedded" | "remote";
  remoteUrl: string;
  backendServiceUrl: string;
  updateFeedUrl: string;
  allowInsecureIntranetUpdate: boolean;
  minimizeToTray: boolean;
}

export interface UpdateArtifact {
  platformKey: string;
  url: string;
  sha256: string;
  size: number;
  fileName: string;
}

export interface UpdateCheckResult {
  status: "unconfigured" | "up-to-date" | "available";
  currentVersion: string;
  latestVersion?: string;
  downgradeBlocked?: boolean;
  pubDate?: string;
  notes?: string;
  sourceFormat?: string;
  message?: string;
  artifact?: UpdateArtifact;
}

export interface UpdateDownloadResult {
  verified: boolean;
  filePath: string;
  sha256: string;
  bytes: number;
}

export interface DesktopNavigatePayload {
  action: "open-plaza" | "open-desktop-settings" | "import-bot-package";
  fileName?: string;
  rawText?: string;
}

export interface HarnessDesktopBridge {
  isDesktop: boolean;
  getInfo: () => Promise<DesktopInfo>;
  getConfig: () => Promise<DesktopConfig>;
  saveConfig: (patch: Partial<DesktopConfig>) => Promise<{
    config: DesktopConfig;
    activeUrl: string;
    reloaded: boolean;
  }>;
  checkForUpdates: () => Promise<UpdateCheckResult>;
  downloadUpdate: (artifact: UpdateArtifact) => Promise<UpdateDownloadResult>;
  installDownloadedUpdate: (filePath: string) => Promise<{
    opened: boolean;
    revealedInFolder: boolean;
    filePath: string;
    note?: string;
  }>;
  openBotPlaza: () => Promise<{ ok: boolean }>;
  pickAndReadBotPackage: () => Promise<{ canceled: boolean; fileName?: string; rawText?: string }>;
  onNavigate: (cb: (payload: DesktopNavigatePayload) => void) => () => void;
}

declare global {
  interface Window {
    harnessDesktop?: HarnessDesktopBridge;
  }
}

export function getDesktopBridge(): HarnessDesktopBridge | null {
  if (typeof window === "undefined") return null;
  return window.harnessDesktop && window.harnessDesktop.isDesktop ? window.harnessDesktop : null;
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return "";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function DesktopSettingsModal({
  open,
  onClose,
  onOpenPlaza,
  onImportPackage,
}: {
  open: boolean;
  onClose: () => void;
  onOpenPlaza?: () => void;
  onImportPackage?: (pkg: { fileName?: string; rawText: string }) => void;
}) {
  const bridge = getDesktopBridge();
  const [info, setInfo] = useState<DesktopInfo | null>(null);
  const [mode, setMode] = useState<"embedded" | "remote">("embedded");
  const [remoteUrl, setRemoteUrl] = useState("");
  const [backendServiceUrl, setBackendServiceUrl] = useState("");
  const [updateFeedUrl, setUpdateFeedUrl] = useState("");
  const [allowInsecureIntranetUpdate, setAllowInsecureIntranetUpdate] = useState(true);
  const [minimizeToTray, setMinimizeToTray] = useState(true);

  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updateResult, setUpdateResult] = useState<UpdateCheckResult | null>(null);
  const [downloading, setDownloading] = useState(false);
  const [downloaded, setDownloaded] = useState<UpdateDownloadResult | null>(null);
  const [installConfirmOpen, setInstallConfirmOpen] = useState(false);
  const [installing, setInstalling] = useState(false);

  useEffect(() => {
    if (!open || !bridge) return;
    let active = true;
    setError("");
    setNotice("");
    Promise.all([bridge.getInfo(), bridge.getConfig()])
      .then(([nextInfo, cfg]) => {
        if (!active) return;
        setInfo(nextInfo);
        setMode(cfg.mode || "embedded");
        setRemoteUrl(cfg.remoteUrl || "");
        setBackendServiceUrl(cfg.backendServiceUrl || "");
        setUpdateFeedUrl(cfg.updateFeedUrl || "");
        setAllowInsecureIntranetUpdate(cfg.allowInsecureIntranetUpdate ?? true);
        setMinimizeToTray(cfg.minimizeToTray ?? true);
      })
      .catch((err) => {
        if (!active) return;
        setError(err instanceof Error ? err.message : "读取桌面配置失败");
      });
    return () => {
      active = false;
    };
  }, [open, bridge]);

  if (!open || !bridge) return null;

  async function handleSave(event: FormEvent) {
    event.preventDefault();
    if (!bridge) return;
    const feedValidation = validateUpdateFeedUrl(updateFeedUrl);
    if (!feedValidation.ok) {
      setError(feedValidation.error);
      setNotice("");
      return;
    }
    setSaving(true);
    setError("");
    setNotice("");
    try {
      const res = await bridge.saveConfig({
        mode,
        remoteUrl: remoteUrl.trim(),
        backendServiceUrl: backendServiceUrl.trim(),
        updateFeedUrl: feedValidation.normalized,
        allowInsecureIntranetUpdate,
        minimizeToTray,
      });
      const nextInfo = await bridge.getInfo();
      setInfo(nextInfo);
      setNotice(res.reloaded ? "配置已保存并切换运行地址" : "配置已保存，立即生效");
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存桌面配置失败");
    } finally {
      setSaving(false);
    }
  }

  async function handleCheckUpdates() {
    if (!bridge) return;
    const feedValidation = validateUpdateFeedUrl(updateFeedUrl);
    if (!feedValidation.ok) {
      setUpdateResult(null);
      setDownloaded(null);
      setInstallConfirmOpen(false);
      setError(feedValidation.error);
      setNotice("");
      return;
    }
    setCheckingUpdate(true);
    setError("");
    setNotice("");
    setDownloaded(null);
    setInstallConfirmOpen(false);
    try {
      // Save current feed URL first so user can check immediately after typing
      await bridge.saveConfig({
        updateFeedUrl: feedValidation.normalized,
        allowInsecureIntranetUpdate,
      });
      const res = await bridge.checkForUpdates();
      setUpdateResult(res);
    } catch (err) {
      setUpdateResult(null);
      setError(err instanceof Error ? err.message : "检查更新失败");
    } finally {
      setCheckingUpdate(false);
    }
  }

  async function handleDownloadUpdate() {
    if (!bridge || !updateResult?.artifact) return;
    setDownloading(true);
    setError("");
    setNotice("");
    try {
      const res = await bridge.downloadUpdate(updateResult.artifact);
      setDownloaded(res);
      setInstallConfirmOpen(true);
      setNotice("安装包下载完成，SHA256 完整性校验已通过");
    } catch (err) {
      setDownloaded(null);
      setInstallConfirmOpen(false);
      setError(err instanceof Error ? err.message : "下载或 SHA256 校验失败");
    } finally {
      setDownloading(false);
    }
  }

  async function handleInstallUpdate() {
    if (!bridge || !downloaded?.filePath) return;
    setInstalling(true);
    setError("");
    try {
      const res = await bridge.installDownloadedUpdate(downloaded.filePath);
      setInstallConfirmOpen(false);
      setNotice(
        res.opened
          ? "已启动安装包程序，请按系统向导完成升级"
          : "已在系统文件管理器中定位校验通过的安装包，请手动运行升级",
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "启动安装包失败");
    } finally {
      setInstalling(false);
    }
  }

  async function handlePickBotPackage() {
    if (!bridge) return;
    setError("");
    try {
      const picked = await bridge.pickAndReadBotPackage();
      if (!picked.canceled && picked.rawText) {
        onImportPackage?.({ fileName: picked.fileName, rawText: picked.rawText });
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "读取 Bot 包文件失败");
    }
  }

  return (
    <div
      className="ds-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="桌面设置与更新"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="ds-modal">
        <div className="ds-header">
          <div>
            <div className="ds-title-row">
              <h2 className="ds-title">{info?.appName || "华大智能体工作台"}</h2>
              <span className="ds-badge ds-badge-accent">v{info?.version || "0.1.0"}</span>
              <span className="ds-badge">
                {info?.mode === "remote" ? "远程直连模式" : "本地内置托管"}
              </span>
            </div>
            <p className="ds-subtitle">
              桌面运行环境：{info?.platformKey || "desktop"}
              {info?.activeUrl ? ` · 当前地址：${info.activeUrl}` : ""}
            </p>
          </div>
          <button type="button" className="ds-close" onClick={onClose} aria-label="关闭">
            ×
          </button>
        </div>

        <div className="ds-body">
          {error ? <div className="ds-alert ds-alert-danger">{error}</div> : null}
          {notice ? <div className="ds-alert ds-alert-ok">{notice}</div> : null}

          <div className="ds-quick-bar">
            {onOpenPlaza ? (
              <button type="button" className="ds-btn" onClick={onOpenPlaza}>
                打开 Bot 广场
              </button>
            ) : null}
            {onImportPackage ? (
              <button type="button" className="ds-btn" onClick={handlePickBotPackage}>
                导入 .agentscope-bot.json
              </button>
            ) : null}
          </div>

          <form className="ds-form" onSubmit={handleSave}>
            <div className="ds-section">
              <div className="ds-section-title">运行模式与服务端连接</div>
              <div className="ds-mode-grid">
                <label className={`ds-mode-card${mode === "embedded" ? " is-active" : ""}`}>
                  <input
                    type="radio"
                    name="desktopMode"
                    value="embedded"
                    checked={mode === "embedded"}
                    onChange={() => setMode("embedded")}
                  />
                  <div>
                    <div className="ds-mode-name">本地内置托管（推荐）</div>
                    <div className="ds-mode-desc">自动拉起内置静态页与本地轻适配层，开箱即用</div>
                  </div>
                </label>
                <label className={`ds-mode-card${mode === "remote" ? " is-active" : ""}`}>
                  <input
                    type="radio"
                    name="desktopMode"
                    value="remote"
                    checked={mode === "remote"}
                    onChange={() => setMode("remote")}
                  />
                  <div>
                    <div className="ds-mode-name">远程直连企业内网</div>
                    <div className="ds-mode-desc">直接加载企业内网部署的 bot-client Web 地址</div>
                  </div>
                </label>
              </div>

              {mode === "embedded" ? (
                <div className="ds-field">
                  <label className="ds-label" htmlFor="ds-backend-url">
                    企业内网服务端地址（可选，传递给本地适配层 JAVA_BASE）
                  </label>
                  <input
                    id="ds-backend-url"
                    className="ds-input"
                    value={backendServiceUrl}
                    onChange={(e) => setBackendServiceUrl(e.target.value)}
                    placeholder="例如：http://10.x.x.x:28080（留空则使用默认本地地址）"
                  />
                </div>
              ) : (
                <div className="ds-field">
                  <label className="ds-label" htmlFor="ds-remote-url">
                    企业内网工作台地址（Remote URL）
                  </label>
                  <input
                    id="ds-remote-url"
                    className="ds-input"
                    value={remoteUrl}
                    onChange={(e) => setRemoteUrl(e.target.value)}
                    placeholder="例如：https://bot.intranet.local 或 http://10.x.x.x:52774"
                  />
                </div>
              )}

              <label className="ds-check-row">
                <input
                  type="checkbox"
                  checked={minimizeToTray}
                  onChange={(e) => setMinimizeToTray(e.target.checked)}
                />
                <span>关闭主窗口时最小化至系统托盘常驻（不退出应用）</span>
              </label>
            </div>

            <div className="ds-section">
              <div className="ds-section-title">企业内网自动更新（安全 SHA256 校验）</div>
              <div className="ds-field">
                <label className="ds-label" htmlFor="ds-update-feed">
                  更新清单元数据地址（默认留空，支持企业内网 latest.json 或 GitHub Releases JSON）
                </label>
                <div className="ds-input-row">
                  <input
                    id="ds-update-feed"
                    className="ds-input"
                    value={updateFeedUrl}
                    onChange={(e) => setUpdateFeedUrl(e.target.value)}
                    placeholder="留空不连外网；示例：https://intranet.local/releases/latest.json"
                  />
                  <button
                    type="button"
                    className="ds-btn ds-btn-primary"
                    disabled={checkingUpdate}
                    onClick={handleCheckUpdates}
                  >
                    {checkingUpdate ? "检查中…" : "检查更新"}
                  </button>
                </div>
              </div>

              <label className="ds-check-row">
                <input
                  type="checkbox"
                  checked={allowInsecureIntranetUpdate}
                  onChange={(e) => setAllowInsecureIntranetUpdate(e.target.checked)}
                />
                <span>允许企业内网私网 / 回环 HTTP 更新源（公网非 HTTPS 一律阻断）</span>
              </label>

              {updateResult ? (
                <div className="ds-update-card">
                  <div className="ds-update-head">
                    <div className="ds-update-title">
                      {updateResult.status === "available"
                        ? `发现新版本 v${updateResult.latestVersion}`
                        : updateResult.status === "up-to-date"
                          ? "当前已是最新版本"
                          : "尚未配置更新源"}
                    </div>
                    <span
                      className={`ds-badge ${
                        updateResult.status === "available"
                          ? "ds-badge-accent"
                          : updateResult.status === "up-to-date"
                            ? "ds-badge-ok"
                            : ""
                      }`}
                    >
                      {updateResult.status === "available"
                        ? `v${updateResult.currentVersion} → v${updateResult.latestVersion}`
                        : `v${updateResult.currentVersion}`}
                    </span>
                  </div>

                  {updateResult.message ? (
                    <p className="ds-update-msg">{updateResult.message}</p>
                  ) : null}

                  {updateResult.notes ? (
                    <pre className="ds-update-notes">{updateResult.notes}</pre>
                  ) : null}

                  {updateResult.artifact ? (
                    <div className="ds-artifact-meta">
                      <div className="ds-artifact-row">
                        <span className="ds-artifact-key">安装包</span>
                        <span className="ds-artifact-val">
                          {updateResult.artifact.fileName}
                          {updateResult.artifact.size ? `（${formatBytes(updateResult.artifact.size)}）` : ""}
                        </span>
                      </div>
                      <div className="ds-artifact-row">
                        <span className="ds-artifact-key">清单 SHA256</span>
                        <code className="ds-hash">{updateResult.artifact.sha256}</code>
                      </div>
                    </div>
                  ) : null}

                  {updateResult.status === "available" && updateResult.artifact && !downloaded ? (
                    <div className="ds-update-actions">
                      <button
                        type="button"
                        className="ds-btn ds-btn-primary"
                        disabled={downloading}
                        onClick={handleDownloadUpdate}
                      >
                        {downloading ? "下载并校验 SHA256…" : "下载并校验安装包"}
                      </button>
                    </div>
                  ) : null}

                  {downloaded && downloaded.verified ? (
                    <div className="ds-verify-box">
                      <div className="ds-verify-head">
                        <span className="ds-badge ds-badge-ok">SHA256 校验通过</span>
                        <span className="ds-verify-size">{formatBytes(downloaded.bytes)}</span>
                      </div>
                      <div className="ds-verify-path">{downloaded.filePath}</div>
                      {installConfirmOpen ? (
                        <div className="ds-confirm-bar">
                          <span className="ds-confirm-text">
                            确认启动已通过 SHA256 校验的安装包进行升级？
                          </span>
                          <div className="ds-confirm-btns">
                            <button
                              type="button"
                              className="ds-btn"
                              onClick={() => setInstallConfirmOpen(false)}
                            >
                              稍后安装
                            </button>
                            <button
                              type="button"
                              className="ds-btn ds-btn-primary"
                              disabled={installing}
                              onClick={handleInstallUpdate}
                            >
                              {installing ? "正在启动…" : "确认安装更新"}
                            </button>
                          </div>
                        </div>
                      ) : (
                        <div className="ds-update-actions">
                          <button
                            type="button"
                            className="ds-btn ds-btn-primary"
                            onClick={() => setInstallConfirmOpen(true)}
                          >
                            安装已校验更新包
                          </button>
                        </div>
                      )}
                    </div>
                  ) : null}
                </div>
              ) : null}
            </div>

            <div className="ds-footer">
              <button type="button" className="ds-btn" onClick={onClose}>
                关闭
              </button>
              <button type="submit" className="ds-btn ds-btn-primary" disabled={saving}>
                {saving ? "保存中…" : "保存配置"}
              </button>
            </div>
          </form>
        </div>
      </div>
    </div>
  );
}
