import { BotMemoryEvolutionPanel } from "./BotMemoryEvolutionPanel";
import { SharedKnowledgeView } from "./SharedKnowledgeView";
import { BotLibraryPanel } from "./BotLibraryPanel";
import { LibraryShareView } from "./LibraryShareView";
import {
  parseLibraryShare,
  readRememberedLibraryShare,
  rememberLibraryShare,
  shareLibraryPath,
  type LibraryShareTarget,
} from "./libraryHelpers";
import { BotReferencesPanel } from "./BotReferencesPanel";
import { ToolConfirmationCard, type ToolConfirmationBlock } from "./components/ToolConfirmationCard";
import { ToolApprovalSettings } from "./components/ToolApprovalSettings";
import { CredentialFormCard } from "./components/CredentialFormCard";
import { anchorCredentialForms } from "./credentialFormPlacement";
import { ToolConfirmationPopover } from "./components/ToolConfirmationPopover";
import {
  abortPendingConfirmations,
  abortPendingConfirmationsInMessages,
  applyAbortedConfirmationIdsToMessages,
  collectPendingConfirmationIds,
  collectPendingConfirmations,
} from "./toolConfirmation";
import { ChannelCenterView } from "./ChannelCenterView";
import { UserMemoryCenterView } from "./UserMemoryCenterView";
import { stripInjectedMemoryContext } from "./memory-text";
import { buildFileHint, isInternalWakeMessage, visibleUserMessage } from "./attachmentHint";
import { isCompressCommand, formatCompressFeedback, type CompressFeedback } from "./compressCommand";
import { VisualSchedulePicker } from "./VisualSchedulePicker";
import { buildCronFromVisual, defaultVisualSchedule, describeScheduleHuman, formatBeijingDateTime,
  parseCronToVisual, type VisualScheduleConfig } from "./scheduleCron";
import {
  buildCreateSchedulePayload,
  buildEditSchedulePayload,
  formatScheduleRunOutput,
  formatScheduleRunStatus,
  formatScheduleRunTime,
  readSchedulePrompt,
} from "./scheduleLoop";
import { ConnectorMarketplaceView } from "./ConnectorMarketplaceView";
import { BotPlazaPortalView } from "./BotPlazaPortalView";
import { EnterpriseRolesView } from "./EnterpriseRolesView";
import { TokenUsageView } from "./TokenUsageView";
import { ModelConfigView } from "./ModelConfigView";
import { QuotaAuditView } from "./QuotaAuditView";
import { DesktopReleaseView } from "./DesktopReleaseView";
import { ChatModelSwitcher } from "./ChatModelSwitcher";
import { canManageBots, canManageRoles, canReviewPortal } from "./enterpriseRoles";
import {
  DesktopFirstLaunchSetup,
  DesktopSettingsModal,
  DesktopUpdateBanner,
  getDesktopBridge,
  type DesktopInfo,
  type UpdateCheckResult,
} from "./DesktopSettingsModal";
import { BotConnectorsSection } from "./BotConnectorsSection";
import { BotImChannelsSection } from "./BotImChannelsSection";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, clearToken, getToken, listCredentialForms, type CredentialFormBlock, setToken } from "./api";
import bgiSsoLogo from "./assets/bgi-sso-logo.png";
import { claimSsoTicket, sharedSsoBoot } from "./ssoBoot";
import { startSerialPolling } from "./polling";
import {
  DELEGATION_STATUS_LABEL,
  DelegationPanel,
  delegationStatusClass,
  subscribeBotDelegations,
  type DelegationRecord,
} from "./DelegationPanel";
import { formatDelegationRole } from "./delegationRole";
import {
  deriveTurnPhaseLabel,
  filterChildDelegations,
  shouldShowOptimisticUserMessage,
  type OptimisticUserMessage,
} from "./chatTurnState";
import { InlineMarkdown } from "./InlineMarkdown";
import { ForkMcpAppHost, toolBlocks } from "./ForkMcpAppHost";
import { loadForkMcpAppCatalog } from "./forkMcpApps";
import { enrichMessagesWithMcpApps } from "./mcpAppEligibility";
import { downloadWorkspaceFile, findArtifactForFilename } from "./workspaceFileLink";
import {
  clipboardUploadFiles,
  uploadErrorMessage,
  uploadTooLarge,
} from "./composerPaste";
import { ToolStepsCard } from "./ToolStepsCard";
import {
  applyToolCallStart,
  applyToolResultEnd,
  markRunningStepsFailed,
  mergeToolSteps,
  toolStepsFromContent,
  toolStepsFromDelegationEvents,
  type ToolStep,
} from "./toolSteps";
import {
  lastUserStartedAt,
  liveTurnDurationMs,
  turnDurationLabel,
} from "./turnDuration";
import {
  mergeConsecutiveAssistantMessages,
  persistedCurrentTurnContent,
  suppressedHistoryBubbleIndexes,
  naturalizeAssistantText,
} from "./assistantBubbles";
import { groupFaces } from "./groupAvatar";
import { GroupAvatar, Sidebar, type View } from "./Sidebar";
import { createdBotAvailability, createdBotsFromContent } from "./createdBot";
import { BotAvatar } from "./BotFace";
import { BotAvatarPicker } from "./BotFacePicker";
import { encodeBotAvatar, resolveBotAvatar, type BotAvatarSpec } from "./botAvatarSpec";
import { useStickToBottom } from "./stickToBottom";


function fileNameOf(path?: string) {
  const value = String(path || "");
  const parts = value.split("/").filter(Boolean);
  return parts.length ? parts[parts.length - 1] : value;
}

function dirNameOf(path?: string) {
  const value = String(path || "");
  const idx = value.lastIndexOf("/");
  return idx > 0 ? value.slice(0, idx) : "";
}

function dedupeArtifacts(artifacts: any[] | null | undefined) {
  const items = Array.isArray(artifacts) ? artifacts : [];
  const best = new Map<string, any>();
  const order: string[] = [];
  for (const item of items) {
    const hash = String(item?.sha256 || "");
    const key = hash ? "sha:" + hash : "path:" + String(item?.path || item?.name || "");
    const prev = best.get(key);
    if (!prev) {
      best.set(key, item);
      order.push(key);
      continue;
    }
    const prevPath = String(prev.path || prev.name || "");
    const nextPath = String(item.path || item.name || "");
    if (nextPath.length < prevPath.length) best.set(key, item);
  }
  return order.map((key) => best.get(key));
}

function confirmationBlocks(content: unknown): ToolConfirmationBlock[] {
  if (!Array.isArray(content)) return [];
  return content.filter(
    (block): block is ToolConfirmationBlock =>
      Boolean(block && typeof block === "object" && (block as any).type === "tool_confirmation" && (block as any).toolUseId),
  );
}


function messageMentionsForm(msg: any, formId: string): boolean {
  if (!formId || !msg) return false;
  try {
    return JSON.stringify(msg.content ?? "").includes(formId);
  } catch {
    return false;
  }
}

function textOf(content: unknown): string {
  if (typeof content === "string") return content;
  if (Array.isArray(content)) {
    return content
      .map((block) => (typeof block === "string" ? block : block?.text || ""))
      .filter(Boolean)
      .join("\n");
  }
  return "";
}

function thinkingOf(content: unknown): string {
  if (!Array.isArray(content)) return "";
  return content
    .map((block) => (block && typeof block === "object" ? block.thinking || "" : ""))
    .filter(Boolean)
    .join("\n\n");
}

interface TurnErrorBlock {
  type: "error";
  category?: string;
  code?: string;
  message: string;
  retryable?: boolean;
}

function errorBlocksOf(content: unknown): TurnErrorBlock[] {
  if (!Array.isArray(content)) return [];
  return content
    .filter((block): block is TurnErrorBlock => Boolean(block && typeof block === "object" && (block as any).type === "error" && (block as any).message))
    .map((block) => ({
      type: "error",
      category: block.category,
      code: block.code,
      message: String(block.message),
      retryable: block.retryable !== false,
    }));
}

function errorCategoryLabel(category?: string): string {
  switch (category) {
    case "auth":
      return "模型鉴权异常";
    case "rate_limit":
      return "请求限流";
    case "timeout":
      return "响应超时";
    case "network":
      return "网络异常";
    case "mcp":
      return "连接器异常";
    default:
      return "回复失败";
  }
}

function BotBubble({
  content,
  liveThinking,
  liveText,
  liveToolSteps,
  hideToolSteps,
  running,
  phaseLabel,
  durationMs,
  onRetry,
  onOpenFile,
  busyFile,
  fileError,
}: {
  content?: unknown;
  liveThinking?: string;
  liveText?: string;
  liveToolSteps?: ToolStep[];
  hideToolSteps?: boolean;
  running?: boolean;
  phaseLabel?: string;
  durationMs?: number | null;
  onRetry?: () => void;
  onOpenFile?: (filename: string) => void;
  busyFile?: string;
  fileError?: string;
}) {
  const thinking = liveThinking ?? thinkingOf(content);
  const toolSteps = liveToolSteps ?? (hideToolSteps ? [] : toolStepsFromContent(content));
  const text = naturalizeAssistantText(liveText ?? textOf(content));
  const turnErrors = running ? [] : errorBlocksOf(content);
  const durationText = turnDurationLabel(durationMs, Boolean(running));
  const [open, setOpen] = useState(Boolean(running && thinking));
  const [userToggledThink, setUserToggledThink] = useState(false);

  useEffect(() => {
    if (userToggledThink) return;
    if (running && thinking) setOpen(true);
    else if (!running) setOpen(false);
  }, [running, thinking, userToggledThink]);

  const statusText = running ? (phaseLabel || "思考中…") : "思考过程";
  const canToggleThink = Boolean(thinking);

  return (
    <div className={`bubble bot${running ? " live" : ""}`}>
      {thinking || running || durationText ? (
        <div className={`think${open ? " open" : ""}`}>
          <div className="think-head">
            {thinking || running ? (
              <button
                type="button"
                className="think-toggle"
                disabled={!canToggleThink}
                onClick={() => {
                  if (!canToggleThink) return;
                  setUserToggledThink(true);
                  setOpen((value) => !value);
                }}
              >
                <span className="think-dot" />
                <span>{statusText}</span>
                {canToggleThink ? <span className="think-caret">{open ? "▾" : "▸"}</span> : null}
              </button>
            ) : null}
            {durationText ? <span className="turn-duration">{durationText}</span> : null}
          </div>
          {open && thinking ? (
            <div className="think-body">{thinking}</div>
          ) : null}
        </div>
      ) : null}
      {toolSteps.length ? <ToolStepsCard steps={toolSteps} /> : null}
      {text ? (
        <div className="bubble-text">
          <InlineMarkdown text={text} onOpenFile={onOpenFile} busyFile={busyFile} />
          {fileError ? <div className="file-open-error" role="alert">{fileError}</div> : null}
        </div>
      ) : null}
      {turnErrors.map((err, idx) => (
        <div key={`turn-err-${idx}`} className="turn-error-card" role="alert">
          <div className="turn-error-head">
            <span className="turn-error-badge">{errorCategoryLabel(err.category)}</span>
          </div>
          <div className="turn-error-msg">{err.message}</div>
          {err.retryable && onRetry ? (
            <div className="turn-error-actions">
              <button type="button" className="turn-error-retry" onClick={onRetry}>
                重试
              </button>
            </div>
          ) : null}
        </div>
      ))}
    </div>
  );
}

function Avatar({ name, url, large }: { name: string; url?: string; large?: boolean }) {
  return <BotAvatar name={name} url={url} large={large} />;
}

