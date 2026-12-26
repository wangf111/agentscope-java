import { useEffect, useState, type FormEvent } from "react";
import { validateRemoteServerUrl } from "./desktopConfigValidation";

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
  needsServerSetup?: boolean;
  lastLoadError?: string;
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
  sha256?: string;
  sha512?: string;
  size: number;
  fileName: string;
  managedByElectronUpdater?: boolean;
}

export interface UpdateCheckResult {
  status:
    | "idle"
    | "checking"
    | "unconfigured"
    | "up-to-date"
    | "available"
    | "downloading"
    | "downloaded"
    | "offline-fallback";
  currentVersion: string;
  latestVersion?: string;
  downgradeBlocked?: boolean;
  pubDate?: string;
  notes?: string;
  sourceFormat?: string;
  message?: string;
  silent?: boolean;
  percent?: number;
  transferred?: number;
  total?: number;
  verified?: boolean;
  managedByElectronUpdater?: boolean;
  artifact?: UpdateArtifact;
}

export interface UpdateDownloadResult {
  verified: boolean;
  filePath?: string;
  sha256?: string;
  sha512?: string;
  bytes?: number;
  status?: string;
  managedByElectronUpdater?: boolean;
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
    needsServerSetup?: boolean;
    lastLoadError?: string;
  }>;
  checkForUpdates: () => Promise<UpdateCheckResult>;
  downloadUpdate: (artifact?: UpdateArtifact) => Promise<UpdateDownloadResult>;
  installDownloadedUpdate: (filePath: string) => Promise<{
    opened: boolean;
    revealedInFolder: boolean;
    filePath: string;
    note?: string;
  }>;
  quitAndInstall?: () => Promise<{ restarting: boolean; note?: string }>;
  openBotPlaza: () => Promise<{ ok: boolean }>;
  pickAndReadBotPackage: () => Promise<{ canceled: boolean; fileName?: string; rawText?: string }>;
  onNavigate: (cb: (payload: DesktopNavigatePayload) => void) => () => void;
  onUpdateStatus?: (cb: (status: UpdateCheckResult) => void) => () => void;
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

export function DesktopUpdateBanner({
  status,
  onOpenSettings,
  onDismiss,
}: {
  status: UpdateCheckResult | null;
  onOpenSettings: () => void;
  onDismiss: () => void;
}) {
  const bridge = getDesktopBridge();
  const [confirmRestart, setConfirmRestart] = useState(false);
  const [busy, setBusy] = useState(false);
  const [bannerError, setBannerError] = useState("");

  if (!bridge || !status) return null;
  if (status.status !== "available" && status.status !== "downloading" && status.status !== "downloaded") {
    return null;
  }

  async function handleQuickDownload() {
    if (!bridge || !status) return;
    setBusy(true);
    setBannerError("");
    try {
      await bridge.downloadUpdate(status.artifact);
    } catch (err) {
      setBannerError(err instanceof Error ? err.message : "下载更新失败，请稍后重试");
    } finally {
      setBusy(false);
    }
  }

  async function handleRestartInstall() {
    if (!bridge) return;
    setBusy(true);
    setBannerError("");
    try {
      if (bridge.quitAndInstall) {
        await bridge.quitAndInstall();
      } else {
        onOpenSettings();
      }
    } catch (err) {
      setBannerError(err instanceof Error ? err.message : "重启安装失败");
    } finally {
      setBusy(false);
      setConfirmRestart(false);
    }
  }

  const versionLabel = status.latestVersion ? `v${status.latestVersion}` : "新版本";
  const percent = Math.max(0, Math.min(100, Math.round(status.percent ?? 0)));

  return (
    <div className="ds-update-banner" role="status" aria-live="polite">
      <div className="ds-update-banner-main">
        <span className="ds-update-banner-dot" aria-hidden="true" />
        <div className="ds-update-banner-copy">
          {status.status === "available" ? (
            <span className="ds-update-banner-title">发现新版本 {versionLabel}</span>
          ) : null}
          {status.status === "downloading" ? (
            <div className="ds-update-banner-progress-wrap">
              <span className="ds-update-banner-title">正在下载新版本 {versionLabel}</span>
              <progress className="ds-progress ds-progress-compact" max={100} value={percent} />
              <span className="ds-update-banner-percent">{percent}%</span>
            </div>
          ) : null}
          {status.status === "downloaded" ? (
            <span className="ds-update-banner-title">新版本 {versionLabel} 已准备就绪</span>
          ) : null}
          {bannerError ? <span className="ds-update-banner-error">{bannerError}</span> : null}
        </div>
      </div>

      <div className="ds-update-banner-actions">
        {status.status === "available" ? (
          <>
            <button
              type="button"
              className="ds-btn ds-btn-primary ds-btn-sm"
              disabled={busy}
              onClick={handleQuickDownload}
            >
              {busy ? "正在下载…" : "立即更新"}
            </button>
            <button type="button" className="ds-btn ds-btn-ghost ds-btn-sm" onClick={onDismiss}>
              稍后
            </button>
          </>
        ) : null}

        {status.status === "downloaded" && !confirmRestart ? (
          <>
            <button
              type="button"
              className="ds-btn ds-btn-primary ds-btn-sm"
              onClick={() => setConfirmRestart(true)}
            >
              立即重启安装
            </button>
            <button type="button" className="ds-btn ds-btn-ghost ds-btn-sm" onClick={onDismiss}>
              稍后
            </button>
          </>
        ) : null}

        {status.status === "downloaded" && confirmRestart ? (
          <>
            <span className="ds-update-banner-confirm-text">确认立即重启并安装？</span>
            <button
              type="button"
              className="ds-btn ds-btn-primary ds-btn-sm"
              disabled={busy}
              onClick={handleRestartInstall}
            >
              {busy ? "正在重启…" : "确认重启"}
            </button>
            <button
              type="button"
              className="ds-btn ds-btn-ghost ds-btn-sm"
              onClick={() => setConfirmRestart(false)}
            >
              取消
            </button>
          </>
        ) : null}
      </div>
    </div>
  );
}

