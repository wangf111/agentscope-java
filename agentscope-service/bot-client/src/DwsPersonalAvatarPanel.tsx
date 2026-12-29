import React, { useEffect, useMemo, useState } from "react";
import { getToken } from "./api";
import { QrCodeSvg } from "./QrCodeSvg";
import {
  actionModeLabel,
  buildDefaultDwsRouteName,
  describeDwsSchedule,
  formatBeijingTime,
  triggerSourceLabel,
  type DwsScheduleConfig,
  type DwsScheduleMode,
} from "./dwsSchedule";

type BinaryStatus = {
  available: boolean;
  binaryPath?: string;
  version?: string;
  message: string;
};

type DwsAccount = {
  ownerUserId: string;
  status: string;
  emergencyStopped: boolean;
  corpId: string;
  dingtalkUserId: string;
  openDingtalkId: string;
  displayName: string;
  profileName: string;
  hasCredentials: boolean;
  autoMuteMinutes: number;
  maxConsecutiveReplies: number;
  fallbackHandoffText: string;
  historyPollEnabled: boolean;
  allowSelfChatTest?: boolean;
  lastError: string;
  lastHeartbeatAt?: string;
  listening: boolean;
};

type DeviceLoginInfo = {
  userCode: string;
  verificationUri: string;
  verificationUriComplete: string;
  expiresIn: number;
  startedAt: string;
  expiresAt: string;
};

type DwsRoute = {
  id: string;
  ownerUserId: string;
  name: string;
  enabled: boolean;
  priority: number;
  triggerSource: "o2o_all" | "at_me" | "both";
  contactAllowlist: string[];
  contactBlocklist: string[];
  groupAllowlist: string[];
  scheduleMode: DwsScheduleMode;
  scheduleConfig: DwsScheduleConfig;
  targetAgentId: string;
  targetAgentName: string;
  actionMode: "direct_reply" | "draft_confirm" | "summary_only";
  replyPrefix: string;
  aiFlagPolicy: "downgrade_to_draft" | "ignore";
};

type DwsDraft = {
  id: string;
  routeId: string;
  kind: "draft" | "summary";
  status: "pending" | "sent" | "dismissed" | "failed";
  triggerSource: string;
  conversationId: string;
  inboundMessageId: string;
  senderName: string;
  senderOpenDingtalkId: string;
  inboundContent: string;
  aiSendFlag: string;
  suggestedReply: string;
  finalReply: string;
  sentOpenMessageId: string;
  errorMessage: string;
  createdAt: string;
};

type DwsAuditLog = {
  id: string;
  eventType: string;
  conversationId: string;
  messageId: string;
  routeId: string;
  targetAgentId: string;
  decision: string;
  reason: string;
  createdAt: string;
};

type RouteFormState = {
  id: string;
  name: string;
  enabled: boolean;
  priority: number;
  triggerSource: "o2o_all" | "at_me" | "both";
  contactAllowlistText: string;
  contactBlocklistText: string;
  groupAllowlistText: string;
  scheduleMode: DwsScheduleMode;
  weekdays: number[];
  startTime: string;
  endTime: string;
  targetAgentId: string;
  targetAgentName: string;
  actionMode: "direct_reply" | "draft_confirm" | "summary_only";
  replyPrefix: string;
  aiFlagPolicy: "downgrade_to_draft" | "ignore";
};

const WEEKDAY_ITEMS = [
  { day: 1, label: "周一" },
  { day: 2, label: "周二" },
  { day: 3, label: "周三" },
  { day: 4, label: "周四" },
  { day: 5, label: "周五" },
  { day: 6, label: "周六" },
  { day: 7, label: "周日" },
];

async function dwsReq<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  const token = getToken();
  const res = await fetch("/bot-plaza/dws-avatar" + path, {
    method,
    credentials: "include",
    headers: {
      Accept: "application/json",
      ...(token ? { Authorization: "Bearer " + token } : {}),
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
    },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data?.error || data?.message || ("请求失败（HTTP " + res.status + "）"));
  }
  return data as T;
}