export default function App() {
  const [ready, setReady] = useState(false);
  const [user, setUser] = useState<any>(null);
  const [home, setHome] = useState<any>(null);
  const [view, setView] = useState<View>({ kind: "plaza" });
  const [error, setError] = useState("");
  const [libraryShare, setLibraryShare] = useState<LibraryShareTarget | null>(() =>
    typeof window === "undefined" ? null : parseLibraryShare(window.location.pathname, window.location.search),
  );
  const prevViewRef = useRef<View>(view);

  useEffect(() => {
    if (prevViewRef.current !== view) {
      prevViewRef.current = view;
      setError("");
    }
  }, [view]);
  const [needCredential, setNeedCredential] = useState(false);
  const [navOpen, setNavOpen] = useState(false);
  const [detailOpen, setDetailOpen] = useState(false);
  const desktopBridge = getDesktopBridge();
  const [desktopSettingsOpen, setDesktopSettingsOpen] = useState(false);
  const [desktopInfo, setDesktopInfo] = useState<DesktopInfo | null>(null);
  const [desktopUpdateStatus, setDesktopUpdateStatus] = useState<UpdateCheckResult | null>(null);
  const [updateBannerDismissed, setUpdateBannerDismissed] = useState(false);
  const [desktopImportSignal, setDesktopImportSignal] = useState<{
    seq: number;
    rawText: string;
    fileName?: string;
  } | null>(null);

  useEffect(() => {
    if (!desktopBridge) return;
    let active = true;
    desktopBridge
      .getInfo()
      .then((info) => {
        if (active) setDesktopInfo(info);
      })
      .catch(() => {});
    const offUpdate = desktopBridge.onUpdateStatus
      ? desktopBridge.onUpdateStatus((status) => {
          if (!active) return;
          setDesktopUpdateStatus(status);
          if (status.status === "available" || status.status === "downloaded") {
            setUpdateBannerDismissed(false);
          }
        })
      : undefined;
    const offNav = desktopBridge.onNavigate((payload) => {
      if (payload.action === "open-plaza") {
        setView({ kind: "plaza" });
        setNavOpen(false);
      } else if (payload.action === "open-desktop-settings") {
        setDesktopSettingsOpen(true);
      } else if (payload.action === "import-bot-package" && payload.rawText) {
        setView({ kind: "plaza" });
        setNavOpen(false);
        setDesktopImportSignal({
          seq: Date.now(),
          rawText: payload.rawText,
          fileName: payload.fileName,
        });
      }
    });
    return () => {
      active = false;
      offNav?.();
      offUpdate?.();
    };
  }, [desktopBridge]);

  async function refresh(openPrimary = false) {
    const data = await api.home();
    setHome(data);
    setUser(data.user);
    const creds = await api.credentials();
    setNeedCredential(!(creds.credentials || []).length);
    if (openPrimary && data.primary_bot_id) {
      setView({ kind: "bot", agentId: data.primary_bot_id });
    }
  }

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const ticket = params.get("sso_ticket") || "";
    const ssoError = params.get("sso_error") || "";
    if (ticket || ssoError) {
      window.history.replaceState(null, "", window.location.pathname);
    }
    const boot = async () => {
      if (ticket && claimSsoTicket(ticket)) {
        const user = await api.completeSso(ticket);
        setToken(user.token);
      }
      const fromUrl = parseLibraryShare(window.location.pathname, window.location.search);
      if (fromUrl) {
        rememberLibraryShare(fromUrl);
        setLibraryShare(fromUrl);
      } else if (ticket || ssoError) {
        const remembered = readRememberedLibraryShare();
        if (remembered) {
          setLibraryShare(remembered);
          const restored = shareLibraryPath(remembered.bot, remembered.path);
          window.history.replaceState(null, '', restored);
        }
      }
      if (!getToken()) {
        if (ssoError) setError(ssoError);
        return;
      }
      setError("");
      await refresh(true);
    };
    sharedSsoBoot(boot)
      .catch((err) => {
        if (getToken()) return;
        clearToken();
        setUser(null);
        setError(err instanceof Error ? err.message : "登录失败");
      })
      .finally(() => setReady(true));
  }, []);

  useEffect(() => {
    if (!user) return;
    return startSerialPolling(() => refresh().catch(() => undefined), 5000);
  }, [user]);

  if (desktopBridge && desktopInfo?.needsServerSetup) {
    return (
      <>
        {!updateBannerDismissed ? (
          <DesktopUpdateBanner
            status={desktopUpdateStatus}
            onOpenSettings={() => setDesktopSettingsOpen(true)}
            onDismiss={() => setUpdateBannerDismissed(true)}
          />
        ) : null}
        <DesktopFirstLaunchSetup
          info={desktopInfo}
          onOpenSettings={() => setDesktopSettingsOpen(true)}
          onConnected={() => {
            desktopBridge
              .getInfo()
              .then((nextInfo) => setDesktopInfo(nextInfo))
              .catch(() => {});
          }}
        />
        <DesktopSettingsModal
          open={desktopSettingsOpen}
          onClose={() => setDesktopSettingsOpen(false)}
          initialUpdateStatus={desktopUpdateStatus}
        />
      </>
    );
  }
  if (!ready) return <div className="login-wrap">加载中…</div>;
  if (!user) {
    if (libraryShare) rememberLibraryShare(libraryShare);
    return (
      <>
        {!updateBannerDismissed ? (
          <DesktopUpdateBanner
            status={desktopUpdateStatus}
            onOpenSettings={() => setDesktopSettingsOpen(true)}
            onDismiss={() => setUpdateBannerDismissed(true)}
          />
        ) : null}
        <Login
          initialError={error}
          onDesktopSettings={desktopBridge ? () => setDesktopSettingsOpen(true) : undefined}
          onDone={async () => {
            setNavOpen(false);
            setDetailOpen(false);
            await refresh(true);
          }}
        />
        {desktopBridge ? (
          <DesktopSettingsModal
            open={desktopSettingsOpen}
            onClose={() => setDesktopSettingsOpen(false)}
            initialUpdateStatus={desktopUpdateStatus}
          />
        ) : null}
      </>
    );
  }

  if (libraryShare) {
    return <LibraryShareView target={libraryShare} />;
  }

  const showDetailDrawer = view.kind === "bot" || view.kind === "group";

  return (
    <div className={`app${navOpen ? " nav-open" : ""}${detailOpen && showDetailDrawer ? " detail-open" : ""}${showDetailDrawer ? "" : " no-detail"}`}>
      <Sidebar
        home={home}
        view={view}
        onPlaza={() => {
          setView({ kind: "plaza" });
          setNavOpen(false);
        }}
        onConnectors={() => {
          setView({ kind: "connectors" });
          setNavOpen(false);
        }}
        onAdminRoles={() => {
          setView({ kind: "admin-roles" });
          setNavOpen(false);
        }}
        onUsage={() => {
          setView({ kind: "usage" });
          setNavOpen(false);
        }}
        onModelConfig={() => {
          setView({ kind: "model-config" });
          setNavOpen(false);
        }}
        onToolApproval={() => {
          setView({ kind: "tool-approval" });
          setNavOpen(false);
        }}
        onQuotaAudit={() => {
          setView({ kind: "quota-audit" });
          setNavOpen(false);
        }}
        onDesktopReleases={() => {
          setView({ kind: "desktop-releases" });
          setNavOpen(false);
        }}
        onUserMemory={() => {
          setView({ kind: "user-memory" });
          setNavOpen(false);
        }}
        onChannelCenter={() => {
          setView({ kind: "channel-center", initialTab: "channels" });
          setNavOpen(false);
        }}
        onSharedKb={() => {
          setView({ kind: "shared-kb" });
          setNavOpen(false);
        }}
        onOpen={(next) => {
          setView(next);
          setNavOpen(false);
        }}
        onRefresh={() => refresh()}
        onLogout={() => {
          clearToken();
          setUser(null);
          setNavOpen(false);
          setDetailOpen(false);
        }}
        onDesktopSettings={desktopBridge ? () => setDesktopSettingsOpen(true) : undefined}
      />
      <main className="chat">
        <div className={`mobile-bar${showDetailDrawer ? "" : " mobile-bar-no-detail"}`}>
          <button type="button" className="chip mobile-nav-btn" onClick={() => setNavOpen(true)}>会话</button>
          {showDetailDrawer ? (
            <button type="button" className="chip mobile-detail-btn" onClick={() => setDetailOpen(true)}>详情</button>
          ) : null}
        </div>
        {!updateBannerDismissed ? (
          <DesktopUpdateBanner
            status={desktopUpdateStatus}
            onOpenSettings={() => setDesktopSettingsOpen(true)}
            onDismiss={() => setUpdateBannerDismissed(true)}
          />
        ) : null}
        {error ? <div className="error error-padded">{error}</div> : null}
        {needCredential ? <CredentialSetup onSaved={() => refresh()} /> : null}
        {view.kind === "plaza" ? (
          <BotPlazaPortalView
            home={home}
            onOpenBot={(agentId) => setView({ kind: "bot", agentId })}
            onRefresh={() => refresh()}
            desktopImportSignal={desktopImportSignal}
          />
        ) : null}
        {view.kind === "connectors" ? (
          <ConnectorMarketplaceView
            isAdmin={canReviewPortal(home?.user)}
            canManageTemplates={canManageBots(home?.user)}
            canReview={canReviewPortal(home?.user)}
            onBack={() => setView({ kind: "plaza" })}
          />
        ) : null}
        {view.kind === "admin-roles" ? (
          canManageRoles(home?.user) ? (
            <EnterpriseRolesView
              currentUserId={home?.user?.id || ""}
              onBack={() => setView({ kind: "plaza" })}
              onRolesUpdated={() => refresh()}
            />
          ) : (
            <div className="er-page">
              <div className="er-banner er-banner--error" role="alert">
                <span>仅超级管理员可访问成员与角色管理。</span>
              </div>
            </div>
          )
        ) : null}
        {view.kind === "usage" ? (
          <TokenUsageView onBack={() => setView({ kind: "plaza" })} />
        ) : null}
        {view.kind === "model-config" ? (
          <ModelConfigView
            user={home?.user}
            bots={home?.bots || []}
            onBack={() => setView({ kind: "plaza" })}
          />
        ) : null}
        {view.kind === "tool-approval" ? (
          <ToolApprovalSettings
            onBack={() => setView({ kind: "plaza" })}
            onOpenAudit={canManageRoles(home?.user) ? () => setView({ kind: "quota-audit" }) : undefined}
          />
        ) : null}
        {view.kind === "quota-audit" ? (
          <QuotaAuditView
            user={home?.user}
            bots={home?.bots || []}
            onBack={() => setView({ kind: "plaza" })}
          />
        ) : null}
        {view.kind === "desktop-releases" ? (
          canManageRoles(home?.user) ? (
            <DesktopReleaseView onBack={() => setView({ kind: "plaza" })} />
          ) : (
            <div className="er-page">
              <div className="er-banner er-banner--error" role="alert">
                <span>仅超级管理员可访问客户端发版管理。</span>
              </div>
            </div>
          )
        ) : null}
        {view.kind === "user-memory" ? (
          <UserMemoryCenterView onBack={() => setView({ kind: "plaza" })} />
        ) : null}
        {view.kind === "channel-center" ? (
          <ChannelCenterView
            home={home}
            initialTab={view.initialTab || "channels"}
            onBack={() => setView({ kind: "plaza" })}
          />
        ) : null}
        {view.kind === "shared-kb" ? (
          <SharedKnowledgeView onBack={() => setView({ kind: "plaza" })} />
        ) : null}
        {view.kind === "bot" ? (
          <BotChat
            key={`${view.agentId}-${needCredential ? "need-cred" : "ready"}`}
            agentId={view.agentId}
            home={home}
            onError={setError}
            onRefresh={() => refresh()}
            onOpenBot={(targetId) => setView({ kind: "bot", agentId: targetId })}
            onOpenUserMemory={() => setView({ kind: "user-memory" })}
          />
        ) : null}
        {view.kind === "group" ? <GroupChat groupId={view.groupId} home={home} /> : null}
        {view.kind === "thread" ? <ThreadView threadId={view.threadId} home={home} /> : null}
      </main>
      {showDetailDrawer ? (
        <Detail
          view={view}
          home={home}
          onRefresh={() => refresh()}
          onOpen={(next) => {
            setView(next);
            setDetailOpen(false);
          }}
          onClose={() => setDetailOpen(false)}
        />
      ) : null}
      {navOpen || detailOpen ? (
        <button
          className="backdrop"
          onClick={() => {
            setNavOpen(false);
            setDetailOpen(false);
          }}
        />
      ) : null}
      {desktopBridge ? (
        <DesktopSettingsModal
          open={desktopSettingsOpen}
          onClose={() => setDesktopSettingsOpen(false)}
          initialUpdateStatus={desktopUpdateStatus}
          onOpenPlaza={() => {
            setDesktopSettingsOpen(false);
            setView({ kind: "plaza" });
            setNavOpen(false);
          }}
          onImportPackage={(pkg) => {
            setDesktopSettingsOpen(false);
            setView({ kind: "plaza" });
            setNavOpen(false);
            setDesktopImportSignal({ seq: Date.now(), ...pkg });
          }}
        />
      ) : null}
    </div>
  );
}

const CREDENTIAL_PRESETS: Record<string, { label: string; baseUrl: string; model: string }> = {
  moonshot_credential: { label: "Moonshot", baseUrl: "https://api.moonshot.cn/v1", model: "kimi-k3.1-pro" },
  dashscope_credential: { label: "DashScope", baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1", model: "qwen-plus" },
  openai_credential: { label: "OpenAI", baseUrl: "https://api.openai.com/v1", model: "gpt-4o-mini" },
  deepseek_credential: { label: "DeepSeek", baseUrl: "https://api.deepseek.com", model: "deepseek-chat" },
};

function CredentialSetup({ onSaved }: { onSaved: () => void }) {
  const [credType, setCredType] = useState("moonshot_credential");
  const [apiKey, setApiKey] = useState("");
  const [baseUrl, setBaseUrl] = useState(CREDENTIAL_PRESETS.moonshot_credential.baseUrl);
  const [error, setError] = useState("");
  return (
    <div className="cred-bar">
      <strong>先配置模型凭证，才能真正对话</strong>
      <div className="row-actions">
        <select
          value={credType}
          onChange={(e) => {
            const next = e.target.value;
            setCredType(next);
            setBaseUrl(CREDENTIAL_PRESETS[next].baseUrl);
          }}
        >
          {Object.entries(CREDENTIAL_PRESETS).map(([value, item]) => (
            <option key={value} value={value}>{item.label}</option>
          ))}
        </select>
        <input name="base_url" autoComplete="off" value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} placeholder="Base URL" />
        <input name="api_key" autoComplete="off" value={apiKey} onChange={(e) => setApiKey(e.target.value)} placeholder="API Key" type="password" />
        <button
          className="chip"
          onClick={async () => {
            if (!apiKey.trim()) {
              setError("请填写 API Key");
              return;
            }
            try {
              await api.createCredential({
                type: credType,
                api_key: apiKey.trim(),
                base_url: baseUrl,
              });
              onSaved();
            } catch (err) {
              setError(err instanceof Error ? err.message : "保存失败");
            }
          }}
        >
          保存凭证
        </button>
      </div>
      {error ? <div className="error">{error}</div> : null}
    </div>
  );
}


function formatLoginError(raw: unknown, registering: boolean): string {
  const text = raw instanceof Error ? raw.message : String(raw || "");
  const low = text.toLowerCase();
  if (!text.trim()) return registering ? "注册失败，请稍后重试" : "登录失败，请稍后重试";
  if (/resource not found in authorized scope|namespace.*not found|scope/i.test(low)) {
    return "账号尚未分配工作空间或工作空间未就绪，请联系管理员处理。";
  }
  if (/invalid credentials|wrong password|unauthorized|401/i.test(low)) {
    return "账号或密码错误，请核对后重试。";
  }
  if (/403|forbidden|disabled/i.test(low)) {
    return "当前账号无访问权限，请联系管理员开通。";
  }
  if (/already exists|duplicate|409/i.test(low)) {
    return "该用户名已被注册，请更换用户名或直接登录。";
  }
  if (/failed to fetch|network|econnrefused|502|503|504/i.test(low)) {
    return "无法连接服务器，请检查网络或稍后重试。";
  }
  if (/500|internal server error|sqlstate/i.test(low)) {
    return "服务暂时异常，请稍后重试。";
  }
  if (/[\u4e00-\u9fff]/.test(text)) return text;
  return registering ? "注册失败，请检查输入信息后重试。" : "登录失败，请检查账号密码后重试。";
}

function Login({ onDone, initialError = "", onDesktopSettings }: { onDone: () => Promise<void>; initialError?: string; onDesktopSettings?: () => void }) {
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("admin");
  const [displayName, setDisplayName] = useState("");
  const [registering, setRegistering] = useState(false);
  const [allowLocalRegister, setAllowLocalRegister] = useState(true);
  const [error, setError] = useState(() => (initialError ? formatLoginError(initialError, false) : ""));

  useEffect(() => {
    let active = true;
    api.authConfig().then((cfg) => {
      if (!active) return;
      const allowed = cfg?.allowLocalRegister !== false;
      setAllowLocalRegister(allowed);
      if (!allowed) setRegistering(false);
    }).catch(() => {});
    return () => { active = false; };
  }, []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      const user = registering
        ? await api.register(username, password, displayName || username)
        : await api.login(username, password);
      setToken(user.token);
      await onDone();
    } catch (err) {
      setError(formatLoginError(err, registering));
    }
  }

  return (
    <div className="login-wrap">
      <form className="login-card" onSubmit={submit}>
        <h1>Bot 广场</h1>
        <p>{registering ? "注册后会自动创建你的主 Bot。" : "登录后进入主 Bot、广场和工作群。"}</p>
        <input name="username" autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} placeholder="用户名" />
        {registering ? (
          <input name="display_name" autoComplete="name" value={displayName} onChange={(e) => setDisplayName(e.target.value)} placeholder="显示名" />
        ) : null}
        <input name="password" type="password" autoComplete={registering ? "new-password" : "current-password"} value={password} onChange={(e) => setPassword(e.target.value)} placeholder="密码" />
        {error ? <div className="error">{error}</div> : null}
        <button type="submit">{registering ? "注册并进入" : "登录"}</button>
        {!registering ? (
          <div className="sso-entry">
            <button
              type="button"
              className="sso-entry__btn"
              title="统一登录"
              aria-label="统一登录"
              onClick={() => {
                window.location.href = "/api/plaza/auth/sso/start";
              }}
            >
              <img src={bgiSsoLogo} alt="" className="sso-entry__logo" width={24} height={24} />
            </button>
          </div>
        ) : null}
        {allowLocalRegister ? (
          <button
            type="button"
            className="ghost login-toggle-btn"
            onClick={() => {
              setRegistering((value) => !value);
              setError("");
            }}
          >
            {registering ? "已有账号，去登录" : "没有账号，去注册"}
          </button>
        ) : null}
        {onDesktopSettings ? (
          <button
            type="button"
            className="desktop-login-entry"
            onClick={onDesktopSettings}
          >
            桌面设置与更新
          </button>
        ) : null}
      </form>
    </div>
  );
}

