import { useEffect, useState } from "react";
import { api } from "./api";
import { getEnterpriseRoles, type EnterpriseUserLike } from "./enterpriseRoles";
import { DingTalkProgressFields, type DingTalkProgressValue } from "./components/DingTalkProgressFields";
import { DwsPersonalAvatarPanel } from "./DwsPersonalAvatarPanel";
import "./channel-center.css";

type GroupRouteRow = { openConversationId: string; agentId: string };

type ChannelFormState = {
  channelId: string;
  appKey: string;
  appSecret: string;
  robotCode: string;
  useAppKeyAsRobotCode: boolean;
  defaultAgentId: string;
  allowUnboundDm: boolean;
  allowGroupChat: boolean;
  allowUnboundGroup: boolean;
  allowedGroupIdsText: string;
  groupRoutes: GroupRouteRow[];
  progress: DingTalkProgressValue;
};

type TargetFormState = {
  id: string;
  name: string;
  scope: "public" | "department" | "personal";
  department: string;
  targetType: "webhook" | "app_robot";
  webhookUrl: string;
  webhookSecret: string;
  channelId: string;
  openConversationId: string;
  status: "active" | "disabled";
};

const DEFAULT_PROGRESS: DingTalkProgressValue = {
  progressFeedback: "card",
  showThinkingSummary: true,
  thinkingSummaryMaxChars: 600,
  aiCardTemplateId: "",
  aiCardContentKey: "content",
};

function emptyChannelForm(defaultAgentId = ""): ChannelFormState {
  return {
    channelId: "",
    appKey: "",
    appSecret: "",
    robotCode: "",
    useAppKeyAsRobotCode: false,
    defaultAgentId,
    allowUnboundDm: false,
    allowGroupChat: true,
    allowUnboundGroup: false,
    allowedGroupIdsText: "",
    groupRoutes: [],
    progress: { ...DEFAULT_PROGRESS },
  };
}

function emptyTargetForm(defaultDept = ""): TargetFormState {
  return {
    id: "",
    name: "",
    scope: "public",
    department: defaultDept,
    targetType: "webhook",
    webhookUrl: "",
    webhookSecret: "",
    channelId: "",
    openConversationId: "",
    status: "active",
  };
}

function routesFromMap(raw: any): GroupRouteRow[] {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return [];
  return Object.entries(raw)
    .map(([k, v]) => ({ openConversationId: String(k || "").trim(), agentId: String(v || "").trim() }))
    .filter((r) => r.openConversationId && r.agentId);
}

function routesToMap(rows: GroupRouteRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) {
    const cid = r.openConversationId.trim();
    const aid = r.agentId.trim();
    if (cid && aid) out[cid] = aid;
  }
  return out;
}

function scopeLabel(scope: string): string {
  if (scope === "public") return "全企业公共";
  if (scope === "department") return "部门共享";
  return "个人专属";
}