function splitTokens(raw: string): string[] {
  return String(raw || "")
    .split(/[\n,，]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function emptyRouteForm(defaultBot?: { id: string; name: string }): RouteFormState {
  return {
    id: "",
    name: "",
    enabled: true,
    priority: 100,
    triggerSource: "both",
    contactAllowlistText: "",
    contactBlocklistText: "",
    groupAllowlistText: "",
    scheduleMode: "always",
    weekdays: [1, 2, 3, 4, 5],
    startTime: "18:00",
    endTime: "09:00",
    targetAgentId: defaultBot?.id || "",
    targetAgentName: defaultBot?.name || "",
    actionMode: "draft_confirm",
    replyPrefix: "",
    aiFlagPolicy: "downgrade_to_draft",
  };
}

function accountStatusBadge(acct: DwsAccount | null): { label: string; cls: string } {
  if (acct?.emergencyStopped) return { label: "已急停（托管暂停）", cls: "cc-badge cc-badge--red" };
  if (!acct || acct.status === "unbound") return { label: "未绑定", cls: "cc-badge" };
  if (acct.status === "connected") return { label: "已连接 · 个人分身就绪", cls: "cc-badge cc-badge--green" };
  if (acct.status === "authorizing") return { label: "等待扫码授权", cls: "cc-badge cc-badge--amber" };
  if (acct.status === "paused") return { label: "已暂停", cls: "cc-badge cc-badge--amber" };
  return { label: "异常 / 需重新授权", cls: "cc-badge cc-badge--red" };
}

function auditEventLabel(evType: string): string {
  const map: Record<string, string> = {
    auth_start: "发起扫码授权",
    auth_complete: "扫码授权完成",
    unbind: "解绑并销毁凭证",
    emergency_stop: "一键急停",
    resume: "恢复托管",
    route_create: "新增托管规则",
    route_update: "更新托管规则",
    route_delete: "删除托管规则",
    inbound_drop: "入站拦截/跳过",
    direct_reply: "分身自动直回",
    draft_created: "生成待确认草稿",
    draft_sent: "确认发送草稿",
    draft_dismissed: "忽略草稿",
    summary_created: "生成汇总提醒",
    circuit_break: "触发连续回复熔断",
    owner_mute: "本人发言自动静默",
    send_error: "发送失败",
  };
  return map[evType] || evType;
}


function formatDwsVersionBadge(raw?: string): string {
  const s = String(raw || "").trim();
  if (!s) return "DWS 客户端已就绪";
  const verMatch = s.match(/v\d+\.\d+\.\d+(?:[-+._a-zA-Z0-9]+)?/);
  const ver = verMatch ? verMatch[0] : "";
  const isoMatch = s.match(/\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z/);
  let bjTime = "";
  if (isoMatch) {
    const dt = new Date(isoMatch[0]);
    if (!Number.isNaN(dt.getTime())) {
      const shifted = new Date(dt.getTime() + 8 * 3600 * 1000);
      const pad = (n: number) => String(n).padStart(2, "0");
      bjTime = ` · 检查于 ${shifted.getUTCFullYear()}-${pad(shifted.getUTCMonth() + 1)}-${pad(shifted.getUTCDate())} ${pad(shifted.getUTCHours())}:${pad(shifted.getUTCMinutes())}（北京时间）`;
    }
  }
  return ver ? `DWS 客户端 ${ver}（已是最新）${bjTime}` : `DWS 客户端已就绪${bjTime}`;
}

export function DwsPersonalAvatarPanel({ home }: { home: any }) {
  const bots = useMemo(() => {
    const raw = home?.bots || home?.agents || [];
    if (!Array.isArray(raw)) return [];
    return raw
      .map((b: any) => ({
        id: String(b.id || b.agent_id || b.agentId || "").trim(),
        name: String(b.name || b.display_name || b.displayName || b.id || "").trim(),
      }))
      .filter((b: { id: string; name: string }) => b.id);
  }, [home]);

  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  const [dwsStatus, setDwsStatus] = useState<BinaryStatus | null>(null);
  const [account, setAccount] = useState<DwsAccount | null>(null);
  const [loginInfo, setLoginInfo] = useState<DeviceLoginInfo | null>(null);
  const [countdownSec, setCountdownSec] = useState<number>(0);

  // Guardrail form state (lives inside collapsible Advanced Guardrails section)
  const [autoMuteMinutes, setAutoMuteMinutes] = useState(15);
  const [maxConsecutiveReplies, setMaxConsecutiveReplies] = useState(3);
  const [fallbackHandoffText, setFallbackHandoffText] = useState("已为您转达本人，稍后回复您");
  const [historyPollEnabled, setHistoryPollEnabled] = useState(false);
  const [allowSelfChatTest, setAllowSelfChatTest] = useState(false);
  const [profileName, setProfileName] = useState("");

  // Inline confirmation states (zero window.confirm)
  const [confirmUnbind, setConfirmUnbind] = useState(false);
  const [confirmDeleteRouteId, setConfirmDeleteRouteId] = useState<string | null>(null);

  // Routes, drafts, logs
  const [routes, setRoutes] = useState<DwsRoute[]>([]);
  const [showRouteForm, setShowRouteForm] = useState(false);
  const [routeForm, setRouteForm] = useState<RouteFormState>(() => emptyRouteForm(bots[0]));

  const [drafts, setDrafts] = useState<DwsDraft[]>([]);
  const [draftFilter, setDraftFilter] = useState<"pending" | "all">("pending");
  const [draftEdits, setDraftEdits] = useState<Record<string, string>>({});

  const [auditLogs, setAuditLogs] = useState<DwsAuditLog[]>([]);

  async function refreshAll() {
    setLoading(true);
    try {
      const [acctData, routeData, draftData, logData] = await Promise.all([
        dwsReq<any>("GET", "/account"),
        dwsReq<any>("GET", "/routes"),
        dwsReq<any>("GET", "/drafts" + (draftFilter === "pending" ? "?status=pending" : "")),
        dwsReq<any>("GET", "/audit-logs?limit=40"),
      ]);
      setDwsStatus(acctData.dwsStatus || null);
      const a: DwsAccount | null = acctData.account || null;
      setAccount(a);
      if (a) {
        setAutoMuteMinutes(a.autoMuteMinutes || 15);
        setMaxConsecutiveReplies(a.maxConsecutiveReplies || 3);
        setFallbackHandoffText(a.fallbackHandoffText || "已为您转达本人，稍后回复您");
        setHistoryPollEnabled(Boolean(a.historyPollEnabled));
        setAllowSelfChatTest(Boolean(a.allowSelfChatTest));
        setProfileName(a.profileName || "");
      }
      if (acctData.loginSession?.active && acctData.loginSession?.info) {
        setLoginInfo(acctData.loginSession.info);
      } else if (a?.status === "connected") {
        setLoginInfo(null);
      }
      setRoutes(Array.isArray(routeData.routes) ? routeData.routes : []);
      const dList: DwsDraft[] = Array.isArray(draftData.drafts) ? draftData.drafts : [];
      setDrafts(dList);
      setDraftEdits((prev) => {
        const next = { ...prev };
        for (const d of dList) {
          if (next[d.id] === undefined) next[d.id] = d.finalReply || d.suggestedReply || "";
        }
        return next;
      });
      setAuditLogs(Array.isArray(logData.logs) ? logData.logs : []);
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "加载个人钉钉 DWS 分身数据失败" });
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void refreshAll();
  }, [draftFilter]);

  useEffect(() => {
    if (!loginInfo?.expiresAt) {
      setCountdownSec(0);
      return;
    }
    const update = () => {
      const left = Math.max(0, Math.floor((new Date(loginInfo.expiresAt).getTime() - Date.now()) / 1000));
      setCountdownSec(left);
    };
    update();
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [loginInfo?.expiresAt]);

  async function handleStartLogin() {
    setBusy(true);
    setNotice(null);
    try {
      const res = await dwsReq<any>("POST", "/login/start", { profileName });
      setLoginInfo(res.login || null);
      setNotice({ kind: "ok", text: "已发起钉钉设备扫码授权，请使用本人钉钉扫描下方二维码并确认。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "发起扫码授权失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleRefreshLoginStatus() {
    setBusy(true);
    setNotice(null);
    try {
      const res = await dwsReq<any>("GET", "/login/status");
      if (res.account?.status === "connected") {
        setLoginInfo(null);
        setNotice({ kind: "ok", text: "扫码授权已生效，个人钉钉 DWS 分身已连接并加密托管凭证。" });
      } else {
        setNotice({ kind: "ok", text: "已刷新状态：当前状态为「" + accountStatusBadge(res.account).label + "」。" });
      }
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "刷新授权状态失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleSaveSettings() {
    setBusy(true);
    setNotice(null);
    try {
      await dwsReq("PUT", "/account/settings", {
        autoMuteMinutes: Number(autoMuteMinutes),
        maxConsecutiveReplies: Number(maxConsecutiveReplies),
        fallbackHandoffText,
        historyPollEnabled,
        allowSelfChatTest,
        profileName,
      });
      setNotice({ kind: "ok", text: "高级护栏参数已保存并立即生效。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "保存护栏配置失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleEmergencyStop() {
    setBusy(true);
    setNotice(null);
    try {
      await dwsReq("POST", "/emergency-stop", { reason: "用户点击一键急停" });
      setNotice({ kind: "ok", text: "已触发一键急停：已向本人的 DWS 监听子进程发送优雅退出信号并暂停全部托管。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "急停失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleResume() {
    setBusy(true);
    setNotice(null);
    try {
      await dwsReq("POST", "/resume");
      setNotice({ kind: "ok", text: "已恢复个人钉钉 DWS 分身托管。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "恢复托管失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmUnbind() {
    setBusy(true);
    setNotice(null);
    try {
      await dwsReq("DELETE", "/account");
      setConfirmUnbind(false);
      setLoginInfo(null);
      setNotice({ kind: "ok", text: "已解绑个人钉钉 DWS 分身，本地隔离目录与加密凭证已彻底销毁。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "解绑失败" });
    } finally {
      setBusy(false);
    }
  }

  function startEditRoute(r: DwsRoute) {
    setRouteForm({
      id: r.id,
      name: r.name,
      enabled: r.enabled,
      priority: r.priority,
      triggerSource: r.triggerSource,
      contactAllowlistText: (r.contactAllowlist || []).join(", "),
      contactBlocklistText: (r.contactBlocklist || []).join(", "),
      groupAllowlistText: (r.groupAllowlist || []).join(", "),
      scheduleMode: r.scheduleMode || "always",
      weekdays: r.scheduleConfig?.weekdays?.length ? r.scheduleConfig.weekdays : [1, 2, 3, 4, 5],
      startTime: r.scheduleConfig?.startTime || "18:00",
      endTime: r.scheduleConfig?.endTime || "09:00",
      targetAgentId: r.targetAgentId,
      targetAgentName: r.targetAgentName || r.targetAgentId,
      actionMode: r.actionMode,
      replyPrefix: r.replyPrefix || "",
      aiFlagPolicy: r.aiFlagPolicy || "downgrade_to_draft",
    });
    setShowRouteForm(true);
    setNotice(null);
  }

  async function handleSaveRoute() {
    setBusy(true);
    setNotice(null);
    try {
      const selectedBot = bots.find((b) => b.id === routeForm.targetAgentId);
      const resolvedBotName =
        selectedBot?.name || routeForm.targetAgentName.trim() || routeForm.targetAgentId.trim();
      const resolvedName =
        routeForm.name.trim() ||
        buildDefaultDwsRouteName(routeForm.triggerSource, resolvedBotName, routeForm.actionMode);

      const payload = {
        name: resolvedName,
        enabled: routeForm.enabled,
        priority: Number(routeForm.priority) || 100,
        triggerSource: routeForm.triggerSource,
        contactAllowlist: splitTokens(routeForm.contactAllowlistText),
        contactBlocklist: splitTokens(routeForm.contactBlocklistText),
        groupAllowlist: splitTokens(routeForm.groupAllowlistText),
        scheduleMode: routeForm.scheduleMode,
        scheduleConfig: {
          weekdays: routeForm.weekdays,
          startTime: routeForm.startTime,
          endTime: routeForm.endTime,
        },
        targetAgentId: routeForm.targetAgentId.trim(),
        targetAgentName: resolvedBotName,
        actionMode: routeForm.actionMode,
        replyPrefix: routeForm.replyPrefix.trim(),
        aiFlagPolicy: routeForm.aiFlagPolicy,
      };
      if (routeForm.id) {
        await dwsReq("PUT", "/routes/" + encodeURIComponent(routeForm.id), payload);
        setNotice({ kind: "ok", text: "托管路由规则「" + payload.name + "」已更新。" });
      } else {
        await dwsReq("POST", "/routes", payload);
        setNotice({ kind: "ok", text: "已新增托管路由规则「" + payload.name + "」。" });
      }
      setShowRouteForm(false);
      setRouteForm(emptyRouteForm(bots[0]));
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "保存路由规则失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleToggleRoute(r: DwsRoute) {
    setBusy(true);
    setNotice(null);
    try {
      await dwsReq("PUT", "/routes/" + encodeURIComponent(r.id), {
        ...r,
        enabled: !r.enabled,
      });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "切换规则状态失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleDeleteRoute(id: string) {
    setBusy(true);
    setNotice(null);
    try {
      await dwsReq("DELETE", "/routes/" + encodeURIComponent(id));
      setConfirmDeleteRouteId(null);
      setNotice({ kind: "ok", text: "已删除该托管路由规则。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "删除规则失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleSendDraft(d: DwsDraft) {
    setBusy(true);
    setNotice(null);
    try {
      const finalReply = (draftEdits[d.id] ?? d.suggestedReply).trim();
      await dwsReq("POST", "/drafts/" + encodeURIComponent(d.id) + "/send", { finalReply });
      setNotice({ kind: "ok", text: "草稿已通过 DWS 带「通过 AI 发送」角标发出，回执已入库去重。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "发送草稿失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleDismissDraft(id: string) {
    setBusy(true);
    setNotice(null);
    try {
      await dwsReq("POST", "/drafts/" + encodeURIComponent(id) + "/dismiss");
      setNotice({ kind: "ok", text: "已忽略该草稿。" });
      await refreshAll();
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "忽略草稿失败" });
    } finally {
      setBusy(false);
    }
  }

  async function handleCopyUrl(urlText: string) {
    try {
      await navigator.clipboard.writeText(urlText);
      setNotice({ kind: "ok", text: "已复制钉钉设备授权链接。" });
    } catch {
      setNotice({ kind: "ok", text: "请手动复制上方授权链接。" });
    }
  }

  const badge = accountStatusBadge(account);
  const schedulePreview = describeDwsSchedule(routeForm.scheduleMode, {
    weekdays: routeForm.weekdays,
    startTime: routeForm.startTime,
    endTime: routeForm.endTime,
  });
  const selectedBotForPreview = bots.find((b) => b.id === routeForm.targetAgentId);
  const autoNamePreview = buildDefaultDwsRouteName(
    routeForm.triggerSource,
    selectedBotForPreview?.name || routeForm.targetAgentName || routeForm.targetAgentId,
    routeForm.actionMode,
  );

  return (
    <div className="cc-dws-stack" data-testid="dws-personal-avatar-panel">
      {notice ? (
        <div className={"cc-banner " + (notice.kind === "ok" ? "cc-banner--ok" : "cc-banner--err")}>
          {notice.text}
        </div>
      ) : null}

      {dwsStatus && !dwsStatus.available ? (
        <div className="cc-dws-degrade" role="status" data-testid="dws-degrade-banner">
          <div className="cc-dws-degrade-title">DWS CLI 当前未就绪（优雅降级模式）</div>
          <div className="cc-dws-degrade-desc">{dwsStatus.message}</div>
        </div>
      ) : null}

      {/* 1. Minimal Personal Avatar Main Card */}
      <section className="cc-card" aria-label="我的个人钉钉 DWS 分身">
        <div className="cc-card-head">
          <div>
            <h2 className="cc-card-title">我的个人钉钉 DWS 分身</h2>
            <div className="cc-card-meta">
              <span className={badge.cls} data-testid="dws-account-status">{badge.label}</span>
              <span className="cc-badge cc-badge--blue">严格仅本人可用 · 管理员不可查看或借用</span>
              {dwsStatus?.available ? (
                <span className="cc-badge cc-badge--green">{formatDwsVersionBadge(dwsStatus.version)}</span>
              ) : null}
              {account?.hasCredentials ? (
                <span className="cc-badge cc-badge--green">凭证已 AES-GCM 加密托管</span>
              ) : null}
              {account?.displayName ? (
                <span className="cc-badge">已绑定：{account.displayName}</span>
              ) : null}
            </div>
          </div>

          <div className="cc-actions">
            <button
              type="button"
              className="cc-btn-primary"
              data-testid="dws-start-login-btn"
              disabled={busy || !dwsStatus?.available}
              onClick={() => void handleStartLogin()}
            >
              {account?.status === "connected" ? "重新扫码授权" : "发起扫码授权"}
            </button>
            {(account?.hasCredentials || account?.status === "connected" || account?.emergencyStopped) ? (
              <>
                {account?.emergencyStopped ? (
                  <button
                    type="button"
                    className="cc-btn-primary"
                    data-testid="dws-resume-btn"
                    disabled={busy}
                    onClick={() => void handleResume()}
                  >
                    恢复托管
                  </button>
                ) : (
                  <button
                    type="button"
                    className="cc-btn-danger"
                    data-testid="dws-emergency-stop-btn"
                    disabled={busy}
                    onClick={() => void handleEmergencyStop()}
                  >
                    一键急停分身
                  </button>
                )}
                <button
                  type="button"
                  className="soft-btn"
                  data-testid="dws-unbind-trigger-btn"
                  disabled={busy}
                  onClick={() => setConfirmUnbind((v) => !v)}
                >
                  解绑并销毁凭证
                </button>
              </>
            ) : null}
          </div>
        </div>

        <div className="dws-guardrail-summary-hint" data-testid="dws-guardrail-hint">
          平台已默认开启防抢话静默（{autoMuteMinutes} 分钟）与连续回复保护（{maxConsecutiveReplies} 轮），并保留官方 AI 标记防死循环。
        </div>

        {confirmUnbind ? (
          <div className="cc-dws-confirm-box" role="alertdialog" aria-label="确认解绑个人分身">
            <div className="cc-dws-confirm-text">
              确认解绑并销毁本人的 DWS 凭证？这将立即停止监听子进程、删除物理隔离双目录并清空加密密文（托管规则会保留以便重新授权后复用）。
            </div>
            <div className="cc-actions">
              <button
                type="button"
                className="cc-btn-danger"
                data-testid="dws-unbind-confirm-btn"
                disabled={busy}
                onClick={() => void handleConfirmUnbind()}
              >
                确认销毁并解绑
              </button>
              <button type="button" className="soft-btn" onClick={() => setConfirmUnbind(false)}>
                取消
              </button>
            </div>
          </div>
        ) : null}

        {loginInfo ? (
          <div className="cc-dws-qr-panel" data-testid="dws-qr-panel">
            <div className="cc-dws-qr-box">
              <QrCodeSvg value={loginInfo.verificationUriComplete || loginInfo.verificationUri} />
            </div>
            <div className="cc-dws-qr-info">
              <div className="cc-dws-qr-title">请使用本人手机钉钉扫描二维码完成设备授权</div>
              <div className="cc-dws-qr-code-row">
                <span>授权码：</span>
                <strong className="cc-dws-user-code">{loginInfo.userCode}</strong>
                <span className="cc-badge cc-badge--amber">
                  剩余 {Math.floor(countdownSec / 60)} 分 {countdownSec % 60} 秒
                </span>
              </div>
              <div className="cc-hint">
                授权链接：{loginInfo.verificationUriComplete || loginInfo.verificationUri}
              </div>
              <div className="cc-actions">
                <button
                  type="button"
                  className="soft-btn"
                  onClick={() => void handleCopyUrl(loginInfo.verificationUriComplete || loginInfo.verificationUri)}
                >
                  复制授权链接
                </button>
                <button
                  type="button"
                  className="cc-btn-primary"
                  disabled={busy}
                  onClick={() => void handleRefreshLoginStatus()}
                >
                  我已完成扫码，刷新状态
                </button>
              </div>
            </div>
          </div>
        ) : null}

        {/* 5 engineering guardrail settings collapsed by default */}
        <details className="dws-advanced-details" data-testid="dws-guardrails-details">
          <summary data-testid="dws-guardrails-summary">高级护栏设置（选填）</summary>
          <div className="dws-advanced-body">
            <div className="cc-form-grid">
              <label className="cc-field">
                <span className="cc-label">本人发言后自动静默（分钟，防抢话）</span>
                <input
                  type="number"
                  className="cc-input"
                  data-testid="dws-auto-mute-input"
                  min={1}
                  max={240}
                  value={autoMuteMinutes}
                  onChange={(e) => setAutoMuteMinutes(Number(e.target.value) || 15)}
                />
              </label>
              <label className="cc-field">
                <span className="cc-label">单会话连续自动回复熔断上限（轮）</span>
                <input
                  type="number"
                  className="cc-input"
                  data-testid="dws-max-replies-input"
                  min={1}
                  max={20}
                  value={maxConsecutiveReplies}
                  onChange={(e) => setMaxConsecutiveReplies(Number(e.target.value) || 3)}
                />
              </label>
              <label className="cc-field cc-field--full">
                <span className="cc-label">熔断兜底转人工话术</span>
                <input
                  type="text"
                  className="cc-input"
                  data-testid="dws-fallback-text-input"
                  value={fallbackHandoffText}
                  onChange={(e) => setFallbackHandoffText(e.target.value)}
                />
              </label>
              <label className="cc-field">
                <span className="cc-label">指定钉钉组织 Profile（多组织员工选填）</span>
                <input
                  type="text"
                  className="cc-input"
                  placeholder="留空则使用默认组织"
                  value={profileName}
                  onChange={(e) => setProfileName(e.target.value)}
                />
              </label>
              <label className="cc-check cc-dws-check-align">
                <input
                  type="checkbox"
                  checked={historyPollEnabled}
                  onChange={(e) => setHistoryPollEnabled(e.target.checked)}
                />
                <span>断线历史兜底轮询（预留开关，默认关闭）</span>
              </label>
              <div className="cc-field cc-field--full dws-self-chat-field">
                <label className="cc-check">
                  <input
                    type="checkbox"
                    data-testid="dws-allow-self-chat-checkbox"
                    checked={allowSelfChatTest}
                    onChange={(e) => setAllowSelfChatTest(e.target.checked)}
                  />
                  <span>允许本人自聊测试（测试专用，测完请关闭）</span>
                </label>
                <p className="dws-self-chat-hint">
                  开启后，本人发出的单聊消息将进入托管路由供单人测试（保留回执、AI 标记、去重与连续回复上限四道防死循环保护）；测完请关闭以恢复他人单聊会话的防抢话静默。
                </p>
              </div>
            </div>
            <div className="cc-actions">
              <button
                type="button"
                className="cc-btn-primary"
                data-testid="dws-save-settings-btn"
                disabled={busy}
                onClick={() => void handleSaveSettings()}
              >
                保存护栏配置
              </button>
            </div>
          </div>
        </details>
      </section>

      {/* 2. Minimal Unified Event Routing Rules Card */}
      <section className="cc-card" aria-label="统一事件托管路由规则">
        <div className="cc-card-head">
          <div>
            <h2 className="cc-card-title">统一事件托管路由（{routes.length}）</h2>
            <p className="cc-subtitle">
              3 步配置：选触发消息 → 选目标 Bot → 选处理方式，即可开启分身托管
            </p>
          </div>
          <button
            type="button"
            className="cc-btn-primary"
            data-testid="dws-new-route-btn"
            onClick={() => {
              setRouteForm(emptyRouteForm(bots[0]));
              setShowRouteForm(true);
            }}
          >
            + 新增托管规则
          </button>
        </div>

        {showRouteForm ? (
          <div className="cc-dws-subcard dws-minimal-form" data-testid="dws-route-form">
            <div className="cc-card-head">
              <h3 className="cc-card-title">{routeForm.id ? "编辑托管规则" : "新增托管规则"}</h3>
              <button type="button" className="soft-btn" onClick={() => setShowRouteForm(false)}>
                收起
              </button>
            </div>

            {/* 3 core questions only */}
            <div className="dws-step-block">
              <span className="cc-label">1. 什么消息交给分身？</span>
              <div className="vsp-freq-row">
                {(
                  [
                    ["o2o_all", "我的钉钉单聊"],
                    ["at_me", "群 @我"],
                    ["both", "单聊 + 群 @我"],
                  ] as const
                ).map(([val, lbl]) => (
                  <button
                    key={val}
                    type="button"
                    data-testid={"dws-trigger-" + val}
                    className={"vsp-pill" + (routeForm.triggerSource === val ? " active" : "")}
                    onClick={() => setRouteForm((f) => ({ ...f, triggerSource: val }))}
                  >
                    {lbl}
                  </button>
                ))}
              </div>
            </div>

            <div className="cc-form-grid">
              <label className="cc-field">
                <span className="cc-label">2. 交给哪个 Bot？</span>
                {bots.length > 0 ? (
                  <select
                    className="cc-select"
                    data-testid="dws-route-bot-select"
                    value={routeForm.targetAgentId}
                    onChange={(e) => {
                      const chosen = bots.find((b) => b.id === e.target.value);
                      setRouteForm((f) => ({
                        ...f,
                        targetAgentId: e.target.value,
                        targetAgentName: chosen?.name || e.target.value,
                      }));
                    }}
                  >
                    <option value="">请选择 Bot…</option>
                    {bots.map((b) => (
                      <option key={b.id} value={b.id}>
                        {b.name}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    type="text"
                    className="cc-input"
                    data-testid="dws-route-bot-input"
                    placeholder="填写目标 Bot ID"
                    value={routeForm.targetAgentId}
                    onChange={(e) =>
                      setRouteForm((f) => ({ ...f, targetAgentId: e.target.value, targetAgentName: e.target.value }))
                    }
                  />
                )}
              </label>

              <label className="cc-field">
                <span className="cc-label">3. 怎么处理？</span>
                <select
                  className="cc-select"
                  data-testid="dws-route-action-select"
                  value={routeForm.actionMode}
                  onChange={(e) => setRouteForm((f) => ({ ...f, actionMode: e.target.value as any }))}
                >
                  <option value="draft_confirm">生成草稿待我确认（推荐）</option>
                  <option value="direct_reply">自动直接回复</option>
                  <option value="summary_only">仅汇总提醒</option>
                </select>
              </label>
            </div>

            {/* All advanced options collapsed by default */}
            <details className="dws-advanced-details" data-testid="dws-route-advanced-details">
              <summary data-testid="dws-route-advanced-summary">更多条件与高级设置（选填）</summary>
              <div className="dws-advanced-body">
                <div className="cc-form-grid">
                  {/* Visual Beijing-time Hosting Schedule Picker */}
                  <div className="cc-field cc-field--full">
                    <span className="cc-label">托管时段（可视化北京时间配置，默认全天候）</span>
                    <div className="vsp-wrap">
                      <div className="vsp-freq-row">
                        {(
                          [
                            ["always", "全天候"],
                            ["off_hours", "仅非工作时间"],
                            ["custom", "自定义北京时间段"],
                          ] as const
                        ).map(([m, lbl]) => (
                          <button
                            key={m}
                            type="button"
                            data-testid={"dws-schedule-mode-" + m}
                            className={"vsp-pill" + (routeForm.scheduleMode === m ? " active" : "")}
                            onClick={() => setRouteForm((f) => ({ ...f, scheduleMode: m }))}
                          >
                            {lbl}
                          </button>
                        ))}
                      </div>

                      {routeForm.scheduleMode === "custom" ? (
                        <>
                          <div className="vsp-freq-row">
                            {WEEKDAY_ITEMS.map((item) => {
                              const active = routeForm.weekdays.includes(item.day);
                              return (
                                <button
                                  key={item.day}
                                  type="button"
                                  className={"vsp-pill" + (active ? " active" : "")}
                                  onClick={() =>
                                    setRouteForm((f) => ({
                                      ...f,
                                      weekdays: active
                                        ? f.weekdays.filter((d) => d !== item.day)
                                        : [...f.weekdays, item.day].sort((a, b) => a - b),
                                    }))
                                  }
                                >
                                  {item.label}
                                </button>
                              );
                            })}
                          </div>
                          <div className="vsp-inline">
                            <span className="cc-label">开始时间</span>
                            <input
                              type="time"
                              className="vsp-time-input"
                              data-testid="dws-schedule-start"
                              value={routeForm.startTime}
                              onChange={(e) => setRouteForm((f) => ({ ...f, startTime: e.target.value }))}
                            />
                            <span className="cc-label">结束时间</span>
                            <input
                              type="time"
                              className="vsp-time-input"
                              data-testid="dws-schedule-end"
                              value={routeForm.endTime}
                              onChange={(e) => setRouteForm((f) => ({ ...f, endTime: e.target.value }))}
                            />
                          </div>
                        </>
                      ) : null}

                      <div className="vsp-summary" data-testid="dws-schedule-summary">
                        生效时段：{schedulePreview}
                      </div>
                    </div>
                  </div>

                  <label className="cc-field">
                    <span className="cc-label">规则名称（留空自动生成）</span>
                    <input
                      type="text"
                      className="cc-input"
                      data-testid="dws-route-name-input"
                      placeholder={autoNamePreview}
                      value={routeForm.name}
                      onChange={(e) => setRouteForm((f) => ({ ...f, name: e.target.value }))}
                    />
                  </label>
                  <label className="cc-field">
                    <span className="cc-label">优先级（数字越小越优先）</span>
                    <input
                      type="number"
                      className="cc-input"
                      value={routeForm.priority}
                      onChange={(e) => setRouteForm((f) => ({ ...f, priority: Number(e.target.value) || 100 }))}
                    />
                  </label>

                  <label className="cc-field">
                    <span className="cc-label">联系人白名单（选填，逗号分隔）</span>
                    <input
                      type="text"
                      className="cc-input"
                      placeholder="留空表示不限联系人"
                      value={routeForm.contactAllowlistText}
                      onChange={(e) => setRouteForm((f) => ({ ...f, contactAllowlistText: e.target.value }))}
                    />
                  </label>
                  <label className="cc-field">
                    <span className="cc-label">联系人黑名单（命中优先排除）</span>
                    <input
                      type="text"
                      className="cc-input"
                      placeholder="例如：重要客户或领导 ID"
                      value={routeForm.contactBlocklistText}
                      onChange={(e) => setRouteForm((f) => ({ ...f, contactBlocklistText: e.target.value }))}
                    />
                  </label>
                  <label className="cc-field cc-field--full">
                    <span className="cc-label">指定群白名单（群 @我 时生效，留空表示所有群）</span>
                    <input
                      type="text"
                      className="cc-input"
                      placeholder="填写群 openConversationId，逗号分隔"
                      value={routeForm.groupAllowlistText}
                      onChange={(e) => setRouteForm((f) => ({ ...f, groupAllowlistText: e.target.value }))}
                    />
                  </label>

                  <label className="cc-field">
                    <span className="cc-label">自定义回复前缀（选填）</span>
                    <input
                      type="text"
                      className="cc-input"
                      placeholder="例如：【AI 分身回复】"
                      value={routeForm.replyPrefix}
                      onChange={(e) => setRouteForm((f) => ({ ...f, replyPrefix: e.target.value }))}
                    />
                  </label>
                  <label className="cc-field">
                    <span className="cc-label">防双 AI 死循环策略（检测到对方 AI 标记时）</span>
                    <select
                      className="cc-select"
                      data-testid="dws-route-aiflag-select"
                      value={routeForm.aiFlagPolicy}
                      onChange={(e) => setRouteForm((f) => ({ ...f, aiFlagPolicy: e.target.value as any }))}
                    >
                      <option value="downgrade_to_draft">自动降级为草稿（推荐）</option>
                      <option value="ignore">直接忽略该消息</option>
                    </select>
                  </label>
                </div>
              </div>
            </details>

            <div className="cc-actions">
              <button
                type="button"
                className="cc-btn-primary"
                data-testid="dws-save-route-btn"
                disabled={busy}
                onClick={() => void handleSaveRoute()}
              >
                {routeForm.id ? "保存规则修改" : "创建托管规则"}
              </button>
              <button type="button" className="soft-btn" onClick={() => setShowRouteForm(false)}>
                取消
              </button>
            </div>
          </div>
        ) : null}

        {loading && routes.length === 0 ? (
          <div className="cc-hint">正在加载托管规则…</div>
        ) : routes.length === 0 ? (
          <div className="cc-hint">
            尚未配置托管规则。点击上方「+ 新增托管规则」，3 步即可开启个人分身。
          </div>
        ) : (
          <div className="cc-dws-list">
            {routes.map((r) => (
              <article key={r.id} className="cc-dws-rule-card" data-testid="dws-route-card">
                <div className="cc-card-head">
                  <div>
                    <div className="cc-dws-rule-title">
                      <span>{r.name}</span>
                      <span className={"cc-badge " + (r.enabled ? "cc-badge--green" : "cc-badge--amber")}>
                        {r.enabled ? "已启用" : "已停用"}
                      </span>
                    </div>
                    <div className="cc-dws-rule-sentence">
                      <strong>当</strong> [{triggerSourceLabel(r.triggerSource)}] + [{describeDwsSchedule(r.scheduleMode, r.scheduleConfig)}]{" "}
                      <strong>→ 交给</strong> [{r.targetAgentName || r.targetAgentId}]{" "}
                      <strong>→ 执行</strong> [{actionModeLabel(r.actionMode, r.replyPrefix)}]
                    </div>
                    {(r.contactAllowlist?.length || r.contactBlocklist?.length || r.aiFlagPolicy === "ignore") ? (
                      <div className="cc-card-meta">
                        {r.contactAllowlist?.length ? (
                          <span className="cc-badge">白名单：{r.contactAllowlist.join("、")}</span>
                        ) : null}
                        {r.contactBlocklist?.length ? (
                          <span className="cc-badge cc-badge--red">黑名单：{r.contactBlocklist.join("、")}</span>
                        ) : null}
                        {r.aiFlagPolicy === "ignore" ? (
                          <span className="cc-badge">AI 标记策略：直接忽略</span>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                  <div className="cc-actions">
                    <button
                      type="button"
                      className="soft-btn"
                      data-testid="dws-toggle-route-btn"
                      disabled={busy}
                      onClick={() => void handleToggleRoute(r)}
                    >
                      {r.enabled ? "停用" : "启用"}
                    </button>
                    <button
                      type="button"
                      className="soft-btn"
                      data-testid="dws-edit-route-btn"
                      disabled={busy}
                      onClick={() => startEditRoute(r)}
                    >
                      编辑
                    </button>
                    {confirmDeleteRouteId === r.id ? (
                      <>
                        <button
                          type="button"
                          className="cc-btn-danger"
                          data-testid="dws-confirm-delete-route-btn"
                          disabled={busy}
                          onClick={() => void handleDeleteRoute(r.id)}
                        >
                          确认删除
                        </button>
                        <button type="button" className="soft-btn" onClick={() => setConfirmDeleteRouteId(null)}>
                          取消
                        </button>
                      </>
                    ) : (
                      <button
                        type="button"
                        className="soft-btn"
                        data-testid="dws-delete-route-btn"
                        disabled={busy}
                        onClick={() => setConfirmDeleteRouteId(r.id)}
                      >
                        删除
                      </button>
                    )}
                  </div>
                </div>
              </article>
            ))}
          </div>
        )}
      </section>

      {/* 3. Drafts & Summary Inbox Card */}
      <section className="cc-card" aria-label="草稿待确认与汇总提醒箱">
        <div className="cc-card-head">
          <div>
            <h2 className="cc-card-title">草稿待确认 & 汇总提醒箱（{drafts.length}）</h2>
            <p className="cc-subtitle">
              待确认草稿与 AI 标记降级消息将汇总于此，确认后带官方「通过 AI 发送」角标发出
            </p>
          </div>
          <div className="vsp-freq-row">
            <button
              type="button"
              className={"vsp-pill" + (draftFilter === "pending" ? " active" : "")}
              onClick={() => setDraftFilter("pending")}
            >
              待处理
            </button>
            <button
              type="button"
              className={"vsp-pill" + (draftFilter === "all" ? " active" : "")}
              onClick={() => setDraftFilter("all")}
            >
              全部记录
            </button>
          </div>
        </div>

        {drafts.length === 0 ? (
          <div className="cc-hint">当前暂无待确认草稿或汇总提醒。</div>
        ) : (
          <div className="cc-dws-list">
            {drafts.map((d) => (
              <article key={d.id} className="cc-dws-rule-card" data-testid="dws-draft-card">
                <div className="cc-card-head">
                  <div className="cc-card-meta">
                    <span className="cc-badge cc-badge--blue">{d.kind === "summary" ? "汇总提醒" : "待确认草稿"}</span>
                    <span className={"cc-badge " + (d.status === "sent" ? "cc-badge--green" : d.status === "pending" ? "cc-badge--amber" : "")}>
                      {d.status === "pending" ? "待处理" : d.status === "sent" ? "已发送" : d.status === "dismissed" ? "已忽略" : "发送失败"}
                    </span>
                    {d.aiSendFlag ? (
                      <span className="cc-badge cc-badge--red">检测到 AI 标记：{d.aiSendFlag}（已防循环降级）</span>
                    ) : null}
                    <span className="cc-badge">来自：{d.senderName || d.senderOpenDingtalkId || "未知联系人"}</span>
                    <span className="cc-hint">{formatBeijingTime(d.createdAt)}</span>
                  </div>
                </div>
                <div className="cc-dws-inbound-quote">原消息：{d.inboundContent}</div>
                {d.status === "pending" && d.kind === "draft" ? (
                  <>
                    <textarea
                      className="cc-textarea"
                      rows={3}
                      value={draftEdits[d.id] ?? d.suggestedReply}
                      onChange={(e) => setDraftEdits((prev) => ({ ...prev, [d.id]: e.target.value }))}
                    />
                    <div className="cc-actions">
                      <button
                        type="button"
                        className="cc-btn-primary"
                        data-testid="dws-send-draft-btn"
                        disabled={busy || !dwsStatus?.available}
                        onClick={() => void handleSendDraft(d)}
                      >
                        确认发送（带 AI 角标）
                      </button>
                      <button
                        type="button"
                        className="soft-btn"
                        data-testid="dws-dismiss-draft-btn"
                        disabled={busy}
                        onClick={() => void handleDismissDraft(d.id)}
                      >
                        忽略
                      </button>
                    </div>
                  </>
                ) : (
                  <>
                    <div className="cc-hint">建议/已发内容：{d.finalReply || d.suggestedReply}</div>
                    {d.status === "pending" ? (
                      <div className="cc-actions">
                        <button
                          type="button"
                          className="soft-btn"
                          data-testid="dws-dismiss-draft-btn"
                          disabled={busy}
                          onClick={() => void handleDismissDraft(d.id)}
                        >
                          标记已读 / 忽略
                        </button>
                      </div>
                    ) : null}
                  </>
                )}
              </article>
            ))}
          </div>
        )}
      </section>

      {/* 4. Collapsible Personal Avatar Audit Logs */}
      <details className="cc-card dws-advanced-details dws-audit-details" data-testid="dws-audit-details">
        <summary className="dws-audit-summary" data-testid="dws-audit-summary">
          <span>个人分身审计日志（最近 {auditLogs.length} 条）</span>
          <span className="cc-hint">按北京时间（UTC+8）留痕 · 仅本人可见</span>
        </summary>
        <div className="dws-advanced-body">
          <div className="cc-card-head">
            <p className="cc-subtitle">全部操作、防环拦截、静默、熔断与急停记录</p>
            <button type="button" className="soft-btn" disabled={busy} onClick={() => void refreshAll()}>
              刷新日志
            </button>
          </div>

          {auditLogs.length === 0 ? (
            <div className="cc-hint">暂无审计记录。</div>
          ) : (
            <div className="cc-dws-audit-table-wrap">
              <table className="cc-dws-audit-table" data-testid="dws-audit-table">
                <thead>
                  <tr>
                    <th>时间（北京时间）</th>
                    <th>事件</th>
                    <th>判定</th>
                    <th>原因 / 会话</th>
                  </tr>
                </thead>
                <tbody>
                  {auditLogs.map((log) => (
                    <tr key={log.id}>
                      <td className="cc-dws-nowrap">{formatBeijingTime(log.createdAt)}</td>
                      <td>{auditEventLabel(log.eventType)}</td>
                      <td>
                        <span className="cc-badge">{log.decision || "—"}</span>
                      </td>
                      <td>
                        {log.reason || "—"}
                        {log.conversationId ? " · 会话 " + log.conversationId : ""}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </details>
    </div>
  );
}