function Plaza({
  home,
  onOpenBot,
  onRefresh,
}: {
  home: any;
  onOpenBot: (agentId: string) => void;
  onRefresh: () => Promise<void>;
}) {
  const [items, setItems] = useState<any[]>([]);
  const [reviews, setReviews] = useState<any[]>([]);
  const [templates, setTemplates] = useState<any[]>([]);
  const [query, setQuery] = useState("");
  const [score, setScore] = useState(5);
  const [error, setError] = useState("");
  const canReview = (home?.user?.roles || []).some((role: string) => ["reviewer", "admin", "owner"].includes(role));

  async function load() {
    const data = await api.listings(query);
    setItems(data.items || []);
    setTemplates((await api.templates()).items || []);
    if (canReview) setReviews((await api.reviews()).items || []);
  }

  async function run(action: () => Promise<void>) {
    setError("");
    try {
      await action();
    } catch (err) {
      setError(err instanceof Error ? err.message : "操作失败");
    }
  }

  useEffect(() => {
    load().catch(() => undefined);
  }, []);

  return (
    <div className="plaza">
      <h2>Bot 广场</h2>
      <p className="muted">订阅后即可在左侧打开对话。也可以按模板创建自己的 Bot。</p>
      {error ? <div className="error u-mb-12">{error}</div> : null}
      <div className="row-actions u-mb-16">
        <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索已上架 Bot" />
        <button className="chip" onClick={() => run(load)}>搜索</button>
      </div>
      {(home?.user?.roles || []).some((role: string) => ["publisher", "admin", "owner"].includes(role)) ? (
        <div className="row-actions u-mb-16">
          {(home?.bots || []).map((bot: any) => (
            <button
              className="chip"
              key={`pub-${bot.agent_id}`}
              onClick={() => run(async () => {
                await api.createListing(bot.agent_id, bot.name, bot.summary || "");
                await load();
              })}
            >
              上架{bot.name}
            </button>
          ))}
        </div>
      ) : null}
      {canReview && reviews.length ? (
        <div className="block">
          <h3>待审核</h3>
          {reviews.map((item) => (
            <div key={item.id} className="card u-mb-8">
              <strong>{item.name}</strong>
              <div className="row-actions">
                <button className="chip" onClick={() => run(async () => { await api.review(item.id, "approve"); await load(); })}>通过</button>
                <button className="chip" onClick={() => run(async () => { await api.review(item.id, "reject"); await load(); })}>驳回</button>
              </div>
            </div>
          ))}
        </div>
      ) : null}
      <div className="cards">
        {items.map((item) => (
          <div className="card" key={item.id}>
            <Avatar name={item.name} url={item.avatar_url} />
            <h3>{item.name}</h3>
            <div className="muted">{item.summary || "暂无简介"}</div>
            <div className="muted">评分 {Number(item.rating_avg || 0).toFixed(1)} · 订阅 {item.subscribe_count}</div>
            <div className="row-actions">
              <button className="chip" onClick={() => run(async () => {
                if (item.subscribed) await api.unsubscribe(item.id);
                else await api.subscribe(item.id);
                await onRefresh();
                await load();
              })}>
                {item.subscribed ? "取消订阅" : "订阅"}
              </button>
              <button className="chip" onClick={() => onOpenBot(item.agent_id)}>打开</button>
              <select value={score} onChange={(e) => setScore(Number(e.target.value))}>
                {[5, 4, 3, 2, 1].map((value) => (
                  <option key={value} value={value}>{value} 分</option>
                ))}
              </select>
              <button className="chip" onClick={() => run(async () => { await api.rate(item.id, score); await load(); })}>评分</button>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

function handoffStatusMeta(item: any): { label: string; tone: string } {
  const st = String(item?.status || (item?.reply || item?.reply_content ? "replied" : "pending"));
  if (st === "replied") return { label: "已回复", tone: "done" };
  if (st === "running") return { label: "处理中", tone: "running" };
  if (st === "silent_unread") return { label: "已静默留存（待对方下次处理时读取）", tone: "silent" };
  if (st === "read") return { label: "对方已读取", tone: "done" };
  if (st === "failed") return { label: "失败", tone: "failed" };
  return { label: "待处理", tone: "pending" };
}


function renderGroupMarkdown(content: string) {
  return <InlineMarkdown text={String(content || "")} />;
}

function BotChat({
  agentId,
  home,
  onError,
  onRefresh,
  onOpenBot,
  onOpenUserMemory,
}: {
  agentId: string;
  home: any;
  onError: (value: string) => void;
  onRefresh: () => Promise<void>;
  onOpenBot?: (agentId: string) => void;
  onOpenUserMemory?: () => void;
}) {
  const [detail, setDetail] = useState<any>(null);
  const [messages, setMessages] = useState<any[]>([]);
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const [optimisticUserMsg, setOptimisticUserMsg] = useState<OptimisticUserMessage | null>(null);
  const [botDelegations, setBotDelegations] = useState<DelegationRecord[]>([]);
  const [historyReady, setHistoryReady] = useState(false);
  const [compressNotices, setCompressNotices] = useState<Array<CompressFeedback & { id: string }>>([]);
  const [quotaWarning, setQuotaWarning] = useState("");
  const [memoryNotices, setMemoryNotices] = useState<{
    facts: any[];
    pendingSuggestionsCount: number;
    autoMemoryMode: string;
  }>({ facts: [], pendingSuggestionsCount: 0, autoMemoryMode: "auto" });
  const [confirmNoticeDismissed, setConfirmNoticeDismissed] = useState(false);
  const [memoryUndoToast, setMemoryUndoToast] = useState("");

  async function refreshMemoryNotices(sessId: string) {
    try {
      const res = await api.getUserMemoryRecentNotices(sessId, agentId);
      setMemoryNotices({
        facts: Array.isArray(res?.facts) ? res.facts : [],
        pendingSuggestionsCount: Number(res?.pending_suggestions_count || 0),
        autoMemoryMode: String(res?.auto_memory_mode || "auto"),
      });
    } catch {
      // ignore silent notice error
    }
  }

  async function handleUndoChatMemory(factId: string) {
    try {
      await api.undoUserMemoryFact(factId);
      setMemoryNotices((prev) => ({
        ...prev,
        facts: prev.facts.filter((f) => f.id !== factId),
      }));
      setMemoryUndoToast("已撤销该条记忆");
      window.setTimeout(() => setMemoryUndoToast(""), 3000);
    } catch (err: any) {
      onError(err?.message || "撤销记忆失败");
    }
  }
  const [running, setRunning] = useState(false);
  const [turnStartedAt, setTurnStartedAt] = useState("");
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [interrupting, setInterrupting] = useState(false);
  const [liveThinking, setLiveThinking] = useState("");
  const [liveText, setLiveText] = useState("");
  const [liveToolSteps, setLiveToolSteps] = useState<ToolStep[]>([]);
  const [liveConfirmations, setLiveConfirmations] = useState<ToolConfirmationBlock[]>([]);
  const [credentialForms, setCredentialForms] = useState<CredentialFormBlock[]>([]);
  const [busyFile, setBusyFile] = useState("");
  const [fileError, setFileError] = useState("");
  const [fileErrorName, setFileErrorName] = useState("");
  useEffect(() => {
    let alive = true;
    const loadForms = () => {
      listCredentialForms(agentId)
        .then((res) => {
          if (alive && Array.isArray(res?.items)) setCredentialForms(res.items);
        })
        .catch(() => {});
    };
    loadForms();
    const timer = window.setInterval(loadForms, 3000);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, [agentId]);
  const [confirmPopoverCollapsed, setConfirmPopoverCollapsed] = useState(false);
  const [plusOpen, setPlusOpen] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [renameValue, setRenameValue] = useState("");
  const [uploads, setUploads] = useState<Array<{ name: string; path: string }>>([]);
  const [uploading, setUploading] = useState(false);
  const sessionRef = useRef("");
  const runtimeSessionRef = useRef("");
  const runningRef = useRef(false);
  const loadSeqRef = useRef(0);
  const lastEventSeqRef = useRef(0);
  const mountedRef = useRef(true);
  const abortedToolUseIdsRef = useRef<Set<string>>(new Set());
  const seenPendingConfirmIdsRef = useRef<Set<string>>(new Set());
  const fileRef = useRef<HTMLInputElement>(null);
  // 本轮开始前已存在的消息 id：发送时记录，避免发送后、本轮用户消息刷新进来之前误抑制上一轮助手气泡。
  const turnBaselineIdsRef = useRef<Set<string> | null>(null);
  const pendingConfirmations = collectPendingConfirmations(liveConfirmations, messages);
  const stick = useStickToBottom(
    agentId,
    [
      messages.length,
      messages[messages.length - 1]?.id || "",
      textOf(messages[messages.length - 1]?.content).length,
      liveThinking.length,
      liveText.length,
      liveToolSteps.length,
      liveToolSteps.map((step) => step.status).join(","),
      running ? "1" : "0",
      (detail?.handoffs || []).length,
      String((detail?.handoffs || []).at(-1)?.reply || "").length,
    ].join(":"),
  );

  async function saveRename(value = renameValue) {
    const name = value.trim();
    setRenaming(false);
    if (!name || name === detail?.name) return;
    try {
      await api.updateBot(agentId, { name });
      await load(true);
      await onRefresh();
    } catch (err) {
      onError(err instanceof Error ? err.message : "改名失败");
    }
  }

  function setBusy(value: boolean) {
    runningRef.current = value;
    setRunning(value);
  }

  async function load(full = true) {
    const reqId = ++loadSeqRef.current;
    let bot = detail;
    if (full || !sessionRef.current || runningRef.current) {
      bot = await api.bot(agentId);
      if (!mountedRef.current || reqId !== loadSeqRef.current) return [];
      setDetail(bot);
      sessionRef.current = bot.session_id || "";
      runtimeSessionRef.current = String(bot.runtime_session_id || "").trim();
    }
    if (sessionRef.current) {
      const data = await api.messages(sessionRef.current, agentId);
      if (!mountedRef.current || reqId !== loadSeqRef.current) return [];
      if (typeof data.last_seq === "number" && data.last_seq > lastEventSeqRef.current) {
        lastEventSeqRef.current = data.last_seq;
      }
      const runtimeId = String(bot?.runtime_session_id || runtimeSessionRef.current || "").trim();
      const catalog = runtimeId ? await loadForkMcpAppCatalog(runtimeId) : null;
      if (!mountedRef.current || reqId !== loadSeqRef.current) return [];
      const next = enrichMessagesWithMcpApps(
        mergeConsecutiveAssistantMessages(
          applyAbortedConfirmationIdsToMessages<any>(data.messages || [], abortedToolUseIdsRef.current),
        ),
        catalog,
      );
      setMessages(next);
      setHistoryReady(true);
      if (!shouldShowOptimisticUserMessage(optimisticUserMsg, next, turnBaselineIdsRef.current)) {
        setOptimisticUserMsg(null);
      }
      if (typeof data.is_running === "boolean") setBusy(data.is_running);
      const last = next[next.length - 1];
      if (last && last.role === "assistant" && !data.is_running) {
        await api.touchBotInbox(agentId).catch(() => undefined);
        await api.readInbox("bot", agentId).catch(() => undefined);
      }
      if (!data.is_running) {
        setTurnStartedAt("");
        void refreshMemoryNotices(sessionRef.current);
      }
      return next;
    }
    setHistoryReady(true);
    void refreshMemoryNotices("");
    return [];
  }

  useEffect(() => {
    if (!running) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [running]);

  useEffect(() => {
    mountedRef.current = true;
    loadSeqRef.current += 1;
    lastEventSeqRef.current = 0;
    sessionRef.current = "";
    abortedToolUseIdsRef.current.clear();
    seenPendingConfirmIdsRef.current.clear();
    setHistoryReady(false);
    setOptimisticUserMsg(null);
    setBotDelegations([]);
    setLiveThinking("");
    setLiveText("");
    setLiveToolSteps([]);
    setLiveConfirmations([]);
    setConfirmPopoverCollapsed(false);
    setBusy(false);
    runtimeSessionRef.current = "";
    turnBaselineIdsRef.current = null;
    setMemoryNotices({ facts: [], pendingSuggestionsCount: 0, autoMemoryMode: "auto" });
    setConfirmNoticeDismissed(false);
    void refreshMemoryNotices("");
    api.readInbox("bot", agentId).catch(() => undefined);
    const unsubDeleg = subscribeBotDelegations(agentId, setBotDelegations);
    load(true).catch((err) => onError(String(err)));
    const stopPoll = startSerialPolling(() => load(false).then(() => undefined, () => undefined), 4000);
    return () => {
      mountedRef.current = false;
      unsubDeleg();
      stopPoll();
    };
  }, [agentId]);

  const pendingConfirmKey = pendingConfirmations.map((item) => item.toolUseId).join(",");
  useEffect(() => {
    if (pendingConfirmations.length === 0) {
      setConfirmPopoverCollapsed(false);
      return;
    }
    let hasNew = false;
    for (const item of pendingConfirmations) {
      if (!seenPendingConfirmIdsRef.current.has(item.toolUseId)) {
        seenPendingConfirmIdsRef.current.add(item.toolUseId);
        hasNew = true;
      }
    }
    if (hasNew) {
      setConfirmPopoverCollapsed(false);
    }
  }, [pendingConfirmKey]);

  useEffect(() => {
    const sessionId = detail?.session_id;
    if (!sessionId || !historyReady) return;
    const controller = new AbortController();
    let stopped = false;

    async function listen() {
      while (!stopped) {
        try {
          for await (const event of api.streamEvents(sessionId, agentId, controller.signal, lastEventSeqRef.current)) {
            if (typeof event?._seq === "number" && event._seq > lastEventSeqRef.current) {
              lastEventSeqRef.current = event._seq;
            }
            const type = event?.type;
            if (type === "REPLY_START") {
              setBusy(true);
              setLiveThinking("");
              setLiveText("");
              setLiveToolSteps([]);
            } else if (type === "THINKING_BLOCK_DELTA") {
              setBusy(true);
              setLiveThinking((value) => value + (event.delta || ""));
            } else if (type === "TEXT_BLOCK_DELTA") {
              setBusy(true);
              setLiveText((value) => value + (event.delta || ""));
            } else if (type === "TOOL_CALL_START") {
              setBusy(true);
              setLiveToolSteps((prev) => applyToolCallStart(prev, event));
            } else if (type === "tool_confirmation_required") {
              setBusy(true);
              const toolUseId = String(event.toolUseId || event.tool_use_id || "");
              if (toolUseId) {
                setLiveConfirmations((prev) => {
                  const nextItem: ToolConfirmationBlock = {
                    type: "tool_confirmation",
                    toolUseId,
                    toolName: String(event.toolName || "工具"),
                    toolInput: event.toolInput ?? {},
                    status: "pending",
                  };
                  const idx = prev.findIndex((c) => c.toolUseId === toolUseId);
                  if (idx >= 0) {
                    const copy = [...prev];
                    copy[idx] = { ...copy[idx], ...nextItem, status: copy[idx].status };
                    return copy;
                  }
                  return [...prev, nextItem];
                });
              }
            } else if (type === "tool_confirmation_resolved") {
              const toolUseId = String(event.toolUseId || event.tool_use_id || "");
              const nextStatus: "approved" | "rejected" = event.allow ? "approved" : "rejected";
              const denyMsg = String(event.denyMessage || "");
              setLiveConfirmations((prev) =>
                prev.map((c) =>
                  !toolUseId || c.toolUseId === toolUseId
                    ? { ...c, status: nextStatus, denyMessage: denyMsg || c.denyMessage }
                    : c,
                ),
              );
            } else if (type === "TOOL_RESULT_END") {
              setLiveToolSteps((prev) => applyToolResultEnd(prev, event));
              if (event?.toolName === "create_bot" && event?.status === "done") {
                // 对话中成功创建新 Bot：立即刷新侧边栏，无需手动 F5，不打断当前聊天流。
                void onRefresh().catch(() => undefined);
              }
            } else if (type === "RUN_INTERRUPTED" || type === "turn_aborted") {
              setInterrupting(false);
              setLiveToolSteps((prev) => markRunningStepsFailed(prev));
              setLiveConfirmations((prev) => {
                for (const id of collectPendingConfirmationIds(prev, [])) {
                  abortedToolUseIdsRef.current.add(id);
                }
                return abortPendingConfirmations(prev);
              });
              setMessages((prev) => {
                for (const id of collectPendingConfirmationIds([], prev)) {
                  abortedToolUseIdsRef.current.add(id);
                }
                return abortPendingConfirmationsInMessages(prev);
              });
              // 先把历史中断结果（含「已停止生成」）加载进来，再清掉 live 内容并结束运行态，避免丢内容或残留第二个气泡。
              await load(false).catch(() => undefined);
              setLiveThinking("");
              setLiveText("");
              setLiveToolSteps([]);
              setLiveConfirmations([]);
              setBusy(false);
              turnBaselineIdsRef.current = null;
            } else if (type === "TURN_ERROR") {
              setInterrupting(false);
              setSending(false);
              await load(false).catch(() => undefined);
              setLiveThinking("");
              setLiveText("");
              setLiveToolSteps([]);
              setLiveConfirmations([]);
              setBusy(false);
              turnBaselineIdsRef.current = null;
            } else if (type === "REPLY_END") {
              setInterrupting(false);
              // 先把最终历史消息加载并替换进列表，再清空 live 内容并结束运行态，收尾瞬间不会同时出现两个「思考过程」。
              await load(false).catch(() => undefined);
              setLiveThinking("");
              setLiveText("");
              setLiveToolSteps([]);
              setLiveConfirmations([]);
              setBusy(false);
              turnBaselineIdsRef.current = null;
              await onRefresh().catch(() => undefined);
            }
          }
        } catch (err) {
          if (controller.signal.aborted || stopped) return;
        }
        await new Promise((resolve) => setTimeout(resolve, 800));
      }
    }

    listen().catch(() => undefined);
    return () => {
      stopped = true;
      controller.abort();
    };
  }, [agentId, detail?.session_id, historyReady]);

  function pushCompressNotice(feedback: CompressFeedback) {
    setCompressNotices((prev) => [...prev, { ...feedback, id: String(Date.now()) + "-" + String(prev.length) }]);
  }

  async function sendCompress() {
    if (!detail?.session_id) {
      onError("请先保存模型凭证，再发送消息。");
      return;
    }
    if (sending) return;
    setSending(true);
    try {
      const res = await api.compressSession(detail.session_id, agentId);
      pushCompressNotice(formatCompressFeedback(res));
      setText("");
      stick.stickNow();
    } catch {
      pushCompressNotice(formatCompressFeedback({ status: "error" }));
    } finally {
      setSending(false);
    }
  }

  async function retryLastTurn() {
    if (runningRef.current || sending || !detail?.session_id) return;
    let lastUserText = "";
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      const m = messages[i];
      if (m.role === "user" || m.name === "user") {
        lastUserText = stripInjectedMemoryContext(textOf(m.content)).trim();
        if (lastUserText) break;
      }
    }
    if (!lastUserText) return;
    setSending(true);
    turnBaselineIdsRef.current = new Set(messages.map((msg) => String(msg?.id ?? "")));
    setBusy(true);
    setTurnStartedAt(new Date().toISOString());
    setNowMs(Date.now());
    setLiveThinking("");
    setLiveText("");
    setLiveToolSteps([]);
    setLiveConfirmations([]);
    try {
      const chatRes = await api.chat(agentId, detail.session_id, lastUserText);
      if (chatRes?.quotaWarning) setQuotaWarning(chatRes.quotaWarning);
      stick.stickNow();
      await load(true);
      stick.stickNow();
    } catch (err) {
      setBusy(false);
      onError(err instanceof Error ? err.message : "重试失败，请稍后重试");
    } finally {
      setSending(false);
    }
  }

  async function attachFiles(files: File[]) {
    if (!files.length || uploading) return;
    setUploading(true);
    try {
      for (const file of files) {
        if (uploadTooLarge(file)) {
          throw new Error("文件太大，请选择 20MB 以内的文件");
        }
        const saved = await api.uploadBotFile(agentId, file);
        setUploads((value) => [...value, { name: saved.name, path: saved.path }]);
      }
      await load(true);
    } catch (err) {
      onError(uploadErrorMessage(err));
    } finally {
      setUploading(false);
    }
  }

  async function send() {
    if (isCompressCommand(text, uploads.length > 0)) {
      await sendCompress();
      return;
    }
    if ((!text.trim() && !uploads.length) || runningRef.current || uploading) return;
    if (!detail?.session_id) {
      onError("请先保存模型凭证，再发送消息。");
      return;
    }
    const draftText = text.trim();
    const draftUploads = [...uploads];
    setSending(true);
    turnBaselineIdsRef.current = new Set(messages.map((msg) => String(msg?.id ?? "")));
    setOptimisticUserMsg({
      id: "opt-" + Date.now(),
      text: draftText,
      files: draftUploads.map((item) => item.name),
      created_at: new Date().toISOString(),
    });
    setText("");
    setUploads([]);
    setBusy(true);
    setTurnStartedAt(new Date().toISOString());
    setNowMs(Date.now());
    setLiveThinking("");
    setLiveText("");
    setLiveToolSteps([]);
    setLiveConfirmations([]);
    stick.stickNow();
    try {
      const fileHint = buildFileHint(draftUploads.map((item) => item.path));
      const chatRes = await api.chat(agentId, detail.session_id, `${draftText}${fileHint}`.trim());
      if (chatRes?.quotaWarning) {
        setQuotaWarning(chatRes.quotaWarning);
      }
      if ((chatRes as any)?.command === "compress") {
        // 适配层双保险拦截：返回压缩结果而非 LLM 回复，展示本地提示并结束等待。
        pushCompressNotice(formatCompressFeedback(chatRes));
        setOptimisticUserMsg(null);
        setBusy(false);
        return;
      }
      stick.stickNow();
      await load(true);
      stick.stickNow();
    } catch (err) {
      setOptimisticUserMsg(null);
      setText(draftText);
      setUploads(draftUploads);
      setBusy(false);
      onError(err instanceof Error ? err.message : "发送失败");
    } finally {
      setSending(false);
    }
  }

  async function openWorkspaceFile(filename: string) {
    if (busyFile) return;
    setFileError("");
    setFileErrorName("");
    setBusyFile(filename);
    try {
      let artifacts = detail?.artifacts || [];
      let hit = findArtifactForFilename(artifacts, filename);
      if (!hit) {
        const latest = await api.bot(agentId).catch(() => null);
        if (latest) {
          setDetail(latest);
          artifacts = latest.artifacts || [];
          hit = findArtifactForFilename(artifacts, filename);
        }
      }
      if (!hit?.path) {
        setFileErrorName(filename);
        setFileError("这个文件已经不在工作区里");
        return;
      }
      await downloadWorkspaceFile(agentId, hit.path, filename, getToken());
    } catch (err) {
      const missing = err instanceof Error && (err as Error & { code?: string }).code === "missing";
      setFileErrorName(filename);
      setFileError(missing ? "这个文件已经不在工作区里" : "文件下载失败，请稍后重试");
    } finally {
      setBusyFile("");
    }
  }

  async function handleToolDecision(toolUseId: string, allow: boolean, denyMessage?: string) {
    if (!detail?.session_id) throw new Error("会话尚未就绪");
    await api.confirmTool(agentId, detail.session_id, {
      tool_use_id: toolUseId,
      allow,
      ...(denyMessage ? { denyMessage } : {}),
    });
    const nextStatus: "approved" | "rejected" = allow ? "approved" : "rejected";
    setLiveConfirmations((prev) =>
      prev.map((c) =>
        c.toolUseId === toolUseId
          ? { ...c, status: nextStatus, denyMessage: allow ? "" : denyMessage || "用户终止了该工具调用" }
          : c,
      ),
    );
    setMessages((prev) =>
      prev.map((msg) => ({
        ...msg,
        content: Array.isArray(msg.content)
          ? msg.content.map((block: any) =>
              block?.type === "tool_confirmation" && block.toolUseId === toolUseId
                ? { ...block, status: nextStatus, denyMessage: allow ? "" : denyMessage || "用户终止了该工具调用" }
                : block,
            )
          : msg.content,
      })),
    );
  }

  async function stop() {
    if (!detail?.session_id || interrupting) return;
    setInterrupting(true);
    try {
      await api.interrupt(detail.session_id, agentId);
      const pendingIds = collectPendingConfirmationIds(liveConfirmations, messages);
      for (const id of pendingIds) abortedToolUseIdsRef.current.add(id);
      setLiveConfirmations((prev) => abortPendingConfirmations(prev));
      setMessages((prev) => abortPendingConfirmationsInMessages(prev));
      // 先加载历史中断结果，再清 live 内容并结束运行态。
      await load(false).catch(() => undefined);
      setLiveThinking("");
      setLiveText("");
      setLiveToolSteps([]);
      setLiveConfirmations([]);
      setBusy(false);
      setInterrupting(false);
      turnBaselineIdsRef.current = null;
    } catch (err) {
      setInterrupting(false);
      onError(err instanceof Error ? err.message : "打断失败");
    }
  }

  // 本轮仍在进行（运行中，或 live 气泡仍在显示本轮内容）时，本轮已落库 assistant 的重复气泡下标。
  const currentTurnSuppressed = suppressedHistoryBubbleIndexes(messages, {
    active: Boolean(running || liveThinking || liveText || liveToolSteps.length),
    baselineIds: turnBaselineIdsRef.current,
  });
  const persistedTurn = persistedCurrentTurnContent(messages, currentTurnSuppressed);
  // live 内容为空（例如运行中刷新页面、流从最新事件开始）时，用本轮已落库内容兜底，避免思考/工具步骤丢失。
  const liveThinkingShown = liveThinking || (currentTurnSuppressed.size ? persistedTurn.thinking : "");
  const liveTextShown = liveText || (currentTurnSuppressed.size ? persistedTurn.text : "");
  const persistedTurnSteps = currentTurnSuppressed.size
    ? toolStepsFromContent(persistedTurn.tools.map((tool) => ({ ...tool, type: "tool" })))
    : [];
  const liveToolStepsShown = mergeToolSteps(persistedTurnSteps, liveToolSteps);
  const liveStartedAt = turnStartedAt || lastUserStartedAt(messages);
  const liveDurationMs = running || liveThinking || liveText || liveToolStepsShown.length
    ? liveTurnDurationMs(liveStartedAt, nowMs)
    : null;
  const showOptimisticUser = shouldShowOptimisticUserMessage(optimisticUserMsg, messages, turnBaselineIdsRef.current);
  const livePhaseLabel = deriveTurnPhaseLabel({
    sending,
    running,
    hasPendingConfirmation: pendingConfirmations.length > 0,
    hasRunningTool: liveToolStepsShown.some((step) => step.status === "running"),
    hasText: Boolean(liveTextShown),
    hasThinking: Boolean(liveThinkingShown),
  });
  const childDelegations = filterChildDelegations(botDelegations, agentId);
  return (
    <>
      <div className="chat-top bot-chat-top">
        <div className="bot-chat-identity">
          <Avatar name={detail?.name || "Bot"} url={detail?.profile?.avatar_url} />
          {renaming ? (
            <input
              className="bot-rename header"
              autoFocus
              value={renameValue}
              onChange={(e) => setRenameValue(e.target.value)}
              onBlur={(e) => saveRename(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") saveRename((e.target as HTMLInputElement).value);
                if (e.key === "Escape") setRenaming(false);
              }}
            />
          ) : (
            <h1
              className="chat-top-title"
              title="双击修改名称"
              onDoubleClick={() => {
                setRenameValue(detail?.name || "");
                setRenaming(true);
              }}
            >
              {detail?.name || "Bot"}
            </h1>
          )}
        </div>
      </div>
      <DelegationPanel agentId={agentId} />
      {!detail?.session_id ? <div className="error u-px-28">还没有可用会话，请先保存模型凭证。</div> : null}
      <div className="messages" ref={stick.ref} onScroll={stick.onScroll}>
        <div className="messages-inner" ref={stick.innerRef}>
        {messages.length ? (() => {
        // 本轮仍在进行（运行中，或 live 气泡仍在显示本轮内容）时，抑制本轮已落库 assistant 的重复气泡本身；
        // 该消息下的确认卡与 MCP App 仍照常渲染。
        const suppressedBubbles = currentTurnSuppressed;
        const credentialPlacement = anchorCredentialForms(messages, credentialForms);
        return messages.map((msg, index) => {
          if (msg.credentialBoundary) return null;
          const mine = msg.role === "user" || msg.name === "user";
          const rawUserText = mine ? textOf(msg.content) : "";
          const visibleUser = mine ? visibleUserMessage(rawUserText) : null;
          if (
            mine &&
            (isInternalWakeMessage(rawUserText) ||
              (!visibleUser?.text.trim() && !(visibleUser?.files.length || 0)))
          ) {
            return null;
          }
          const suppressBubble = !mine && suppressedBubbles.has(index);
          const confirmations = mine ? [] : confirmationBlocks(msg.content);
          const mcpTools = mine ? [] : toolBlocks(msg.content);
          if (suppressBubble && confirmations.length === 0 && mcpTools.length === 0) return null;
          return (
            <div className={`row${mine ? " me" : ""}${suppressBubble ? " bubble-suppressed" : ""}`} key={msg.id || index}>
              {!mine ? <Avatar name={detail?.name || "B"} url={detail?.profile?.avatar_url} /> : null}
              {mine ? (
                <div className="bubble me">
                  {visibleUser?.text ? <InlineMarkdown text={visibleUser.text} /> : null}
                  {visibleUser?.files.length ? (
                    <div className="bubble-files">附件：{visibleUser.files.join("、")}</div>
                  ) : null}
                </div>
              ) : (
                <div className="bot-stack">
                  {suppressBubble ? null : (
                    <BotBubble
                      content={msg.content}
                      hideToolSteps={running && liveToolSteps.length > 0 && index === messages.length - 1}
                      durationMs={typeof msg.durationMs === "number" ? msg.durationMs : null}
                      onRetry={index === messages.length - 1 ? () => void retryLastTurn() : undefined}
                      onOpenFile={(filename) => void openWorkspaceFile(filename)}
                      busyFile={busyFile}
                      fileError={fileErrorName && textOf(msg.content).includes(fileErrorName) ? fileError : ""}
                    />
                  )}
                  {confirmations.map((conf) => (
                    <ToolConfirmationCard
                      key={`${msg.id || index}-conf-${conf.toolUseId}`}
                      item={conf}
                      onDecide={handleToolDecision}
                      dockManaged
                      onFocusDock={() => setConfirmPopoverCollapsed(false)}
                    />
                  ))}
                  {(credentialPlacement.anchored.get(index) || []).map((cf) => (
                    <CredentialFormCard
                      key={`anchored-${cf.formId}`}
                      item={cf}
                      onUpdated={(upd) =>
                        setCredentialForms((prev) => prev.map((x) => (x.formId === upd.formId ? upd : x)))
                      }
                    />
                  ))}
                  {mcpTools.map((tool, toolIndex) => (
                    <ForkMcpAppHost
                      key={`${msg.id || index}-${tool.toolName}-${toolIndex}`}
                      sessionId={detail?.runtime_session_id || detail?.session_id}
                      toolName={tool.toolName}
                      toolInput={tool.toolInput}
                      toolOutput={tool.toolOutput}
                      _meta={tool._meta}
                    />
                  ))}
                  {!suppressBubble
                    ? createdBotsFromContent(msg.content).map((created) => {
                        const state = createdBotAvailability(created, home?.bots);
                        const label = state.name || created.name || "新 Bot";
                        return (
                          <div className="created-bot-card" key={`${msg.id || index}-created-${created.id}`} data-testid="created-bot-card">
                            <div className="created-bot-card-copy">
                              <strong>{label}</strong>
                              <span>{state.available ? "已创建，可立即开始对话" : "该 Bot 已删除，无法打开"}</span>
                            </div>
                            {state.available ? (
                              <button
                                type="button"
                                className="created-bot-open"
                                onClick={() => onOpenBot && onOpenBot(created.id)}
                              >
                                打开新 Bot
                              </button>
                            ) : (
                              <button type="button" className="created-bot-open" disabled>
                                打开新 Bot
                              </button>
                            )}
                          </div>
                        );
                      })
                    : null}
                </div>
              )}
            </div>
          );
        });
        })() : childDelegations.length > 0 ? (
          <div className="child-delegation-feed" data-testid="child-delegation-feed">
            <div className="child-delegation-feed-head">
              <strong>委派执行记录</strong>
              <span className="child-delegation-feed-sub">以下为该 Bot 承接的后台委派任务（只读），如需直接对话请在下方输入消息</span>
            </div>
            {childDelegations.map(({ delegation, steps }) => (
              <div className="child-delegation-card" key={delegation.id}>
                <div className="process-item-head">
                  <strong>{delegation.title || `第 ${delegation.roundNo} 轮协作`}</strong>
                  <span className={delegationStatusClass(delegation.status)}>
                    {DELEGATION_STATUS_LABEL[delegation.status] || delegation.status}
                  </span>
                  <span className="process-time">第 {delegation.roundNo}/{delegation.maxRounds} 轮</span>
                </div>
                {steps.map((step) => {
                  const stepTools = toolStepsFromDelegationEvents(step.toolEvents);
                  return (
                    <div className="child-delegation-step" key={step.id}>
                      <div className="process-item-head">
                        <span className={delegationStatusClass(step.status)}>
                          {DELEGATION_STATUS_LABEL[step.status] || step.status}
                        </span>
                        <span className="process-time">{formatDelegationRole(step.role)}</span>
                        {typeof step.durationMs === "number" && step.durationMs > 0 ? (
                          <span className="process-time">{(step.durationMs / 1000).toFixed(1)} 秒</span>
                        ) : null}
                      </div>
                      {step.taskText ? <div className="process-task">委派任务：{step.taskText}</div> : null}
                      {stepTools.length ? (
                        <div className="delegation-step-tools">
                          <ToolStepsCard steps={stepTools} />
                        </div>
                      ) : null}
                      {step.outputSummary ? (
                        <div className="process-content"><InlineMarkdown text={step.outputSummary} /></div>
                      ) : null}
                      {step.errorMessage ? (
                        <div className="deleg-error-note">失败原因：{step.errorMessage}</div>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            ))}
          </div>
        ) : showOptimisticUser ? null : (
          <div className="empty-starter-wrap">
            <div className="empty-starter-title">给 {detail?.name || "Bot"} 发一条消息开始对话</div>
            <div className="empty-starter-sub">点击下方常用场景快速开始，或直接在底部输入框提问</div>
            <div className="empty-starter-grid">
              {[
                { title: "一句话创建新 Bot", desc: "按你的岗位需求快速建一个个人私有助手", prompt: "帮我创建一个名为「周报整理助手」的私有 Bot，专门帮我汇总每周研发进展与待办事项。" },
                { title: "查询华大知识库", desc: "检索院内制度、技术方案与项目文档", prompt: "帮我查一下华大知识库中关于智能体项目的最新规范文档。" },
                { title: "安排每日工作简报", desc: "设定定时任务自动汇总并推送群简报", prompt: "帮我规划一份每天早上 9 点的工作简报模板，包含今日重点、阻塞项和跟进人。" },
                { title: "梳理今日工作重点", desc: "快速拆解任务优先级与行动清单", prompt: "请帮我把今天要处理的需求按紧急重要程度排个序，并给出时间安排建议。" },
              ].map((card) => (
                <button
                  key={card.title}
                  type="button"
                  className="empty-starter-card"
                  onClick={() => setText(card.prompt)}
                >
                  <strong className="empty-starter-card-title">{card.title}</strong>
                  <span className="empty-starter-card-desc">{card.desc}</span>
                </button>
              ))}
            </div>
          </div>
        )}
        {!running && (memoryNotices.facts.length > 0 || memoryUndoToast || (memoryNotices.autoMemoryMode === "confirm" && memoryNotices.pendingSuggestionsCount > 0 && !confirmNoticeDismissed)) ? (
          <div className="um-chat-notices" data-testid="um-chat-notices">
            {memoryNotices.facts.map((fact: any) => {
              const summary = String(fact?.fact || "").length > 34 ? `${String(fact.fact).slice(0, 34)}…` : String(fact?.fact || "");
              const prefix = fact?.last_action === "updated" ? "已更新记忆：" : "已记住：";
              return (
                <div key={fact.id} className="um-chat-pill" data-testid={`um-chat-pill-${fact.id}`}>
                  <span className="um-chat-pill-text">{prefix}{summary}</span>
                  <span className="um-chat-pill-dot">·</span>
                  <button
                    type="button"
                    className="um-chat-pill-link"
                    data-testid={`um-chat-view-${fact.id}`}
                    onClick={() => onOpenUserMemory && onOpenUserMemory()}
                  >
                    查看
                  </button>
                  <span className="um-chat-pill-dot">·</span>
                  <button
                    type="button"
                    className="um-chat-pill-undo"
                    data-testid={`um-chat-undo-${fact.id}`}
                    onClick={() => void handleUndoChatMemory(fact.id)}
                  >
                    撤销
                  </button>
                </div>
              );
            })}
            {memoryNotices.autoMemoryMode === "confirm" && memoryNotices.pendingSuggestionsCount > 0 && !confirmNoticeDismissed ? (
              <div className="um-chat-pill" data-testid="um-chat-confirm-pill">
                <span className="um-chat-pill-text">发现 {memoryNotices.pendingSuggestionsCount} 条待确认记忆</span>
                <span className="um-chat-pill-dot">·</span>
                <button
                  type="button"
                  className="um-chat-pill-link"
                  onClick={() => onOpenUserMemory && onOpenUserMemory()}
                >
                  去确认
                </button>
                <span className="um-chat-pill-dot">·</span>
                <button
                  type="button"
                  className="um-chat-pill-undo"
                  onClick={() => setConfirmNoticeDismissed(true)}
                >
                  忽略
                </button>
              </div>
            ) : null}
            {memoryUndoToast ? (
              <div className="um-chat-pill" data-testid="um-chat-undo-toast">
                <span className="um-chat-pill-text">{memoryUndoToast}</span>
              </div>
            ) : null}
          </div>
        ) : null}
        {(detail?.handoffs || [])
          .filter((item: any) => item.from_bot_id === agentId || item.to_bot_id === agentId)
          .map((item: any) => {
            const outgoing = item.from_bot_id === agentId;
            const otherId = outgoing ? item.to_bot_id : item.from_bot_id;
            const other = home?.bots?.find((bot: any) => bot.agent_id === otherId);
            const meta = handoffStatusMeta(item);
            const replyText = item.reply_content || item.reply || "";
            const summaryText = item.summary || item.task || "";
            return (
              <button
                type="button"
                className="handoff handoff-card"
                key={item.id || item.ask_id}
                onClick={() => onOpenBot && otherId && onOpenBot(otherId)}
              >
                <div className="handoff-head">
                  <div className="handoff-title">
                    {outgoing ? "已发消息给" : "收到来自"}
                    <Avatar name={other?.name || otherId} url={other?.avatar_url} />
                    <strong>{other?.name || otherId}</strong>
                  </div>
                  <span className={`handoff-badge tone-${meta.tone}`}>{meta.label}</span>
                </div>
                <div className="handoff-summary">{summaryText}</div>
                {replyText ? (
                  <div className="handoff-reply">{outgoing ? "对方回复：" : "已回复："}{replyText}</div>
                ) : null}
              </button>
            );
          })}
        {showOptimisticUser && optimisticUserMsg ? (
          <div className="row me" key={optimisticUserMsg.id} data-testid="optimistic-user-row">
            <div className="bubble me">
              {optimisticUserMsg.text ? <InlineMarkdown text={optimisticUserMsg.text} /> : null}
              {optimisticUserMsg.files.length ? (
                <div className="bubble-files">附件：{optimisticUserMsg.files.join("、")}</div>
              ) : null}
            </div>
          </div>
        ) : null}
        {running || liveThinking || liveText || liveToolStepsShown.length || liveConfirmations.length ? (() => {
          const persistedIds = new Set(
            messages.flatMap((m) => confirmationBlocks(m.content).map((c) => c.toolUseId)),
          );
          const visibleLiveConfs = liveConfirmations.filter((c) => !persistedIds.has(c.toolUseId));
          return (
            <div className="row">
              <Avatar name={detail?.name || "B"} url={detail?.profile?.avatar_url} />
              <div className="bot-stack">
                {running || liveThinking || liveText || liveThinkingShown || liveTextShown ? (
                  <BotBubble
                    liveThinking={liveThinkingShown}
                    liveText={liveTextShown}
                    liveToolSteps={liveToolStepsShown}
                    running={running}
                    phaseLabel={livePhaseLabel}
                    durationMs={liveDurationMs}
                    onOpenFile={(filename) => void openWorkspaceFile(filename)}
                    busyFile={busyFile}
                    fileError={fileError}
                  />
                ) : null}
                {visibleLiveConfs.map((conf) => (
                  <ToolConfirmationCard
                    key={`live-conf-${conf.toolUseId}`}
                    item={conf}
                    onDecide={handleToolDecision}
                    dockManaged
                    onFocusDock={() => setConfirmPopoverCollapsed(false)}
                  />
                ))}
              </div>
            </div>
          );
        })() : null}
        {anchorCredentialForms(messages, credentialForms).unanchored.length ? (
          <div className="row">
            <Avatar name={detail?.name || "B"} url={detail?.profile?.avatar_url} />
            <div className="bot-stack">
              {anchorCredentialForms(messages, credentialForms).unanchored.map((cf) => (
                <CredentialFormCard
                  key={cf.formId}
                  item={cf}
                  onUpdated={(upd) =>
                    setCredentialForms((prev) => prev.map((x) => (x.formId === upd.formId ? upd : x)))
                  }
                />
              ))}
            </div>
          </div>
        ) : null}
        {compressNotices.length ? (
          <div className="compress-notice-list" aria-live="polite">
            {compressNotices.map((notice) => (
              <div className={"compress-notice-card tone-" + notice.tone} role="status" key={notice.id}>
                <span className="compress-notice-icon" aria-hidden="true">{notice.tone === "success" ? "✓" : notice.tone === "error" ? "!" : "i"}</span>
                <div className="compress-notice-text">
                  <div className="compress-notice-title">{notice.title}</div>
                  <div className="compress-notice-detail">{notice.detail}</div>
                </div>
                <button
                  type="button"
                  className="compress-notice-close"
                  aria-label="关闭提示"
                  onClick={() => setCompressNotices((prev) => prev.filter((item) => item.id !== notice.id))}
                >
                  ×
                </button>
              </div>
            ))}
          </div>
        ) : null}
        </div>
      </div>
      <ToolConfirmationPopover
        items={pendingConfirmations}
        collapsed={confirmPopoverCollapsed}
        onCollapsedChange={setConfirmPopoverCollapsed}
        onDecide={handleToolDecision}
      />
      {quotaWarning ? (
        <div className="qa-chat-warning" role="status">
          <span>{quotaWarning}</span>
          <button type="button" className="qa-chat-warning-close" onClick={() => setQuotaWarning("")}>
            关闭
          </button>
        </div>
      ) : null}
      <div
        className="composer-dock"
        onPaste={(event) => {
          const files = clipboardUploadFiles(event.clipboardData);
          if (!files.length) return;
          event.preventDefault();
          void attachFiles(files);
        }}
      >
        {uploads.length || uploading ? (
          <div className="upload-chips" aria-live="polite">
            {uploads.map((item) => (
              <span key={item.path} className="chip" title={item.name}>{item.name}</span>
            ))}
            {uploading ? <span className="chip">正在上传…</span> : null}
          </div>
        ) : null}
      <div className="composer">
        <div className="plus-wrap">
          <button type="button" className="icon-btn" onClick={() => setPlusOpen((value) => !value)} title="更多" aria-label="更多操作">＋</button>
          {plusOpen ? (
            <div className="plus-menu">
              <button onClick={() => { fileRef.current?.click(); setPlusOpen(false); }}>添加附件</button>
              <button onClick={() => { setText((value) => value || "请根据我接下来指出的内容继续。"); setPlusOpen(false); }}>Point and Chat</button>
              <button onClick={() => { setText("请帮我完成这项任务："); setPlusOpen(false); }}>教它做一项任务</button>
            </div>
          ) : null}
          <input
            ref={fileRef}
            type="file"
            hidden
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = "";
              if (!file) return;
              void attachFiles([file]);
            }}
          />
        </div>
        <input
          value={text}
          placeholder={`给 ${detail?.name || "Bot"} 发消息`}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            if (isCompressCommand(text, uploads.length > 0)) {
              void send();
              return;
            }
            if (running) void stop();
            else void send();
          }}
        />
        <ChatModelSwitcher agentId={agentId} sessionId={detail?.runtime_session_id || detail?.session_id || ""} />
        {(running || sending) && !isCompressCommand(text, uploads.length > 0) ? (
          <button
            type="button"
            className="send stop"
            disabled={interrupting}
            onClick={stop}
            title="停止生成"
            aria-label="停止生成"
          >
            {interrupting ? "…" : (
              <svg className="send-stop-icon" viewBox="0 0 12 12" aria-hidden="true">
                <rect x="1.5" y="1.5" width="9" height="9" rx="1.5" />
              </svg>
            )}
          </button>
        ) : (
          <button type="button" className="send" onClick={send} title="发送消息" aria-label="发送消息">➤</button>
        )}
      </div>
      </div>
    </>
  );
}

function GroupChat({ groupId, home }: { groupId: string; home: any }) {
  const [data, setData] = useState<any>(null);
  const [runningBots, setRunningBots] = useState<Array<{ bot_id: string; name: string }>>([]);
  const [roundState, setRoundState] = useState<{ round_hops: number; max_hops: number; halted: boolean }>({
    round_hops: 0,
    max_hops: 6,
    halted: false,
  });
  const [assignments, setAssignments] = useState<Array<{ botId: string; botName: string; taskText: string; status?: string }>>([]);
  const [stopping, setStopping] = useState(false);
  const [text, setText] = useState("");
  const [expandedRoundId, setExpandedRoundId] = useState("");
  const [processItems, setProcessItems] = useState<any[]>([]);
  const [processLoading, setProcessLoading] = useState(false);
  const [error, setError] = useState("");
  const stick = useStickToBottom(
    groupId,
    `${(data?.messages || []).length}:${(data?.messages || []).at(-1)?.id || ""}`,
  );

  async function load() {
    const next = await api.group(groupId);
    setData(next);
    setRunningBots(next?.running_bots || []);
    setAssignments(next?.assignments || []);
    setRoundState({
      round_hops: Number(next?.group?.round_hops || 0),
      max_hops: Number(next?.group?.max_hops || 6),
      halted: Boolean(next?.group?.halted),
    });
  }

  const bots = (data?.members || []).filter((member: any) => member.member_type === "bot");
  const [mentionOpen, setMentionOpen] = useState(false);
  function mentionIds(content: string) {
    if (content.includes("@所有人") || content.toLowerCase().includes("@everyone")) {
      return bots.map((member: any) => member.member_id);
    }
    // Longer names first to avoid prefix false positives on the client
    const sorted = [...bots].sort(
      (a: any, b: any) =>
        String(b.display_name || b.member_id).length - String(a.display_name || a.member_id).length,
    );
    const hits: string[] = [];
    const seen = new Set<string>();
    for (const member of sorted) {
      const name = String(member.display_name || member.member_id || "");
      const needle = `@${name}`;
      const idx = content.indexOf(needle);
      if (idx < 0) continue;
      const after = content[idx + needle.length];
      const cont = after && /[\w\u4e00-\u9fa5.-]/.test(after);
      if (cont) continue;
      if (!seen.has(member.member_id)) {
        seen.add(member.member_id);
        hits.push(member.member_id);
      }
    }
    return hits;
  }

  useEffect(() => {
    api.readInbox("group", groupId).catch(() => undefined);
    load().catch((err) => setError(String(err)));
    let es: EventSource | null = null;
    let stopFallback: (() => void) | null = null;
    try {
      es = new EventSource(api.groupStreamUrl(groupId));
      es.addEventListener("message", (evt: MessageEvent) => {
        try {
          const msg = JSON.parse(evt.data);
          setData((prev: any) => {
            if (!prev) return prev;
            const exists = (prev.messages || []).some((m: any) => m.id === msg.id);
            if (exists) return prev;
            return { ...prev, messages: [...(prev.messages || []), msg] };
          });
        } catch {
          // ignore malformed event
        }
      });
      es.addEventListener("status", (evt: MessageEvent) => {
        try {
          const payload = JSON.parse(evt.data);
          setRunningBots(payload.running_bots || []);
        } catch {
          // ignore
        }
      });
      es.addEventListener("round", (evt: MessageEvent) => {
        try {
          const payload = JSON.parse(evt.data);
          setRoundState({
            round_hops: Number(payload.round_hops || 0),
            max_hops: Number(payload.max_hops || 6),
            halted: Boolean(payload.halted),
          });
        } catch {
          // ignore
        }
      });
      es.addEventListener("assignments", (evt: MessageEvent) => {
        try {
          const payload = JSON.parse(evt.data);
          setAssignments(payload.assignments || []);
        } catch {
          // ignore
        }
      });
      es.addEventListener("summary", (evt: MessageEvent) => {
        try {
          const msg = JSON.parse(evt.data);
          setData((prev: any) => {
            if (!prev) return prev;
            const exists = (prev.messages || []).some((m: any) => m.id === msg.id);
            if (exists) return prev;
            return { ...prev, messages: [...(prev.messages || []), msg] };
          });
        } catch {
          // ignore
        }
      });
    } catch {
      stopFallback = startSerialPolling(() => load().catch(() => undefined), 3000);
    }

    return () => {
      es?.close();
      stopFallback?.();
    };
  }, [groupId]);

  async function handleSend() {
    if (!text.trim()) return;
    setError("");
    try {
      const next = await api.sendGroup(groupId, text.trim(), mentionIds(text));
      setText("");
      setMentionOpen(false);
      setData(next);
      setAssignments(next?.assignments || []);
      setRoundState({
        round_hops: Number(next?.group?.round_hops || 0),
        max_hops: Number(next?.group?.max_hops || 6),
        halted: Boolean(next?.group?.halted),
      });
      stick.stickNow();
    } catch (err) {
      setError(err instanceof Error ? err.message : "发送失败");
    }
  }

  async function handleStopAll() {
    setStopping(true);
    setError("");
    try {
      await api.stopGroup(groupId);
      setRunningBots([]);
      setRoundState((prev) => ({ ...prev, halted: true }));
    } catch (err) {
      setError(err instanceof Error ? err.message : "停止失败");
    } finally {
      setStopping(false);
    }
  }



  function isIntakeMsg(msg: any) {
    return (
      msg?.kind === "intake" ||
      msg?.message_kind === "intake" ||
      (msg?.sender_type === "system" && (msg?.sender_id === "intake" || msg?.sender_id === "assignment"))
    );
  }

  function isClarifyMsg(msg: any) {
    return (
      msg?.kind === "clarify" ||
      msg?.message_kind === "clarify" ||
      (msg?.sender_type === "system" && msg?.sender_id === "clarify")
    );
  }

  function isConclusionMsg(msg: any) {
    return (
      msg?.kind === "conclusion" ||
      msg?.message_kind === "conclusion" ||
      msg?.kind === "summary" ||
      msg?.message_kind === "summary" ||
      (msg?.sender_type === "system" && (msg?.sender_id === "conclusion" || msg?.sender_id === "summary"))
    );
  }

  function isDefaultVisibleMsg(msg: any) {
    if (!msg) return false;
    if (msg.sender_type === "user") return true;
    if (msg.sender_type === "bot") return true; // direct @ single bot replies
    if (isIntakeMsg(msg) || isConclusionMsg(msg) || isClarifyMsg(msg)) return true;
    return false; // hide 熔断/系统提示等
  }

  async function toggleProcess(roundId: string) {
    if (!roundId) return;
    if (expandedRoundId === roundId) {
      setExpandedRoundId("");
      setProcessItems([]);
      return;
    }
    setProcessLoading(true);
    setError("");
    try {
      const data = await api.getGroupProcess(groupId, roundId);
      setProcessItems(data?.items || []);
      setExpandedRoundId(roundId);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载过程失败");
    } finally {
      setProcessLoading(false);
    }
  }

  return (
    <>
      <div className="chat-top group-chat-top">
        <div className="group-top-title">
          <GroupAvatar faces={groupFaces({ members: data?.members }, home?.bots || [])} />
          <strong>{data?.group?.name || "工作群"}</strong>
          <span className={`group-round-badge${roundState.halted ? " halted" : ""}`}>
            {roundState.halted ? "已停止" : runningBots.length ? "处理中" : "待命"}
          </span>
        </div>
        <div className="group-top-actions">
          {runningBots.length > 0 ? (
            <div className="group-status-bar">
              <span className="status-dot" />
              <span>{runningBots.map((b) => b.name).join("、")} 正在思考…</span>
            </div>
          ) : null}
          <button
            type="button"
            className="group-stop-btn"
            disabled={stopping}
            onClick={handleStopAll}
          >
            {stopping ? "停止中…" : "停止全部"}
          </button>
        </div>
      </div>
      {error ? <div className="error error-padded">{error}</div> : null}
      <div className="messages" ref={stick.ref} onScroll={stick.onScroll}>
        <div className="messages-inner" ref={stick.innerRef}>
        {(data?.messages || []).filter(isDefaultVisibleMsg).length ? (data?.messages || []).filter(isDefaultVisibleMsg).map((msg: any) =>
          isIntakeMsg(msg) || isConclusionMsg(msg) || isClarifyMsg(msg) ? (
            <div className={isConclusionMsg(msg) ? "summary-card conclusion-card" : isClarifyMsg(msg) ? "summary-card clarify-card" : "summary-card intake-card"} key={msg.id}>
              <div className="summary-card-head">
                <span className={isConclusionMsg(msg) ? "summary-badge" : isClarifyMsg(msg) ? "clarify-badge" : "intake-badge"}>
                  {isConclusionMsg(msg) ? "结论" : isClarifyMsg(msg) ? "提问" : "接手"}
                </span>
                <span className="summary-by">{msg.sender_name || (isConclusionMsg(msg) ? "结论" : isClarifyMsg(msg) ? "需要确认" : "接手说明")}</span>
                {msg.round_id ? (
                  <button
                    type="button"
                    className="process-toggle"
                    disabled={processLoading}
                    onClick={() => void toggleProcess(String(msg.round_id))}
                  >
                    {expandedRoundId === msg.round_id ? "收起过程" : "展开过程"}
                  </button>
                ) : null}
              </div>
              <div className="summary-card-body">{renderGroupMarkdown(msg.content)}</div>
              {expandedRoundId && expandedRoundId === msg.round_id ? (
                <div className="process-panel" aria-label="本轮过程">
                  {processItems.length ? (
                    processItems.map((it: any) => (
                      <div className="process-item" key={it.id || it.bot_id}>
                        <div className="process-item-head">
                          <strong>@{it.bot_name || it.bot_id}</strong>
                          <em>{it.status}</em>
                          {it.started_at || it.ended_at ? (
                            <span className="process-time">
                              {it.started_at ? new Date(it.started_at).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai" }) : ""}
                              {it.ended_at ? " → " + new Date(it.ended_at).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai" }) : ""}
                            </span>
                          ) : null}
                        </div>
                        {it.task_text ? <div className="process-task">任务：{renderGroupMarkdown(it.task_text)}</div> : null}
                        {it.content ? <div className="process-content">{renderGroupMarkdown(it.content)}</div> : null}
                      </div>
                    ))
                  ) : (
                    <div className="muted">暂无过程记录</div>
                  )}
                </div>
              ) : null}
            </div>
          ) : (
            <div className={"msg " + (msg.sender_type === "user" ? "mine" : "bot")} key={msg.id}>
              <div className="who">{msg.sender_name}</div>
              <div className="bubble"><InlineMarkdown text={String(msg.content || "")} /></div>
            </div>
          )
        ) : <div className="empty">工作群还没有消息。直接说一句话，协调 Bot 会接手并给出结论。</div>}
        </div>
      </div>
      <div className="composer">
        <div className="plus-wrap">
          {mentionOpen ? (
            <div className="plus-menu mention-menu">
              <button onClick={() => { setText((value) => `${value.replace(/@$/, "")}@所有人 `); setMentionOpen(false); }}>所有人</button>
              {bots.map((member: any) => (
                <button
                  key={member.member_id}
                  onClick={() => {
                    setText((value) => `${value.replace(/@$/, "")}@${member.display_name || member.member_id} `);
                    setMentionOpen(false);
                  }}
                >
                  {member.display_name || member.member_id}
                </button>
              ))}
            </div>
          ) : null}
        </div>
        <input
          value={text}
          placeholder={`给 ${data?.group?.name || "工作群"} 发消息；直接说事即可，也可输入 @ 点名`}
          onChange={(e) => {
            setText(e.target.value);
            setMentionOpen(e.target.value.endsWith("@"));
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") void handleSend();
          }}
        />
        <button type="button" className="send" onClick={() => void handleSend()} title="发送消息" aria-label="发送消息">➤</button>
      </div>
    </>
  );
}

function ThreadView({ threadId, home }: { threadId: string; home: any }) {
  const [data, setData] = useState<any>(null);
  const stick = useStickToBottom(
    threadId,
    `${(data?.messages || []).length}:${(data?.messages || []).at(-1)?.id || ""}`,
  );
  useEffect(() => {
    api.readInbox("thread", threadId).catch(() => undefined);
    let stopped = false;
    const load = () =>
      api.thread(threadId).then((next) => {
        if (!stopped) setData(next);
        return next;
      }).catch(() => undefined);
    load();
    const stopPolling = startSerialPolling(async () => {
      const next = await load();
      if ((next?.messages || []).length >= 2) return false;
    }, 2000);
    return () => {
      stopped = true;
      stopPolling();
    };
  }, [threadId]);
  return (
    <>
      <div className="chat-top"><strong>Bot 互聊记录</strong></div>
      <div className="messages" ref={stick.ref} onScroll={stick.onScroll}>
        <div className="messages-inner" ref={stick.innerRef}>
        {(data?.messages || []).length ? (data?.messages || []).map((msg: any) => {
          const bot = home?.bots?.find((item: any) => item.agent_id === msg.sender_bot_id);
          return (
            <div className="row" key={msg.id}>
              <Avatar name={bot?.name || msg.sender_bot_id} url={bot?.avatar_url} />
              <div className="bubble bot">{msg.content}</div>
            </div>
          );
        }) : <div className="empty">互聊还在进行，稍等片刻</div>}
        </div>
      </div>
    </>
  );
}

function Detail({
  view,
  home,
  onRefresh,
  onOpen,
  onClose,
}: {
  view: View;
  home: any;
  onRefresh: () => Promise<void>;
  onOpen: (view: View) => void;
  onClose?: () => void;
}) {
  const [tab, setTab] = useState("动态");
  const [savingTemplate, setSavingTemplate] = useState(false);
  const [templateNotice, setTemplateNotice] = useState("");
  const [detail, setDetail] = useState<any>(null);
  const [group, setGroup] = useState<any>(null);
  const [avatarSpec, setAvatarSpec] = useState<BotAvatarSpec>(() => ({ shape: "hex", color: "#8b5cf6" }));
  const [avatarOpen, setAvatarOpen] = useState(false);
  const [preference, setPreference] = useState("");
  const [rules, setRules] = useState("");
  const [exampleTask, setExampleTask] = useState("");
  const [scheduleError, setScheduleError] = useState("");
  const [publishModalOpen, setPublishModalOpen] = useState(false);
  const [publishNotice, setPublishNotice] = useState("");
  const [schedules, setSchedules] = useState<any[]>([]);
  const [scheduleName, setScheduleName] = useState("例行任务");
  const [schedulePrompt, setSchedulePrompt] = useState("");
  const [scheduleEnabled, setScheduleEnabled] = useState(true);
  const [showScheduleForm, setShowScheduleForm] = useState(false);
  const [visualSchedule, setVisualSchedule] = useState<VisualScheduleConfig>(() => defaultVisualSchedule());
  const [editingScheduleId, setEditingScheduleId] = useState("");
  const [editScheduleName, setEditScheduleName] = useState("");
  const [editSchedulePrompt, setEditSchedulePrompt] = useState("");
  const [editScheduleEnabled, setEditScheduleEnabled] = useState(true);
  const [editVisualSchedule, setEditVisualSchedule] = useState<VisualScheduleConfig>(() => defaultVisualSchedule());
  const [scheduleRuns, setScheduleRuns] = useState<Record<string, any[]>>({});
  const [expandedRunId, setExpandedRunId] = useState("");
  const [groupTargets, setGroupTargets] = useState<any[]>([]);
  const [scheduleTargets, setScheduleTargets] = useState<Record<string, any[]>>({});
  const [scheduleLogs, setScheduleLogs] = useState<Record<string, any[]>>({});
  const [editingDeliveryFor, setEditingDeliveryFor] = useState("");
  const [draftTargetIds, setDraftTargetIds] = useState<string[]>([]);
  const [expandedLogsFor, setExpandedLogsFor] = useState("");
  const [deliveryReceipt, setDeliveryReceipt] = useState<Record<string, { ok: boolean; text: string }>>({});
  const [mcpServers, setMcpServers] = useState<any[]>([]);
  const [mcpName, setMcpName] = useState("demo-mcp");
  const [mcpUrl, setMcpUrl] = useState("https://mcp.example.local/sse");
  const [mcpError, setMcpError] = useState("");
  const [channels, setChannels] = useState<any[]>([]);
  const [artifactPreview, setArtifactPreview] = useState("");
  const [artifactName, setArtifactName] = useState("");
  const [renaming, setRenaming] = useState(false);
  const [renameValue, setRenameValue] = useState("");

  async function loadScheduleDeliveryMeta(list: any[]) {
    const targetEntries = await Promise.all(
      (list || []).map(async (item) => {
        const [dt, dl] = await Promise.all([
          api.scheduleDeliveryTargets(item.id).catch(() => ({ items: [] })),
          api.scheduleDeliveryLogs(item.id).catch(() => ({ items: [] })),
        ]);
        return [item.id, dt.items || [], dl.items || []] as const;
      }),
    );
    const nextTargets: Record<string, any[]> = {};
    const nextLogs: Record<string, any[]> = {};
    for (const [id, dt, dl] of targetEntries) {
      nextTargets[id] = dt;
      nextLogs[id] = dl;
    }
    setScheduleTargets(nextTargets);
    setScheduleLogs(nextLogs);
  }

  function nextDefaultScheduleName(existing: any[], base = "例行任务"): string {
    const used = new Set((existing || []).map((item) => String(item?.name || "").trim()));
    if (!used.has(base)) return base;
    for (let i = 2; i < 1000; i += 1) {
      const candidate = `${base} ${i}`;
      if (!used.has(candidate)) return candidate;
    }
    return `${base} ${Date.now().toString().slice(-4)}`;
  }

  async function loadSchedules(agentId?: string) {
    const data = await api.schedules(agentId || (view.kind === "bot" ? view.agentId : ""));
    const list = data.schedules || data.items || [];
    setSchedules(list);
    setScheduleName((prev) => {
      const trimmed = prev.trim();
      if (!trimmed || /^例行任务(\s+\d+)?$/.test(trimmed)) {
        return nextDefaultScheduleName(list);
      }
      return prev;
    });
    void loadScheduleDeliveryMeta(list);
  }

  async function loadMcp(agentId: string) {
    const data = await api.botMcp(agentId);
    setMcpServers(data.mcp_servers || []);
  }

  async function loadChannels(agentId: string) {
    const [allCh, botCh] = await Promise.all([
      api.plazaChannels().catch(() => null),
      api.botChannels(agentId).catch(() => ({ channels: [] })),
    ]);
    const list = allCh?.channels || allCh?.items || botCh.channels || botCh.items || [];
    const related = list.filter((ch: any) => {
      if ((ch.default_agent_id || ch.defaultAgentId) === agentId) return true;
      const gb = ch.properties?.groupBindings;
      return gb && typeof gb === "object" && Object.values(gb).includes(agentId);
    });
    setChannels(related);
  }

  async function loadBotConfig(agentId: string) {
    await Promise.all([
      loadSchedules(agentId),
      loadMcp(agentId).catch(() => setMcpServers([])),
      loadChannels(agentId).catch(() => setChannels([])),
      api.dingtalkGroupTargets().then((d) => setGroupTargets(d.items || [])).catch(() => setGroupTargets([])),
    ]);
  }

  useEffect(() => {
    setTab(view.kind === "group" ? "详情" : "动态");
    setArtifactPreview("");
    setArtifactName("");
    if (view.kind === "bot") {
      api.bot(view.agentId).then((data) => {
        setDetail(data);
        setRules(data.profile?.rules || "");
        setExampleTask(data.profile?.example_task || "");
        const resolved = resolveBotAvatar(data.name || "Bot", data.profile?.avatar_url);
        if (!("image" in resolved)) setAvatarSpec(resolved);
        setAvatarOpen(false);
      }).catch(() => undefined);
      loadBotConfig(view.agentId).catch(() => undefined);
    } else {
      setSchedules([]);
      setMcpServers([]);
      setChannels([]);
    }
    if (view.kind === "group") api.group(view.groupId).then(setGroup).catch(() => undefined);
  }, [view]);

  useEffect(() => {
    if ((tab !== "资料库" && tab !== "参考资料") || view.kind !== "bot") return;
    api.bot(view.agentId).then(setDetail).catch(() => undefined);
  }, [tab, view]);

  useEffect(() => {
    if (view.kind !== "bot") return;
    return startSerialPolling(
      () => api.bot(view.agentId).then((data) => {
        setDetail(data);
      }).catch(() => undefined),
      2500,
    );
  }, [view]);

  const title = view.kind === "bot" ? detail?.name : view.kind === "group" ? group?.group?.name : "模板中心";

  async function saveAvatar(next: BotAvatarSpec) {
    if (view.kind !== "bot") return;
    setAvatarSpec(next);
    await api.updateBot(view.agentId, { avatar_url: encodeBotAvatar(next) });
    setDetail(await api.bot(view.agentId));
    await onRefresh();
  }

  async function addSchedule() {
    setScheduleError("");
    if (view.kind !== "bot") {
      setScheduleError("请先打开一个 Bot。");
      return;
    }
    const cron = buildCronFromVisual(visualSchedule).trim();
    const timezone = visualSchedule.timezone.trim() || "Asia/Shanghai";
    if (!cron) {
      setScheduleError("请配置有效的执行计划。");
      return;
    }
    try {
      await api.previewSchedule(cron, timezone);
    } catch (error: any) {
      setScheduleError(error?.message || "执行计划格式无效");
      return;
    }
    try {
      await api.createSchedule(
        buildCreateSchedulePayload({
          name: scheduleName,
          fallbackName: `${detail?.name || "Bot"} 例行任务`,
          prompt: schedulePrompt,
          cron,
          timezone,
          agentId: view.agentId,
          enabled: scheduleEnabled,
        }),
      );
      setSchedulePrompt("");
      setScheduleEnabled(true);
      setShowScheduleForm(false);
      await loadSchedules(view.agentId);
      setScheduleError("");
    } catch (error: any) {
      setScheduleError(error?.message || "创建定时任务失败");
    }
  }

  function startEditSchedule(item: any) {
    setScheduleError("");
    setEditingScheduleId(item.id);
    setEditScheduleName(String(item.data?.name || item.name || ""));
    setEditSchedulePrompt(readSchedulePrompt(item));
    setEditScheduleEnabled(item.data?.enabled !== false && item.enabled !== false);
    setEditVisualSchedule(
      parseCronToVisual(
        item.data?.cron_expression || item.cron_expression || "0 9 * * 1-5",
        item.data?.timezone || item.timezone || "Asia/Shanghai",
      ),
    );
  }

  async function saveEditSchedule(scheduleId: string) {
    setScheduleError("");
    const cron = buildCronFromVisual(editVisualSchedule).trim();
    const timezone = editVisualSchedule.timezone.trim() || "Asia/Shanghai";
    if (!cron) {
      setScheduleError("请配置有效的执行计划。");
      return;
    }
    try {
      await api.previewSchedule(cron, timezone);
    } catch (error: any) {
      setScheduleError(error?.message || "执行计划格式无效");
      return;
    }
    try {
      await api.patchSchedule(
        scheduleId,
        buildEditSchedulePayload({
          name: editScheduleName,
          prompt: editSchedulePrompt,
          cron,
          timezone,
          enabled: editScheduleEnabled,
        }),
      );
      setEditingScheduleId("");
      await loadSchedules(view.kind === "bot" ? view.agentId : "");
      setScheduleError("");
    } catch (error: any) {
      setScheduleError(error?.message || "保存定时任务失败");
    }
  }

  async function refreshRuns(scheduleId: string) {
    const data = await api.scheduleRuns(scheduleId);
    setScheduleRuns((prev) => ({ ...prev, [scheduleId]: data.runs || data.items || [] }));
  }

  return (
    <aside className="detail">
      <div className="detail-top">
        <button type="button" className="icon-btn mobile-only" onClick={onClose} title="关闭详情" aria-label="关闭详情">×</button>
        <span />
      </div>
      <div className="primary-bot">
        {view.kind === "group" ? (
          <GroupAvatar faces={groupFaces({ members: group?.members }, home?.bots || [])} large />
        ) : (
          <button
            type="button"
            className="bot-avatar-edit-trigger"
            onClick={() => {
              const resolved = resolveBotAvatar(detail?.name || title || "Bot", detail?.profile?.avatar_url);
              if (!("image" in resolved)) setAvatarSpec(resolved);
              setAvatarOpen((open) => !open);
            }}
            aria-label="修改头像"
          >
            <Avatar name={title || "详"} url={detail?.profile?.avatar_url} large />
          </button>
        )}
        {view.kind === "bot" && avatarOpen ? (
          <BotAvatarPicker spec={avatarSpec} onChange={(next) => void saveAvatar(next)} />
        ) : null}
        {view.kind === "bot" && renaming ? (
          <input
            className="bot-rename"
            autoFocus
            value={renameValue}
            onChange={(e) => setRenameValue(e.target.value)}
            onBlur={async (e) => {
              const name = e.target.value.trim();
              setRenaming(false);
              if (!name || name === detail?.name) return;
              await api.updateBot(view.agentId, { name });
              setDetail(await api.bot(view.agentId));
              await onRefresh();
            }}
            onKeyDown={async (e) => {
              if (e.key === "Escape") setRenaming(false);
              if (e.key !== "Enter") return;
              const name = (e.target as HTMLInputElement).value.trim();
              setRenaming(false);
              if (!name || name === detail?.name) return;
              await api.updateBot(view.agentId, { name });
              setDetail(await api.bot(view.agentId));
              await onRefresh();
            }}
          />
        ) : (
          <strong
            title={view.kind === "bot" ? "双击修改名称" : undefined}
            onDoubleClick={() => {
              if (view.kind !== "bot") return;
              setRenameValue(detail?.name || title || "");
              setRenaming(true);
            }}
          >
            {title || "选择一个会话"}
          </strong>
        )}
      </div>
      <div className="tabs">
        {(view.kind === "group" ? ["详情", "资料库", "成员"] : ["动态", "资料库", "参考资料"]).map((item) => (
          <button key={item} className={tab === item ? "active" : ""} onClick={() => setTab(item)}>{item}</button>
        ))}
      </div>
      <div className="detail-body">
        {tab !== "成员" && tab !== "资料库" && tab !== "参考资料" ? (
          <>
            <div className="block">
              <h3>关于</h3>
              <div className="muted">{detail?.profile?.summary || detail?.system_prompt || "选择左侧会话查看详情。"}</div>
            </div>
            {view.kind === "bot" && view.agentId ? (
              <div className="block">
                <h3>模板</h3>
                <div className="muted">把当前 Bot 的人设、沟通规则、参考链接和头像保存为脱敏模板，同事可在模板中心一键复制。不会包含记忆、聊天记录、上传文档或密钥。</div>
                <div className="row-actions">
                  <button
                    type="button"
                    className="soft-btn"
                    disabled={savingTemplate}
                    onClick={async () => {
                      setTemplateNotice("");
                      setSavingTemplate(true);
                      try {
                        await api.portalDirectPublish({ agent_id: view.agentId });
                        setTemplateNotice("已保存为模板，同事可在模板中心一键复制。");
                      } catch (err: any) {
                        setTemplateNotice(err?.message || "保存为模板失败");
                      } finally {
                        setSavingTemplate(false);
                      }
                    }}
                  >
                    {savingTemplate ? "保存中…" : "保存为模板"}
                  </button>
                </div>
                {templateNotice ? <div className="muted" role="status">{templateNotice}</div> : null}
              </div>
            ) : null}
            {view.kind === "bot" ? (
              <div className="block">
                <h3>沟通规则</h3>
                <div className="muted">{detail?.profile?.rules || "还没有单独设置沟通规则。"}</div>
              </div>
            ) : null}
            {view.kind === "bot" ? (
              <div className="block">
                <h3>例行任务说明</h3>
                <div className="muted">{detail?.profile?.example_task || "可在下方添加定时任务，让 Bot 按计划执行。"}</div>
              </div>
            ) : null}
            <div className="block">
              <h3>定时任务</h3>
              <div className="muted">用可视化时间设置当前 Bot 的定时任务，并可绑定通道中心的钉钉群推送目标自动发简报。</div>
              {(schedules || []).map((item) => {
                const enabled = item.data?.enabled !== false && item.enabled !== false;
                const runs = scheduleRuns[item.id] || [];
                const boundTargets = scheduleTargets[item.id] || [];
                const dLogs = scheduleLogs[item.id] || [];
                const latestLog = dLogs[0];
                const receipt = deliveryReceipt[item.id];
                const humanPlan = describeScheduleHuman(
                  item.data?.cron_expression || "",
                  item.data?.timezone || "Asia/Shanghai",
                );
                return (
                  <div key={item.id} className="config-card">
                    <div className="schedule-row">
                      <div className="schedule-meta">
                        <div className="schedule-name">{item.data?.name || item.name}</div>
                        <div className="muted">{humanPlan} · {enabled ? "运行中" : "已停用"}</div>
                        {readSchedulePrompt(item) ? (
                          <div className="schedule-prompt-preview" title={readSchedulePrompt(item)}>
                            指令：{readSchedulePrompt(item)}
                          </div>
                        ) : null}
                      </div>
                      <div className="row-actions">
                        <button
                          type="button"
                          className={`switch${enabled ? " on" : ""}`}
                          title={enabled ? "停用" : "启用"}
                          aria-label={enabled ? "停用定时任务" : "启用定时任务"}
                          onClick={async () => {
                            setScheduleError("");
                            try {
                              await api.patchSchedule(item.id, { enabled: !enabled });
                              await loadSchedules(view.kind === "bot" ? view.agentId : "");
                            } catch (error: any) {
                              setScheduleError(error?.message || "更新状态失败");
                            }
                          }}
                        />
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={() => {
                            if (editingScheduleId === item.id) {
                              setEditingScheduleId("");
                            } else {
                              startEditSchedule(item);
                            }
                          }}
                        >
                          {editingScheduleId === item.id ? "收起编辑" : "编辑"}
                        </button>
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={async () => {
                            setScheduleError("");
                            try {
                              await api.triggerSchedule(item.id, { test: true });
                              await refreshRuns(item.id);
                            } catch (error: any) {
                              setScheduleError(error?.message || "手动触发失败");
                            }
                          }}
                        >
                          手动触发
                        </button>
                        <button
                          className="soft-btn"
                          onClick={async () => {
                            await refreshRuns(item.id);
                          }}
                        >
                          运行记录
                        </button>
                        <button
                          className="soft-btn danger"
                          onClick={async () => {
                            await api.deleteSchedule(item.id);
                            await loadSchedules(view.kind === "bot" ? view.agentId : "");
                          }}
                        >
                          删除
                        </button>
                      </div>
                    </div>
                    {editingScheduleId === item.id ? (
                      <div className="config-form schedule-edit-form">
                        <input
                          className="field"
                          name="edit_schedule_name"
                          value={editScheduleName}
                          onChange={(e) => setEditScheduleName(e.target.value)}
                          placeholder="任务名称"
                        />
                        <textarea
                          className="field schedule-prompt-field"
                          name="edit_schedule_prompt"
                          rows={3}
                          value={editSchedulePrompt}
                          onChange={(e) => setEditSchedulePrompt(e.target.value)}
                          placeholder="执行指令（每次到期时发给 Bot 的具体要求）"
                        />
                        <VisualSchedulePicker value={editVisualSchedule} onChange={setEditVisualSchedule} />
                        <label className="cc-check-label schedule-enable-toggle">
                          <input
                            type="checkbox"
                            checked={editScheduleEnabled}
                            onChange={(e) => setEditScheduleEnabled(e.target.checked)}
                          />
                          <span>启用该定时任务</span>
                        </label>
                        <div className="row-actions">
                          <button type="button" className="cc-btn-primary" onClick={() => saveEditSchedule(item.id)}>
                            保存修改
                          </button>
                          <button type="button" className="soft-btn" onClick={() => setEditingScheduleId("")}>
                            取消
                          </button>
                        </div>
                      </div>
                    ) : null}
                    <div className="sched-delivery-box">
                      <div className="sched-target-pills">
                        <span className="cc-hint">推送群目标：</span>
                        {boundTargets.length === 0 ? (
                          <span className="cc-badge">未绑定</span>
                        ) : (
                          boundTargets.map((bt: any) => (
                            <span key={bt.targetId} className="cc-badge cc-badge--blue">
                              {bt.target?.name || bt.targetId}
                            </span>
                          ))
                        )}
                        {latestLog ? (
                          <span className={`cc-badge ${latestLog.status === "sent" ? "cc-badge--green" : "cc-badge--red"}`}>
                            最近推群：{latestLog.status === "sent" ? "已发送" : "失败"}
                          </span>
                        ) : null}
                      </div>
                      <div className="row-actions">
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={() => {
                            if (editingDeliveryFor === item.id) {
                              setEditingDeliveryFor("");
                            } else {
                              setEditingDeliveryFor(item.id);
                              setDraftTargetIds(boundTargets.map((bt: any) => bt.targetId));
                            }
                          }}
                        >
                          {editingDeliveryFor === item.id ? "收起推群配置" : "配置推群"}
                        </button>
                        <button
                          type="button"
                          className="soft-btn"
                          disabled={boundTargets.length === 0}
                          onClick={async () => {
                            try {
                              const res = await api.deliverScheduleBriefing(item.id, {
                                taskName: item.data?.name || item.name || "定时任务",
                                status: "test",
                                body: "这是一条来自定时任务卡片的一键测试推群简报。",
                                async: false,
                              });
                              const list = res?.deliveries || [];
                              const okCount = list.filter((x: any) => x.status === "sent").length;
                              setDeliveryReceipt((prev) => ({
                                ...prev,
                                [item.id]: {
                                  ok: list.length > 0 && okCount === list.length,
                                  text: `测试推群完成：成功 ${okCount}/${list.length}`,
                                },
                              }));
                              const dl = await api.scheduleDeliveryLogs(item.id).catch(() => ({ items: [] }));
                              setScheduleLogs((prev) => ({ ...prev, [item.id]: dl.items || [] }));
                            } catch (err: any) {
                              setDeliveryReceipt((prev) => ({
                                ...prev,
                                [item.id]: { ok: false, text: err?.message || "测试推群失败" },
                              }));
                            }
                          }}
                        >
                          测试推群
                        </button>
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={async () => {
                            if (expandedLogsFor === item.id) {
                              setExpandedLogsFor("");
                            } else {
                              setExpandedLogsFor(item.id);
                              const dl = await api.scheduleDeliveryLogs(item.id).catch(() => ({ items: [] }));
                              setScheduleLogs((prev) => ({ ...prev, [item.id]: dl.items || [] }));
                            }
                          }}
                        >
                          投递日志（{dLogs.length}）
                        </button>
                      </div>
                      {receipt ? (
                        <div className={`cc-banner ${receipt.ok ? "cc-banner--ok" : "cc-banner--err"}`}>
                          {receipt.text}
                        </div>
                      ) : null}
                      {editingDeliveryFor === item.id ? (
                        <div className="sched-picker-panel">
                          {groupTargets.length === 0 ? (
                            <div className="cc-hint">通道中心暂无可用钉钉群推送目标。</div>
                          ) : (
                            groupTargets.map((gt) => (
                              <label key={gt.id} className="cc-check-label">
                                <input
                                  type="checkbox"
                                  checked={draftTargetIds.includes(gt.id)}
                                  onChange={(e) =>
                                    setDraftTargetIds((curr) =>
                                      e.target.checked
                                        ? [...curr, gt.id]
                                        : curr.filter((x) => x !== gt.id),
                                    )
                                  }
                                />
                                <span>{gt.name}</span>
                                <span className="cc-badge">{gt.targetType === "webhook" ? "Webhook" : "应用机器人"}</span>
                              </label>
                            ))
                          )}
                          <div className="row-actions">
                            <button
                              type="button"
                              className="cc-btn-primary"
                              onClick={async () => {
                                const saved = await api.putScheduleDeliveryTargets(item.id, draftTargetIds);
                                setScheduleTargets((prev) => ({ ...prev, [item.id]: saved.items || [] }));
                                setEditingDeliveryFor("");
                              }}
                            >
                              保存推群目标
                            </button>
                            <button
                              type="button"
                              className="soft-btn"
                              onClick={() => onOpen({ kind: "channel-center", initialTab: "targets" })}
                            >
                              前往通道中心管理目标
                            </button>
                          </div>
                        </div>
                      ) : null}
                      {expandedLogsFor === item.id ? (
                        <div className="sched-log-list">
                          {dLogs.length === 0 ? (
                            <div className="cc-hint">暂无投递日志。</div>
                          ) : (
                            dLogs.slice(0, 6).map((log: any) => (
                              <div key={log.id} className="sched-log-row">
                                <div className="sched-log-top">
                                  <span className={`cc-badge ${log.status === "sent" ? "cc-badge--green" : "cc-badge--red"}`}>
                                    {log.status === "sent" ? "已发送" : "失败"} · HTTP {log.httpStatus || "—"}
                                  </span>
                                  <span className="cc-hint">{log.targetName || log.targetId} · {formatBeijingDateTime(log.createdAt)}</span>
                                </div>
                                {log.errorMessage ? <div className="error">{log.errorMessage}</div> : null}
                              </div>
                            ))
                          )}
                        </div>
                      ) : null}
                    </div>
                    {runs.length ? (
                      <div className="run-list">
                        {runs.map((run: any) => {
                          const isExpanded = expandedRunId === run.id;
                          const runOutput = formatScheduleRunOutput(run.output);
                          return (
                            <div key={run.id} className="run-row-card">
                              <button
                                type="button"
                                className="run-row"
                                onClick={() => setExpandedRunId(isExpanded ? "" : run.id)}
                              >
                                <span className="run-row-status">{formatScheduleRunStatus(run.status)}</span>
                                <span className="muted">
                                  {run.source || "cron"} · {formatScheduleRunTime(run)}
                                </span>
                              </button>
                              {isExpanded && runOutput ? (
                                <pre className="run-output">{runOutput}</pre>
                              ) : null}
                            </div>
                          );
                        })}
                      </div>
                    ) : null}
                  </div>
                );
              })}
              {view.kind === "bot" ? (
                <div className="schedule-create-wrap">
                  <button
                    type="button"
                    className="soft-btn schedule-create-toggle"
                    onClick={() => setShowScheduleForm((v) => !v)}
                  >
                    {showScheduleForm ? "收起新建表单" : `＋ 新建定时任务（当前 ${schedules.length} 条）`}
                  </button>
                  {showScheduleForm ? (
                    <div className="config-form">
                      <input className="field" name="schedule_name" value={scheduleName} onChange={(e) => setScheduleName(e.target.value)} placeholder="任务名称（如：每日研发早报）" />
                      <textarea
                        className="field schedule-prompt-field"
                        name="schedule_prompt"
                        rows={3}
                        value={schedulePrompt}
                        onChange={(e) => setSchedulePrompt(e.target.value)}
                        placeholder="执行指令（每次到期时发给 Bot 的具体要求，如：汇总今日重点、阻塞项与跟进人）"
                      />
                      <VisualSchedulePicker value={visualSchedule} onChange={setVisualSchedule} />
                      <label className="cc-check-label schedule-enable-toggle">
                        <input
                          type="checkbox"
                          checked={scheduleEnabled}
                          onChange={(e) => setScheduleEnabled(e.target.checked)}
                        />
                        <span>创建后立即启用</span>
                      </label>
                      <button type="button" className="cc-btn-primary" onClick={addSchedule}>
                        {scheduleEnabled ? "新建并启用定时任务" : "新建定时任务（暂不启用）"}
                      </button>
                    </div>
                  ) : null}
                </div>
              ) : (
                <div className="muted">打开一个 Bot 后可以设置定时任务。</div>
              )}
              {scheduleError ? <div className="error">{scheduleError}</div> : null}
            </div>
            <div className="block">
              {view.kind === "bot" ? (
                <BotConnectorsSection
                  agentId={view.agentId}
                  primaryBotId={home?.primary_bot_id || ""}
                  detail={detail}
                  mcpServers={mcpServers}
                  setMcpServers={setMcpServers}
                  mcpName={mcpName}
                  setMcpName={setMcpName}
                  mcpUrl={mcpUrl}
                  setMcpUrl={setMcpUrl}
                  mcpError={mcpError}
                  setMcpError={setMcpError}
                  onOpenConnectorCenter={() => onOpen({ kind: "connectors" })}
                />
              ) : (
                <>
                  <h3>连接器（MCP）</h3>
                  <div className="muted">打开一个 Bot 后可查看全局连接器生效状态并按需配置白名单。</div>
                </>
              )}
            </div>
            <div className="block">
              {view.kind === "bot" ? (
                <BotImChannelsSection
                  agentId={view.agentId}
                  channels={channels || []}
                  groupTargets={groupTargets || []}
                  onOpenChannelCenter={() => onOpen({ kind: "channel-center", initialTab: "channels" })}
                />
              ) : (
                <>
                  <h3>IM 通道</h3>
                  <div className="muted">打开一个 Bot 后可查看绑定到该 Bot 的 IM 通道。</div>
                </>
              )}
            </div>
            {view.kind === "bot" ? (
              <div className="block">
                <h3>偏好与纠错</h3>
                <div className="muted">{detail?.preference || "还没有记下偏好。"}</div>
                <input
                  className="field u-full-my-8"
                  name="bot_preference"
                  value={preference}
                  onChange={(e) => setPreference(e.target.value)}
                  placeholder="希望 Bot 记住的偏好或纠错"
                />
                <button
                  className="soft-btn"
                  onClick={async () => {
                    if (view.kind !== "bot" || !preference.trim()) return;
                    await api.preference(view.agentId, preference.trim());
                    setPreference("");
                    setDetail(await api.bot(view.agentId));
                  }}
                >
                  记下一条纠错
                </button>
              </div>
            ) : null}
            {view.kind === "bot" ? (
              <div className="block">
                <h3>沟通规则</h3>
                <input
                  className="field u-full-my-8"
                  name="bot_rules"
                  value={rules}
                  onChange={(e) => setRules(e.target.value)}
                  placeholder="例如：始终先给结论"
                />
                <button
                  className="soft-btn"
                  onClick={async () => {
                    if (view.kind !== "bot") return;
                    await api.updateBot(view.agentId, { rules, example_task: exampleTask });
                    setDetail(await api.bot(view.agentId));
                  }}
                >
                  保存规则
                </button>
              </div>
            ) : null}
            {view.kind === "bot" ? (
              <div className="block">
                <BotMemoryEvolutionPanel
                  agentId={view.agentId}
                  botName={detail?.name || title}
                  isAdmin={Boolean((home?.user?.roles || []).some((role: string) => ["admin", "owner"].includes(role)))}
                  onBotUpdated={async () => {
                    if (view.kind !== "bot") return;
                    setDetail(await api.bot(view.agentId));
                    await onRefresh();
                  }}
                />
              </div>
            ) : null}
            <div className="block">
              <h3>建议</h3>
              {view.kind === "bot" && home?.primary_bot_id !== view.agentId ? (
                <button
                  className="soft-btn"
                  onClick={async () => {
                    await api.setPrimary(view.agentId);
                    await onRefresh();
                  }}
                >
                  设为主 Bot
                </button>
              ) : null}
              <button
                className="soft-btn"
                onClick={async () => {
                  if (view.kind !== "bot") return;
                  const other = (home?.bots || []).find((bot: any) => bot.agent_id !== view.agentId);
                  if (!other) return;
                  const thread = await api.createThread(view.agentId, other.agent_id, "请互相介绍并同步当前任务。");
                  onOpen({ kind: "thread", threadId: thread.thread.id });
                  await onRefresh();
                }}
              >
                发起 Bot 互聊
              </button>
            </div>
          </>
        ) : null}
                {tab === "资料库" && view.kind === "bot" ? (
          <BotLibraryPanel
            agentId={view.agentId}
            sessionId={detail?.session_id}
            artifacts={detail?.artifacts}
          />
        ) : null}
        {tab === "参考资料" && view.kind === "bot" ? (
          <BotReferencesPanel agentId={view.agentId} />
        ) : null}
        {tab === "资料库" && view.kind === "group" ? (
          <div className="block"><div className="muted">群资料库暂未接入本期改动。</div></div>
        ) : null}
{tab === "成员" ? (
          <div className="block">
            {(group?.members || []).map((member: any) => (
              <div className="member u-mb-8" key={`${member.member_type}-${member.member_id}`}>
                {member.member_type === "bot" ? (
                  <Avatar
                    name={member.display_name || member.member_id}
                    url={home?.bots?.find((bot: any) => bot.agent_id === member.member_id)?.avatar_url}
                  />
                ) : (
                  <div className="avatar">{(member.display_name || member.member_id || "?").slice(0, 1)}</div>
                )}
                <span>{member.display_name || member.member_id}</span>
              </div>
            ))}
            {(home?.bots || [])
              .filter((bot: any) => !(group?.members || []).some((member: any) => member.member_id === bot.agent_id))
              .map((bot: any) => (
                <button
                  className="soft-btn"
                  key={`add-${bot.agent_id}`}
                  onClick={async () => {
                    if (view.kind !== "group") return;
                    setGroup(await api.addGroupMembers(view.groupId, [bot.agent_id]));
                  }}
                >
                  拉入{bot.name}
                </button>
              ))}
          </div>
        ) : null}
      </div>
    </aside>
  );
}