export function DesktopFirstLaunchSetup({
  info,
  onOpenSettings,
  onConnected,
}: {
  info: DesktopInfo;
  onOpenSettings?: () => void;
  onConnected: () => void;
}) {
  const bridge = getDesktopBridge();
  const [remoteUrl, setRemoteUrl] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState(info.lastLoadError || "");

  useEffect(() => {
    if (!bridge) return;
    bridge
      .getConfig()
      .then((cfg) => {
        if (cfg.remoteUrl) setRemoteUrl(cfg.remoteUrl);
      })
      .catch(() => {});
  }, [bridge]);

  async function handleConnect(e: FormEvent) {
    e.preventDefault();
    if (!bridge) return;
    setError("");
    const check = validateRemoteServerUrl(remoteUrl, false);
    if (!check.ok) {
      setError(check.error);
      return;
    }
    setSaving(true);
    try {
      await bridge.saveConfig({
        mode: "remote",
        remoteUrl: check.normalized,
      });
      onConnected();
    } catch (err) {
      setError(err instanceof Error ? err.message : "连接服务端失败，请检查地址是否正确");
    } finally {
      setSaving(false);
    }
  }

  async function handleSwitchEmbeddedDebug() {
    if (!bridge) return;
    setError("");
    setSaving(true);
    try {
      await bridge.saveConfig({ mode: "embedded" });
      onConnected();
    } catch (err) {
      setError(err instanceof Error ? err.message : "切换本地模式失败");
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="ds-setup-page">
      <div className="ds-setup-card">
        <div className="ds-setup-header">
          <div className="ds-setup-app-mark" aria-hidden="true">H</div>
          <h1 className="ds-setup-title">{info.appName || "华大智能体工作台"}</h1>
          <p className="ds-setup-subtitle">请输入集团服务端地址以开始使用</p>
        </div>

        {error ? (
          <div className="ds-alert ds-alert-error" role="alert">
            {error}
          </div>
        ) : null}

        <form className="ds-setup-form" onSubmit={handleConnect}>
          <div className="ds-field">
            <label className="ds-label" htmlFor="ds-first-remote-url">
              集团服务端地址
            </label>
            <input
              id="ds-first-remote-url"
              className="ds-input"
              type="text"
              autoFocus
              placeholder="https://harness.example.internal"
              value={remoteUrl}
              onChange={(e) => setRemoteUrl(e.target.value)}
            />
          </div>

          <button type="submit" className="ds-btn ds-btn-primary ds-btn-full" disabled={saving}>
            {saving ? "正在连接…" : "继续"}
          </button>
        </form>

        <details className="ds-adv-details ds-adv-details-subtle">
          <summary className="ds-adv-summary">高级选项</summary>
          <div className="ds-adv-panel">
            <p className="ds-adv-hint">仅用于技术调试，普通员工无需调整。</p>
            <div className="ds-adv-actions">
              <button
                type="button"
                className="ds-btn ds-btn-secondary ds-btn-sm"
                disabled={saving}
                onClick={handleSwitchEmbeddedDebug}
              >
                切换本地托管模式
              </button>
              {onOpenSettings ? (
                <button
                  type="button"
                  className="ds-btn ds-btn-ghost ds-btn-sm"
                  onClick={onOpenSettings}
                >
                  打开桌面设置
                </button>
              ) : null}
            </div>
          </div>
        </details>
      </div>
    </div>
  );
}

export function DesktopSettingsModal({
  open,
  onClose,
  initialUpdateStatus,
}: {
  open: boolean;
  onClose: () => void;
  onOpenPlaza?: () => void;
  onImportPackage?: (pkg: { fileName?: string; rawText: string }) => void;
  initialUpdateStatus?: UpdateCheckResult | null;
}) {
  const bridge = getDesktopBridge();
  const [info, setInfo] = useState<DesktopInfo | null>(null);
  const [minimizeToTray, setMinimizeToTray] = useState(true);

  // Advanced (collapsed by default)
  const [advMode, setAdvMode] = useState<"remote" | "embedded">("remote");
  const [advRemoteUrl, setAdvRemoteUrl] = useState("");
  const [savingAdv, setSavingAdv] = useState(false);

  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updateResult, setUpdateResult] = useState<UpdateCheckResult | null>(initialUpdateStatus || null);
  const [downloading, setDownloading] = useState(false);
  const [downloaded, setDownloaded] = useState<UpdateDownloadResult | null>(null);
  const [installConfirmOpen, setInstallConfirmOpen] = useState(false);
  const [installing, setInstalling] = useState(false);

  useEffect(() => {
    if (initialUpdateStatus) {
      setUpdateResult(initialUpdateStatus);
      if (initialUpdateStatus.status === "downloaded") {
        setDownloaded({ verified: true, managedByElectronUpdater: initialUpdateStatus.managedByElectronUpdater });
      }
    }
  }, [initialUpdateStatus]);

  useEffect(() => {
    if (!open || !bridge) return;
    let active = true;
    setError("");
    setNotice("");
    Promise.all([bridge.getInfo(), bridge.getConfig()])
      .then(([nextInfo, nextConfig]) => {
        if (!active) return;
        setInfo(nextInfo);
        setMinimizeToTray(nextConfig.minimizeToTray !== false);
        setAdvMode(nextConfig.mode === "embedded" ? "embedded" : "remote");
        setAdvRemoteUrl(nextConfig.remoteUrl || "");
      })
      .catch((err) => {
        if (!active) return;
        setError(err instanceof Error ? err.message : "读取桌面设置失败");
      });

    const unsub = bridge.onUpdateStatus?.((status) => {
      if (!active) return;
      setUpdateResult(status);
      if (status.status === "downloading") {
        setDownloading(true);
      } else if (status.status === "downloaded") {
        setDownloading(false);
        setDownloaded({ verified: true, managedByElectronUpdater: status.managedByElectronUpdater });
        setInstallConfirmOpen(true);
      } else if (status.status === "offline-fallback" || status.status === "up-to-date") {
        setDownloading(false);
      }
    });

    return () => {
      active = false;
      unsub?.();
    };
  }, [open, bridge]);

  if (!open || !bridge) return null;

  async function handleToggleTray(nextVal: boolean) {
    if (!bridge) return;
    setMinimizeToTray(nextVal);
    setError("");
    try {
      await bridge.saveConfig({ minimizeToTray: nextVal });
      setNotice("偏好设置已保存");
    } catch (err) {
      setMinimizeToTray(!nextVal);
      setError(err instanceof Error ? err.message : "保存偏好设置失败");
    }
  }

  async function handleCheckUpdates() {
    if (!bridge) return;
    setCheckingUpdate(true);
    setError("");
    setNotice("");
    setDownloaded(null);
    setInstallConfirmOpen(false);
    try {
      const res = await bridge.checkForUpdates();
      setUpdateResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "检查更新失败，请稍后重试");
    } finally {
      setCheckingUpdate(false);
    }
  }

  async function handleDownloadUpdate() {
    if (!bridge || !updateResult) return;
    setDownloading(true);
    setError("");
    setNotice("");
    try {
      const res = await bridge.downloadUpdate(updateResult.artifact);
      setDownloaded({ ...res, verified: true });
      setInstallConfirmOpen(true);
    } catch (err) {
      setDownloaded(null);
      setInstallConfirmOpen(false);
      setError(err instanceof Error ? err.message : "下载更新失败，请稍后重试");
    } finally {
      setDownloading(false);
    }
  }

  async function handleInstallUpdate() {
    if (!bridge || !downloaded) return;
    setInstalling(true);
    setError("");
    try {
      if ((downloaded.managedByElectronUpdater || updateResult?.managedByElectronUpdater) && bridge.quitAndInstall) {
        const res = await bridge.quitAndInstall();
        setInstallConfirmOpen(false);
        setNotice(res.restarting ? "正在重启并安装更新…" : res.note || "已触发重启安装");
        return;
      }
      if (!downloaded.filePath) {
        throw new Error("缺少已下载的安装包路径");
      }
      const res = await bridge.installDownloadedUpdate(downloaded.filePath);
      setInstallConfirmOpen(false);
      setNotice(
        res.opened
          ? "已启动更新安装程序，请按向导完成升级"
          : "已在文件夹中定位更新安装包，请手动运行完成升级",
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "启动安装失败");
    } finally {
      setInstalling(false);
    }
  }

  async function handleSaveAdvanced(e: FormEvent) {
    e.preventDefault();
    if (!bridge) return;
    setError("");
    setNotice("");
    if (advMode === "remote") {
      const check = validateRemoteServerUrl(advRemoteUrl, false);
      if (!check.ok) {
        setError(check.error);
        return;
      }
    }
    setSavingAdv(true);
    try {
      const res = await bridge.saveConfig({
        mode: advMode,
        remoteUrl: advRemoteUrl.trim(),
      });
      setNotice(res.reloaded ? "高级连接设置已保存，正在切换…" : "高级连接设置已保存");
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存高级设置失败");
    } finally {
      setSavingAdv(false);
    }
  }

  const downloadPercent = Math.max(0, Math.min(100, Math.round(updateResult?.percent ?? 0)));

  return (
    <div className="ds-backdrop" role="dialog" aria-modal="true" aria-label="桌面设置">
      <div className="ds-modal">
        <div className="ds-header">
          <h2 className="ds-title">桌面设置</h2>
          <button type="button" className="ds-close" onClick={onClose} aria-label="关闭">
            ×
          </button>
        </div>

        <div className="ds-body">
          {error ? (
            <div className="ds-alert ds-alert-error" role="alert">
              {error}
            </div>
          ) : null}
          {notice ? <div className="ds-alert ds-alert-success">{notice}</div> : null}

          <section className="ds-group" aria-label="版本与更新">
            <h3 className="ds-group-title">版本与更新</h3>
            <div className="ds-group-card">
              <div className="ds-row">
                <div className="ds-row-main">
                  <div className="ds-row-label">{info?.appName || "华大智能体工作台"}</div>
                  <div className="ds-row-sub">当前版本 v{info?.version || "0.1.0"}</div>
                </div>
                <button
                  type="button"
                  className="ds-btn ds-btn-secondary"
                  disabled={checkingUpdate || downloading}
                  onClick={handleCheckUpdates}
                >
                  {checkingUpdate ? "正在检查…" : "检查更新"}
                </button>
              </div>

              {updateResult && updateResult.status !== "idle" ? (
                <div className="ds-update-panel">
                  {updateResult.status === "checking" ? (
                    <p className="ds-update-status-text">正在检查新版本…</p>
                  ) : null}

                  {(updateResult.status === "up-to-date" ||
                    updateResult.status === "offline-fallback" ||
                    updateResult.status === "unconfigured") ? (
                    <p className="ds-update-status-text">
                      {updateResult.status === "up-to-date"
                        ? `当前已是最新版本（v${updateResult.currentVersion}）`
                        : "暂未发现可用更新"}
                    </p>
                  ) : null}

                  {updateResult.status === "available" ? (
                    <div className="ds-update-available">
                      <div className="ds-update-available-head">
                        <span className="ds-update-badge">发现新版本 v{updateResult.latestVersion}</span>
                        {!downloaded ? (
                          <button
                            type="button"
                            className="ds-btn ds-btn-primary ds-btn-sm"
                            disabled={downloading}
                            onClick={handleDownloadUpdate}
                          >
                            {downloading ? "正在下载…" : "立即更新"}
                          </button>
                        ) : null}
                      </div>
                      {updateResult.notes ? (
                        <div className="ds-update-notes">{updateResult.notes}</div>
                      ) : null}
                    </div>
                  ) : null}

                  {updateResult.status === "downloading" ? (
                    <div className="ds-update-progress-box">
                      <div className="ds-update-progress-meta">
                        <span>正在下载新版本{updateResult.latestVersion ? ` v${updateResult.latestVersion}` : ""}</span>
                        <span>{downloadPercent}%</span>
                      </div>
                      <progress className="ds-progress" max={100} value={downloadPercent} />
                    </div>
                  ) : null}

                  {(downloaded || updateResult.status === "downloaded") ? (
                    <div className="ds-install-ready">
                      {installConfirmOpen ? (
                        <div className="ds-confirm-card">
                          <p className="ds-confirm-text">
                            新版本{updateResult.latestVersion ? ` v${updateResult.latestVersion}` : ""} 已下载完成，是否立即重启并安装？
                          </p>
                          <div className="ds-confirm-actions">
                            <button
                              type="button"
                              className="ds-btn ds-btn-secondary ds-btn-sm"
                              onClick={() => setInstallConfirmOpen(false)}
                            >
                              稍后
                            </button>
                            <button
                              type="button"
                              className="ds-btn ds-btn-primary ds-btn-sm"
                              disabled={installing}
                              onClick={handleInstallUpdate}
                            >
                              {installing ? "正在重启…" : "重启并安装"}
                            </button>
                          </div>
                        </div>
                      ) : (
                        <div className="ds-install-row">
                          <span className="ds-update-status-text">新版本已下载就绪</span>
                          <button
                            type="button"
                            className="ds-btn ds-btn-primary ds-btn-sm"
                            onClick={() => setInstallConfirmOpen(true)}
                          >
                            重启并安装
                          </button>
                        </div>
                      )}
                    </div>
                  ) : null}
                </div>
              ) : null}
            </div>
          </section>

          <section className="ds-group" aria-label="常规">
            <h3 className="ds-group-title">常规</h3>
            <div className="ds-group-card">
              <label className="ds-row ds-row-interactive" htmlFor="ds-minimize-tray">
                <div className="ds-row-main">
                  <div className="ds-row-label">关闭主窗口时最小化到系统托盘</div>
                  <div className="ds-row-sub">保持后台在线，随时从系统托盘重新打开</div>
                </div>
                <span className="ds-switch">
                  <input
                    id="ds-minimize-tray"
                    className="ds-switch-input"
                    type="checkbox"
                    checked={minimizeToTray}
                    onChange={(e) => handleToggleTray(e.target.checked)}
                  />
                  <span className="ds-switch-track" aria-hidden="true" />
                </span>
              </label>
            </div>
          </section>

          <details className="ds-adv-details">
            <summary className="ds-adv-summary">高级选项（仅技术调试）</summary>
            <form className="ds-adv-form" onSubmit={handleSaveAdvanced}>
              <div className="ds-field">
                <label className="ds-label" htmlFor="ds-adv-mode">
                  运行模式
                </label>
                <select
                  id="ds-adv-mode"
                  className="ds-input"
                  value={advMode}
                  onChange={(e) => setAdvMode(e.target.value === "embedded" ? "embedded" : "remote")}
                >
                  <option value="remote">连接集团服务端（默认）</option>
                  <option value="embedded">本地托管模式（调试）</option>
                </select>
              </div>
              {advMode === "remote" ? (
                <div className="ds-field">
                  <label className="ds-label" htmlFor="ds-adv-remote-url">
                    集团服务端地址
                  </label>
                  <input
                    id="ds-adv-remote-url"
                    className="ds-input"
                    type="text"
                    placeholder="https://harness.example.internal"
                    value={advRemoteUrl}
                    onChange={(e) => setAdvRemoteUrl(e.target.value)}
                  />
                </div>
              ) : null}
              <div className="ds-adv-actions">
                <button type="submit" className="ds-btn ds-btn-secondary ds-btn-sm" disabled={savingAdv}>
                  {savingAdv ? "正在应用…" : "应用高级设置"}
                </button>
              </div>
            </form>
          </details>
        </div>

        <div className="ds-footer">
          <button type="button" className="ds-btn ds-btn-primary" onClick={onClose}>
            完成
          </button>
        </div>
      </div>
    </div>
  );
}