export function canManageDingtalkTarget(
  user: EnterpriseUserLike | null | undefined,
  target: { scope?: string; ownerUserId?: string; department?: string },
): boolean {
  if (!user) return false;
  const roles = getEnterpriseRoles(user);
  if (roles.includes("admin")) return true;
  const uid = String(user.id || user.user_id || "");
  if (target.scope === "personal") {
    return Boolean(uid && target.ownerUserId && uid === target.ownerUserId);
  }
  if (target.scope === "department" && roles.includes("bot_admin")) {
    const userDept = String(user.department || "").trim();
    const targetDept = String(target.department || "").trim();
    return !targetDept || (Boolean(userDept) && userDept === targetDept);
  }
  return false;
}
export function ChannelCenterView({
  home,
  initialTab = "channels",
  onBack,
}: {
  home: any;
  initialTab?: "channels" | "targets" | "personal";
  onBack?: () => void;
}) {
  const isEnterpriseAdmin = getEnterpriseRoles(home?.user).includes("admin");
  const resolvedInitialTab: "channels" | "targets" | "personal" =
    !isEnterpriseAdmin && initialTab === "channels" ? "personal" : initialTab;
  const [tab, setTab] = useState<"channels" | "targets" | "personal">(resolvedInitialTab);
  const [channels, setChannels] = useState<any[]>([]);
  const [targets, setTargets] = useState<any[]>([]);
  const [loading, setLoading] = useState(false);
  const [notice, setNotice] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  const [editingChannelId, setEditingChannelId] = useState<string | null>(null);
  const [showCreateChannel, setShowCreateChannel] = useState(false);
  const [chForm, setChForm] = useState<ChannelFormState>(() => emptyChannelForm(home?.bots?.[0]?.agent_id || ""));
  const [confirmDeleteCh, setConfirmDeleteCh] = useState("");

  const [showTargetForm, setShowTargetForm] = useState(false);
  const [tForm, setTForm] = useState<TargetFormState>(() => emptyTargetForm(home?.user?.department || ""));
  const [confirmDeleteTarget, setConfirmDeleteTarget] = useState("");
  const [testingTargetId, setTestingTargetId] = useState("");
  const [testReceipt, setTestReceipt] = useState<Record<string, { ok: boolean; text: string }>>({});

  const bots: any[] = home?.bots || [];
  const botNameOf = (agentId: string) =>
    bots.find((b) => b.agent_id === agentId)?.name || agentId || "未指定";

  const isBotPersonalPrivate = (agentId: string) => {
    const found = bots.find((b) => b.agent_id === agentId);
    if (!found) return false;
    const owner = String(found.owner_id || found.ownerId || "");
    return Boolean(owner && !owner.startsWith("namespace:") && found.visibility === "private");
  };

  async function refreshAll() {
    setLoading(true);
    try {
      const [chData, tData] = await Promise.all([
        api.plazaChannels().catch(() => ({ channels: [] })),
        api.dingtalkGroupTargets().catch(() => ({ items: [] })),
      ]);
      setChannels(chData.channels || chData.items || []);
      setTargets(tData.items || []);
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    setTab(!isEnterpriseAdmin && initialTab === "channels" ? "personal" : initialTab);
  }, [initialTab, isEnterpriseAdmin]);

  useEffect(() => {
    void refreshAll();
  }, []);

  function startEditChannel(ch: any) {
    const props = ch.properties || {};
    const ids = Array.isArray(props.allowedGroupIds) ? props.allowedGroupIds.join(", ") : "";
    setEditingChannelId(ch.channel_id);
    setShowCreateChannel(false);
    setChForm({
      channelId: ch.channel_id,
      appKey: "",
      appSecret: "",
      robotCode: "",
      useAppKeyAsRobotCode: false,
      defaultAgentId: ch.default_agent_id || "",
      allowUnboundDm: Boolean(props.allowUnboundDm),
      allowGroupChat: Boolean(props.allowGroupChat),
      allowUnboundGroup: Boolean(props.allowUnboundGroup),
      allowedGroupIdsText: ids,
      groupRoutes: routesFromMap(props.groupBindings),
      progress: {
        progressFeedback: (props.progressFeedback as any) || "card",
        showThinkingSummary: props.showThinkingSummary !== false,
        thinkingSummaryMaxChars: Number(props.thinkingSummaryMaxChars) || 600,
        aiCardTemplateId: String(props.aiCardTemplateId || ""),
        aiCardContentKey: String(props.aiCardContentKey || "content"),
      },
    });
    setNotice(null);
  }

  async function saveChannel() {
    setNotice(null);
    const allowedGroupIds = chForm.allowedGroupIdsText
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    const groupBindings = routesToMap(chForm.groupRoutes);
    const defaultIsPrivate = isBotPersonalPrivate(chForm.defaultAgentId);
    const properties: Record<string, any> = {
      allowUnboundDm: chForm.allowUnboundDm,
      allowGroupChat: chForm.allowGroupChat,
      allowUnboundGroup: defaultIsPrivate ? false : chForm.allowUnboundGroup,
      allowedGroupIds,
      groupBindings,
      progressFeedback: chForm.progress.progressFeedback,
      showThinkingSummary: chForm.progress.showThinkingSummary,
      thinkingSummaryMaxChars: Math.max(100, Math.min(2000, Math.round(chForm.progress.thinkingSummaryMaxChars || 600))),
      aiCardTemplateId: chForm.progress.aiCardTemplateId.trim(),
      aiCardContentKey: chForm.progress.aiCardContentKey.trim() || "content",
    };
    if (chForm.appKey.trim()) properties.appKey = chForm.appKey.trim();
    if (chForm.appSecret && chForm.appSecret !== "********") properties.appSecret = chForm.appSecret;
    if (!chForm.useAppKeyAsRobotCode && chForm.robotCode.trim()) properties.robotCode = chForm.robotCode.trim();

    try {
      if (editingChannelId) {
        await api.patchPlazaChannel(editingChannelId, {
          default_agent_id: chForm.defaultAgentId,
          robot_code_same_as_app_key: chForm.useAppKeyAsRobotCode || undefined,
          properties,
        });
        setEditingChannelId(null);
        setNotice({ kind: "ok", text: `通道 ${editingChannelId} 已保存更新。` });
      } else {
        if (!chForm.appKey.trim() || !chForm.appSecret) {
          setNotice({ kind: "err", text: "新建企业钉钉通道必须填写 App Key 和 App Secret。" });
          return;
        }
        await api.createPlazaChannel({
          channel_id: chForm.channelId.trim() || undefined,
          default_agent_id: chForm.defaultAgentId,
          disabled: true,
          properties,
        });
        setShowCreateChannel(false);
        setChForm(emptyChannelForm(bots[0]?.agent_id || ""));
        setNotice({ kind: "ok", text: "企业钉钉通道已创建（默认停用，核对无误后可启用）。" });
      }
      await refreshAll();
    } catch (error: any) {
      setNotice({ kind: "err", text: error?.message || "保存钉钉通道失败" });
    }
  }

  async function saveTarget() {
    setNotice(null);
    if (!tForm.name.trim()) {
      setNotice({ kind: "err", text: "请填写推群目标名称。" });
      return;
    }
    const payload: Record<string, any> = {
      name: tForm.name.trim(),
      scope: tForm.scope,
      department: tForm.scope === "department" ? tForm.department.trim() : "",
      targetType: tForm.targetType,
      status: tForm.status,
    };
    if (tForm.targetType === "webhook") {
      if (!tForm.id && !tForm.webhookUrl.trim()) {
        setNotice({ kind: "err", text: "请填写钉钉自定义群机器人 Webhook URL（仅允许 https://oapi.dingtalk.com/robot/send）。" });
        return;
      }
      if (tForm.webhookUrl.trim()) payload.webhookUrl = tForm.webhookUrl.trim();
      if (tForm.webhookSecret.trim()) payload.webhookSecret = tForm.webhookSecret.trim();
    } else {
      if (!tForm.channelId.trim() || !tForm.openConversationId.trim()) {
        setNotice({ kind: "err", text: "应用机器人推群目标必须填写关联通道与群会话 openConversationId。" });
        return;
      }
      payload.channelId = tForm.channelId.trim();
      payload.openConversationId = tForm.openConversationId.trim();
    }

    try {
      if (tForm.id) {
        await api.updateDingtalkGroupTarget(tForm.id, payload);
        setNotice({ kind: "ok", text: `推群目标「${tForm.name}」已更新（凭据密文落库，不回显明文）。` });
      } else {
        await api.createDingtalkGroupTarget(payload);
        setNotice({ kind: "ok", text: `推群目标「${tForm.name}」已创建并加密存储。` });
      }
      setShowTargetForm(false);
      setTForm(emptyTargetForm(home?.user?.department || ""));
      await refreshAll();
    } catch (error: any) {
      setNotice({ kind: "err", text: error?.message || "保存推群目标失败" });
    }
  }

  async function runTestPush(target: any) {
    setTestingTargetId(target.id);
    setNotice(null);
    try {
      const res = await api.testDingtalkGroupTarget(target.id);
      const ok = Boolean(res?.ok);
      const d = res?.delivery || {};
      setTestReceipt((prev) => ({
        ...prev,
        [target.id]: {
          ok,
          text: ok
            ? `已送达（HTTP ${d.httpStatus || 200}）· ${new Date().toLocaleTimeString("zh-CN")}`
            : `推送失败：${d.errorMessage || "请检查 Webhook 与加签配置"}`,
        },
      }));
    } catch (error: any) {
      setTestReceipt((prev) => ({
        ...prev,
        [target.id]: { ok: false, text: error?.message || "测试推群失败" },
      }));
    } finally {
      setTestingTargetId("");
    }
  }

  const defaultIsPrivate = isBotPersonalPrivate(chForm.defaultAgentId);

  return (
    <main className="cc-page">
      <div className="cc-container">
        <header className="cc-header">
          <div className="cc-title-group">
            <h1 className="cc-title">通道中心</h1>
            <p className="cc-subtitle">
              统一管理企业钉钉机器人通道、群聊 @Bot 路由映射与跨 Bot 复用的定时简报推群目标
            </p>
          </div>
          <div className="cc-header-actions">
            {onBack ? (
              <button type="button" className="soft-btn" onClick={onBack}>
                返回工作台
              </button>
            ) : null}
            {tab === "channels" && isEnterpriseAdmin ? (
              <button
                type="button"
                className="cc-btn-primary"
                onClick={() => {
                  setEditingChannelId(null);
                  setChForm(emptyChannelForm(bots[0]?.agent_id || ""));
                  setShowCreateChannel((v) => !v);
                }}
              >
                {showCreateChannel ? "收起表单" : "＋ 新增企业钉钉通道"}
              </button>
            ) : tab === "targets" ? (
              <button
                type="button"
                className="cc-btn-primary"
                onClick={() => {
                  setTForm(emptyTargetForm(home?.user?.department || ""));
                  setShowTargetForm((v) => !v);
                }}
              >
                {showTargetForm ? "收起表单" : "＋ 新增钉钉群推送目标"}
              </button>
            ) : null}
          </div>
        </header>

        <div className="cc-tabs" role="tablist" aria-label="通道中心分区">
          <button
            type="button"
            role="tab"
            aria-selected={tab === "channels"}
            className={`cc-tab${tab === "channels" ? " active" : ""}`}
            onClick={() => setTab("channels")}
          >
            企业钉钉机器人通道（{channels.length}）
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "targets"}
            className={`cc-tab${tab === "targets" ? " active" : ""}`}
            onClick={() => setTab("targets")}
          >
            钉钉群推送目标（{targets.length}）
          </button>
          <button
            type="button"
            role="tab"
            data-testid="cc-tab-personal"
            aria-selected={tab === "personal"}
            className={`cc-tab${tab === "personal" ? " active" : ""}`}
            onClick={() => setTab("personal")}
          >
            个人钉钉 DWS 分身
          </button>
        </div>

        {notice ? (
          <div className={`cc-banner ${notice.kind === "ok" ? "cc-banner--ok" : "cc-banner--err"}`}>
            {notice.text}
          </div>
        ) : null}

        {tab === "personal" ? (
          <DwsPersonalAvatarPanel home={home} />
        ) : tab === "channels" ? (
          <>
            {isEnterpriseAdmin && (showCreateChannel || editingChannelId) ? (
              <section className="cc-card" aria-label="编辑企业钉钉通道">
                <div className="cc-card-head">
                  <h2 className="cc-card-title">
                    {editingChannelId ? `编辑通道：${editingChannelId}` : "新增企业钉钉机器人通道"}
                  </h2>
                  <button
                    type="button"
                    className="soft-btn"
                    onClick={() => {
                      setShowCreateChannel(false);
                      setEditingChannelId(null);
                    }}
                  >
                    取消
                  </button>
                </div>

                <div className="cc-form-grid">
                  {!editingChannelId ? (
                    <div className="cc-field">
                      <label>通道 ID（可选，留空自动生成）</label>
                      <input
                        className="cc-input"
                        placeholder="例如 dingtalk-public-live"
                        value={chForm.channelId}
                        onChange={(e) => setChForm((f) => ({ ...f, channelId: e.target.value }))}
                      />
                    </div>
                  ) : null}
                  <div className="cc-field">
                    <label>默认接待 Bot（未命中群路由时回落）</label>
                    <select
                      className="cc-select"
                      value={chForm.defaultAgentId}
                      onChange={(e) => setChForm((f) => ({ ...f, defaultAgentId: e.target.value }))}
                    >
                      <option value="">请选择默认 Bot</option>
                      {bots.map((b) => (
                        <option key={b.agent_id} value={b.agent_id}>
                          {b.name}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="cc-field">
                    <label>App Key{editingChannelId ? "（留空保持不变）" : ""}</label>
                    <input
                      className="cc-input"
                      placeholder={editingChannelId ? "已加密存储，留空则不改" : "输入钉钉应用 App Key"}
                      value={chForm.appKey}
                      onChange={(e) => setChForm((f) => ({ ...f, appKey: e.target.value }))}
                    />
                  </div>
                  <div className="cc-field">
                    <label>App Secret{editingChannelId ? "（留空保持不变）" : ""}</label>
                    <input
                      type="password"
                      autoComplete="new-password"
                      className="cc-input"
                      placeholder={editingChannelId ? "已加密存储，留空则不改" : "输入钉钉应用 App Secret"}
                      value={chForm.appSecret}
                      onChange={(e) => setChForm((f) => ({ ...f, appSecret: e.target.value }))}
                    />
                  </div>
                  <div className="cc-field">
                    <label>Robot Code（留空默认同 App Key）</label>
                    <input
                      className="cc-input"
                      disabled={chForm.useAppKeyAsRobotCode}
                      placeholder={chForm.useAppKeyAsRobotCode ? "将恢复为 App Key" : "可选，留空默认使用 App Key"}
                      value={chForm.useAppKeyAsRobotCode ? "" : chForm.robotCode}
                      onChange={(e) => setChForm((f) => ({ ...f, robotCode: e.target.value }))}
                    />
                  </div>
                  <div className="cc-field">
                    <label>群聊白名单 openConversationId（可选，逗号分隔）</label>
                    <input
                      className="cc-input"
                      placeholder="留空则不限制群；示例：cidA1b2C3, cidX9y8Z7"
                      value={chForm.allowedGroupIdsText}
                      onChange={(e) => setChForm((f) => ({ ...f, allowedGroupIdsText: e.target.value }))}
                    />
                  </div>
                </div>

                <div className="cc-check-row">
                  <label className="cc-check-label">
                    <input
                      type="checkbox"
                      checked={chForm.useAppKeyAsRobotCode}
                      onChange={(e) => setChForm((f) => ({ ...f, useAppKeyAsRobotCode: e.target.checked }))}
                    />
                    使用 App Key 作为 Robot Code
                  </label>
                  <label className="cc-check-label">
                    <input
                      type="checkbox"
                      checked={chForm.allowUnboundDm}
                      onChange={(e) => setChForm((f) => ({ ...f, allowUnboundDm: e.target.checked }))}
                    />
                    允许未绑定私聊（免 /bind）
                  </label>
                  <label className="cc-check-label">
                    <input
                      type="checkbox"
                      checked={chForm.allowGroupChat}
                      onChange={(e) => setChForm((f) => ({ ...f, allowGroupChat: e.target.checked }))}
                    />
                    允许群聊 @Bot
                  </label>
                  <label className={`cc-check-label${defaultIsPrivate ? " is-disabled" : ""}`}>
                    <input
                      type="checkbox"
                      disabled={defaultIsPrivate}
                      checked={defaultIsPrivate ? false : chForm.allowUnboundGroup}
                      onChange={(e) => setChForm((f) => ({ ...f, allowUnboundGroup: e.target.checked }))}
                    />
                    允许未绑定群成员 @Bot（仅公共/组织空间 Bot）
                  </label>
                </div>
                {defaultIsPrivate ? (
                  <div className="cc-hint">
                    安全策略：个人私有 Bot 严禁开启免绑定群聊，仅放行已完成私聊 /bind 的成员。
                  </div>
                ) : null}

                <div className="cc-route-box">
                  <div className="cc-route-head">
                    <div>
                      <strong>按群路由映射（groupBindings）</strong>
                      <div className="cc-hint">指定某个钉钉群 openConversationId 专属路由到特定 Bot；未指定的群自动回落默认 Bot。</div>
                    </div>
                    <button
                      type="button"
                      className="soft-btn"
                      onClick={() =>
                        setChForm((f) => ({
                          ...f,
                          groupRoutes: [...f.groupRoutes, { openConversationId: "", agentId: bots[0]?.agent_id || "" }],
                        }))
                      }
                    >
                      ＋ 添加群路由
                    </button>
                  </div>
                  {chForm.groupRoutes.length === 0 ? (
                    <div className="cc-hint">暂未配置专项群路由，所有允许的群聊均由默认 Bot 接待。</div>
                  ) : (
                    chForm.groupRoutes.map((row, idx) => (
                      <div key={idx} className="cc-route-row">
                        <input
                          className="cc-input"
                          placeholder="钉钉群 openConversationId（如 cidXxx...）"
                          value={row.openConversationId}
                          onChange={(e) =>
                            setChForm((f) => ({
                              ...f,
                              groupRoutes: f.groupRoutes.map((item, i) =>
                                i === idx ? { ...item, openConversationId: e.target.value } : item,
                              ),
                            }))
                          }
                        />
                        <select
                          className="cc-select"
                          value={row.agentId}
                          onChange={(e) =>
                            setChForm((f) => ({
                              ...f,
                              groupRoutes: f.groupRoutes.map((item, i) =>
                                i === idx ? { ...item, agentId: e.target.value } : item,
                              ),
                            }))
                          }
                        >
                          <option value="">选择目标 Bot</option>
                          {bots.map((b) => (
                            <option key={b.agent_id} value={b.agent_id}>
                              {b.name}
                            </option>
                          ))}
                        </select>
                        <button
                          type="button"
                          className="soft-btn danger"
                          onClick={() =>
                            setChForm((f) => ({
                              ...f,
                              groupRoutes: f.groupRoutes.filter((_, i) => i !== idx),
                            }))
                          }
                        >
                          移除
                        </button>
                      </div>
                    ))
                  )}
                </div>

                <DingTalkProgressFields
                  idPrefix={editingChannelId || "cc-new"}
                  value={chForm.progress}
                  onChange={(next) => setChForm((f) => ({ ...f, progress: next }))}
                />

                <div className="cc-actions">
                  <button type="button" className="cc-btn-primary" onClick={saveChannel}>
                    保存通道配置
                  </button>
                </div>
              </section>
            ) : null}

            {loading && channels.length === 0 ? (
              <div className="cc-card"><div className="cc-hint">正在加载企业钉钉通道…</div></div>
            ) : channels.length === 0 ? (
              <div className="cc-card"><div className="cc-hint">暂无已配置的企业钉钉通道，点击右上角「新增企业钉钉通道」开始配置。</div></div>
            ) : (
              channels.map((ch) => {
                const props = ch.properties || {};
                const routes = routesFromMap(props.groupBindings);
                const whitelist: string[] = Array.isArray(props.allowedGroupIds) ? props.allowedGroupIds : [];
                return (
                  <article key={ch.channel_id} className="cc-card">
                    <div className="cc-card-head">
                      <div>
                        <h3 className="cc-card-title">{ch.channel_id}</h3>
                        <div className="cc-card-meta">
                          <span className={`cc-badge ${ch.disabled ? "cc-badge--amber" : "cc-badge--green"}`}>
                            {ch.disabled ? "已停用" : "运行中"}
                          </span>
                          <span className="cc-badge cc-badge--blue">
                            默认 Bot：{botNameOf(ch.default_agent_id)}
                          </span>
                          <span className={`cc-badge ${props.allowGroupChat ? "cc-badge--green" : ""}`}>
                            {props.allowGroupChat ? "群聊 @Bot 已开启" : "群聊 @Bot 未开启"}
                          </span>
                          {props.allowUnboundGroup ? (
                            <span className="cc-badge cc-badge--blue">免绑定群聊</span>
                          ) : null}
                          {whitelist.length > 0 ? (
                            <span className="cc-badge">群白名单 {whitelist.length} 个</span>
                          ) : null}
                          <span className="cc-badge">专项群路由 {routes.length} 条</span>
                        </div>
                      </div>
                      {isEnterpriseAdmin ? (
                      <div className="cc-actions">
                        <button type="button" className="soft-btn" onClick={() => startEditChannel(ch)}>
                          编辑与群路由
                        </button>
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={async () => {
                            try {
                              await api.patchPlazaChannel(ch.channel_id, { disabled: !ch.disabled });
                              await refreshAll();
                            } catch (e: any) {
                              setNotice({ kind: "err", text: e?.message || "切换通道状态失败" });
                            }
                          }}
                        >
                          {ch.disabled ? "启用" : "停用"}
                        </button>
                        {confirmDeleteCh === ch.channel_id ? (
                          <span className="cc-confirm-bar">
                            确认删除？
                            <button
                              type="button"
                              className="soft-btn danger"
                              onClick={async () => {
                                await api.deletePlazaChannel(ch.channel_id);
                                setConfirmDeleteCh("");
                                await refreshAll();
                              }}
                            >
                              确认
                            </button>
                            <button type="button" className="soft-btn" onClick={() => setConfirmDeleteCh("")}>
                              取消
                            </button>
                          </span>
                        ) : (
                          <button type="button" className="soft-btn danger" onClick={() => setConfirmDeleteCh(ch.channel_id)}>
                            删除
                          </button>
                        )}
                      </div>
                      ) : null}
                    </div>

                    {routes.length > 0 ? (
                      <div className="cc-route-box">
                        <div className="cc-hint">当前群路由映射：</div>
                        <div className="sched-target-pills">
                          {routes.map((r) => (
                            <span key={r.openConversationId} className="cc-badge cc-badge--blue">
                              群 {r.openConversationId} → {botNameOf(r.agentId)}
                            </span>
                          ))}
                        </div>
                      </div>
                    ) : null}
                  </article>
                );
              })
            )}
          </>
        ) : (
          <>
            {showTargetForm ? (
              <section className="cc-card" aria-label="编辑钉钉群推送目标">
                <div className="cc-card-head">
                  <h2 className="cc-card-title">{tForm.id ? "编辑钉钉群推送目标" : "新增钉钉群推送目标"}</h2>
                  <button type="button" className="soft-btn" onClick={() => setShowTargetForm(false)}>
                    取消
                  </button>
                </div>

                <div className="cc-form-grid">
                  <div className="cc-field">
                    <label>目标名称</label>
                    <input
                      className="cc-input"
                      placeholder="例如：华大研究院研发早报群"
                      value={tForm.name}
                      onChange={(e) => setTForm((f) => ({ ...f, name: e.target.value }))}
                    />
                  </div>
                  <div className="cc-field">
                    <label>可见范围</label>
                    <select
                      className="cc-select"
                      value={tForm.scope}
                      onChange={(e) => setTForm((f) => ({ ...f, scope: e.target.value as any }))}
                    >
                      <option value="public">全企业公共（仅超管）</option>
                      <option value="department">部门共享</option>
                      <option value="personal">个人专属</option>
                    </select>
                  </div>
                  {tForm.scope === "department" ? (
                    <div className="cc-field">
                      <label>所属部门</label>
                      <input
                        className="cc-input"
                        placeholder="输入部门名称"
                        value={tForm.department}
                        onChange={(e) => setTForm((f) => ({ ...f, department: e.target.value }))}
                      />
                    </div>
                  ) : null}
                  <div className="cc-field">
                    <label>推送方式</label>
                    <select
                      className="cc-select"
                      value={tForm.targetType}
                      onChange={(e) => setTForm((f) => ({ ...f, targetType: e.target.value as any }))}
                    >
                      <option value="webhook">自定义群机器人 Webhook（推荐，支持加签）</option>
                      <option value="app_robot">企业应用机器人（按 openConversationId）</option>
                    </select>
                  </div>

                  {tForm.targetType === "webhook" ? (
                    <>
                      <div className="cc-field cc-field--full">
                        <label>Webhook URL（安全校验：仅允许 https://oapi.dingtalk.com/robot/send）</label>
                        <input
                          type="password"
                          autoComplete="new-password"
                          className="cc-input"
                          placeholder={tForm.id ? "已 AES-GCM 加密存储，留空保持不变" : "https://oapi.dingtalk.com/robot/send?access_token=..."}
                          value={tForm.webhookUrl}
                          onChange={(e) => setTForm((f) => ({ ...f, webhookUrl: e.target.value }))}
                        />
                      </div>
                      <div className="cc-field cc-field--full">
                        <label>加签 Secret（可选，HMAC-SHA256 密文存储永不回显）</label>
                        <input
                          type="password"
                          autoComplete="new-password"
                          className="cc-input"
                          placeholder={tForm.id ? "已加密存储，留空保持不变" : "SEC..."}
                          value={tForm.webhookSecret}
                          onChange={(e) => setTForm((f) => ({ ...f, webhookSecret: e.target.value }))}
                        />
                      </div>
                    </>
                  ) : (
                    <>
                      <div className="cc-field">
                        <label>关联企业钉钉通道</label>
                        <select
                          className="cc-select"
                          value={tForm.channelId}
                          onChange={(e) => setTForm((f) => ({ ...f, channelId: e.target.value }))}
                        >
                          <option value="">请选择通道</option>
                          {channels.map((ch) => (
                            <option key={ch.channel_id} value={ch.channel_id}>
                              {ch.channel_id}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div className="cc-field">
                        <label>群会话 openConversationId</label>
                        <input
                          className="cc-input"
                          placeholder="cidXxx..."
                          value={tForm.openConversationId}
                          onChange={(e) => setTForm((f) => ({ ...f, openConversationId: e.target.value }))}
                        />
                      </div>
                    </>
                  )}
                </div>

                <div className="cc-actions">
                  <button type="button" className="cc-btn-primary" onClick={saveTarget}>
                    加密保存推群目标
                  </button>
                </div>
              </section>
            ) : null}

            {targets.length === 0 ? (
              <div className="cc-card">
                <div className="cc-hint">
                  暂无钉钉群推送目标。新增后，所有 Bot 的定时任务均可直接勾选复用，实现定时简报自动推群。
                </div>
              </div>
            ) : (
              targets.map((t) => {
                const receipt = testReceipt[t.id];
                return (
                  <article key={t.id} className="cc-card">
                    <div className="cc-card-head">
                      <div>
                        <h3 className="cc-card-title">{t.name}</h3>
                        <div className="cc-card-meta">
                          <span className="cc-badge cc-badge--blue">{scopeLabel(t.scope)}</span>
                          {t.department ? <span className="cc-badge">{t.department}</span> : null}
                          <span className="cc-badge">
                            {t.targetType === "webhook" ? "自定义 Webhook" : "企业应用机器人"}
                          </span>
                          <span className={`cc-badge ${t.status === "active" ? "cc-badge--green" : "cc-badge--amber"}`}>
                            {t.status === "active" ? "已启用" : "已停用"}
                          </span>
                          {t.targetType === "webhook" && t.hasWebhook ? (
                            <span className="cc-badge cc-badge--green">Webhook 已加密配置</span>
                          ) : null}
                          {t.targetType === "webhook" && t.hasSecret ? (
                            <span className="cc-badge cc-badge--green">HMAC 加签已加密配置</span>
                          ) : null}
                          {t.targetType === "app_robot" ? (
                            <span className="cc-badge">
                              通道 {t.channelId} · 群 {t.openConversationId}
                            </span>
                          ) : null}
                        </div>
                      </div>
                      <div className="cc-actions">
                        <button
                          type="button"
                          className="cc-btn-primary"
                          disabled={testingTargetId === t.id || t.status !== "active"}
                          onClick={() => void runTestPush(t)}
                        >
                          {testingTargetId === t.id ? "推送中…" : "测试推群"}
                        </button>
                        {canManageDingtalkTarget(home?.user, t) ? (
                          <>
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={() => {
                            setTForm({
                              id: t.id,
                              name: t.name,
                              scope: t.scope,
                              department: t.department || "",
                              targetType: t.targetType,
                              webhookUrl: "",
                              webhookSecret: "",
                              channelId: t.channelId || "",
                              openConversationId: t.openConversationId || "",
                              status: t.status,
                            });
                            setShowTargetForm(true);
                          }}
                        >
                          编辑
                        </button>
                        <button
                          type="button"
                          className="soft-btn"
                          onClick={async () => {
                            await api.updateDingtalkGroupTarget(t.id, {
                              status: t.status === "active" ? "disabled" : "active",
                            });
                            await refreshAll();
                          }}
                        >
                          {t.status === "active" ? "停用" : "启用"}
                        </button>
                        {confirmDeleteTarget === t.id ? (
                          <span className="cc-confirm-bar">
                            确认删除？
                            <button
                              type="button"
                              className="soft-btn danger"
                              onClick={async () => {
                                await api.deleteDingtalkGroupTarget(t.id);
                                setConfirmDeleteTarget("");
                                await refreshAll();
                              }}
                            >
                              确认
                            </button>
                            <button type="button" className="soft-btn" onClick={() => setConfirmDeleteTarget("")}>
                              取消
                            </button>
                          </span>
                        ) : (
                          <button type="button" className="soft-btn danger" onClick={() => setConfirmDeleteTarget(t.id)}>
                            删除
                          </button>
                        )}
                          </>
                        ) : null}
                      </div>
                    </div>
                    {receipt ? (
                      <div className={`cc-banner ${receipt.ok ? "cc-banner--ok" : "cc-banner--err"}`}>
                        测试推群回执：{receipt.text}
                      </div>
                    ) : null}
                  </article>
                );
              })
            )}
          </>
        )}
      </div>
    </main>
  );
}
