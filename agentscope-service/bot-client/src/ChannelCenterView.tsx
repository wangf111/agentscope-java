import { useEffect, useState } from "react";
import { api, getToken } from "./api";
import { getEnterpriseRoles, type EnterpriseUserLike } from "./enterpriseRoles";
import { type DingTalkProgressValue } from "./components/DingTalkProgressFields";
import { DwsPersonalAvatarPanel } from "./DwsPersonalAvatarPanel";
import {
  ChannelEditorModal,
  type ChannelFormState,
  type GroupRouteRow,
} from "./ChannelEditorModal";
import { channelNoticeHost } from "./channelNotice";
import {
  CHANNEL_CENTER_HINTS,
  CHANNEL_CENTER_TABS,
  channelAskSummary,
  channelStatusLabel,
} from "./channelCenterCopy";
import "./channel-center.css";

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
  showThinkingSummary: false,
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
    useAppKeyAsRobotCode: true,
    defaultAgentId,
    allowUnboundDm: false,
    allowGroupChat: true,
    allowUnboundGroup: false,
    autoAnswerFromKnowledge: false,
    autoAnswerGroups: [],
    autoAnswerBotName: "",
    dataScopeMode: "caller",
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
  if (scope === "public") return "全企业可用";
  if (scope === "department") return "本部门可用";
  return "仅自己可用";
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
  const [savingChannel, setSavingChannel] = useState(false);

  const [showTargetForm, setShowTargetForm] = useState(false);
  const [showTargetAdvanced, setShowTargetAdvanced] = useState(false);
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
      setChannels(chData.channels || ("items" in chData ? chData.items : []) || []);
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

  async function startEditChannel(ch: any) {
    let detail = ch;
    try {
      const fetched = await api.getPlazaChannel(ch.channel_id);
      if (fetched) detail = { ...ch, ...fetched, channel_id: ch.channel_id };
    } catch {
      detail = ch;
    }
    const props = detail.properties || {};
    const ids = Array.isArray(props.allowedGroupIds) ? props.allowedGroupIds.join(", ") : "";
    setEditingChannelId(ch.channel_id);
    setShowCreateChannel(true);
    setChForm({
      channelId: ch.channel_id,
      appKey: "",
      appSecret: "",
      robotCode: "",
      useAppKeyAsRobotCode: false,
      defaultAgentId: detail.default_agent_id || detail.defaultAgentId || ch.default_agent_id || "",
      allowUnboundDm: Boolean(props.allowUnboundDm),
      allowGroupChat: Boolean(props.allowGroupChat),
      allowUnboundGroup: Boolean(props.allowUnboundGroup),
      autoAnswerFromKnowledge: Boolean(props.autoAnswerFromKnowledge),
      autoAnswerGroups: Array.isArray(props.autoAnswerGroups)
        ? props.autoAnswerGroups
            .map((item: any) => ({
              conversationId: String(item?.conversationId || item || "").trim(),
              name: String(item?.name || item?.conversationId || item || "").trim(),
            }))
            .filter((item: { conversationId: string }) => item.conversationId)
        : [],
      autoAnswerBotName: String(props.autoAnswerBotName || ""),
      dataScopeMode: props.dataScopeMode === "shared" || props.dataScopeMode === "caller" ? props.dataScopeMode : "",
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
    if (chForm.autoAnswerFromKnowledge) {
      try {
        const token = getToken();
        const res = await fetch("/api/plaza/dws-avatar/account", {
          headers: { Accept: "application/json", ...(token ? { Authorization: "Bearer " + token } : {}) },
        });
        const data = await res.json().catch(() => ({}));
        const connected = data?.account?.status === "connected" && !data?.account?.emergencyStopped;
        if (!connected) {
          setNotice({ kind: "err", text: "开启免 @ 提问前，请先连接你的钉钉。" });
          return;
        }
      } catch {
        setNotice({ kind: "err", text: "无法确认钉钉连接状态，请稍后重试。" });
        return;
      }
      if (!chForm.autoAnswerBotName.trim()) {
        setNotice({ kind: "err", text: "请填写群里看到的机器人名字。" });
        return;
      }
      if (!chForm.autoAnswerGroups.length) {
        setNotice({ kind: "err", text: "请至少选择一个要监听的群。" });
        return;
      }
    }
    const properties: Record<string, any> = {
      allowUnboundDm: chForm.allowUnboundDm,
      allowGroupChat: chForm.allowGroupChat,
      allowUnboundGroup: defaultIsPrivate ? false : chForm.allowUnboundGroup,
      autoAnswerFromKnowledge: chForm.autoAnswerFromKnowledge,
      autoAnswerGroups: chForm.autoAnswerGroups,
      autoAnswerBotName: chForm.autoAnswerBotName.trim(),
      allowedGroupIds,
      groupBindings,
      ...(chForm.dataScopeMode ? { dataScopeMode: chForm.dataScopeMode } : {}),
      progressFeedback: chForm.progress.progressFeedback,
      showThinkingSummary: chForm.progress.showThinkingSummary,
      thinkingSummaryMaxChars: Math.max(100, Math.min(2000, Math.round(chForm.progress.thinkingSummaryMaxChars || 600))),
      aiCardTemplateId: chForm.progress.aiCardTemplateId.trim(),
      aiCardContentKey: chForm.progress.aiCardContentKey.trim() || "content",
    };
    if (chForm.appKey.trim()) properties.appKey = chForm.appKey.trim();
    if (chForm.appSecret && chForm.appSecret !== "********") properties.appSecret = chForm.appSecret;
    if (!chForm.useAppKeyAsRobotCode && chForm.robotCode.trim()) properties.robotCode = chForm.robotCode.trim();

    setSavingChannel(true);
    try {
      if (editingChannelId) {
        await api.patchPlazaChannel(editingChannelId, {
          default_agent_id: chForm.defaultAgentId,
          robot_code_same_as_app_key: chForm.useAppKeyAsRobotCode || undefined,
          properties,
        });
        setEditingChannelId(null);
        setShowCreateChannel(false);
        setNotice({ kind: "ok", text: `${botNameOf(chForm.defaultAgentId)} 的接待设置已保存。` });
      } else {
        if (!chForm.defaultAgentId.trim() || !chForm.appKey.trim() || !chForm.appSecret) {
          setNotice({ kind: "err", text: "请选择 Bot，并填写钉钉应用的 App Key 和 App Secret。" });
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
        setNotice({ kind: "ok", text: "机器人已接入。核对无误后，点「开始接待」即可启用。" });
      }
      await refreshAll();
    } catch (error: any) {
      setNotice({ kind: "err", text: error?.message || "保存失败，请稍后重试。" });
    } finally {
      setSavingChannel(false);
    }
  }

  async function saveTarget() {
    setNotice(null);
    if (!tForm.name.trim()) {
      setNotice({ kind: "err", text: "请填写这个群的名字。" });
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
        setNotice({ kind: "err", text: "请粘贴钉钉群机器人的 Webhook 地址。" });
        return;
      }
      if (tForm.webhookUrl.trim()) payload.webhookUrl = tForm.webhookUrl.trim();
      if (tForm.webhookSecret.trim()) payload.webhookSecret = tForm.webhookSecret.trim();
    } else {
      if (!tForm.channelId.trim() || !tForm.openConversationId.trim()) {
        setNotice({ kind: "err", text: "请选择已接入的机器人，并填写群会话编号。" });
        return;
      }
      payload.channelId = tForm.channelId.trim();
      payload.openConversationId = tForm.openConversationId.trim();
    }

    try {
      if (tForm.id) {
        await api.updateDingtalkGroupTarget(tForm.id, payload);
        setNotice({ kind: "ok", text: `「${tForm.name}」已更新。` });
      } else {
        await api.createDingtalkGroupTarget(payload);
        setNotice({ kind: "ok", text: `「${tForm.name}」已添加。可以先发一条测试看看。` });
      }
      setShowTargetForm(false);
      setShowTargetAdvanced(false);
      setTForm(emptyTargetForm(home?.user?.department || ""));
      await refreshAll();
    } catch (error: any) {
      setNotice({ kind: "err", text: error?.message || "保存推群失败。" });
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
            ? `已发到群里 · ${new Date().toLocaleTimeString("zh-CN")}`
            : `没有发出去：${d.errorMessage || "请检查 Webhook 和加签是否正确"}`,
        },
      }));
    } catch (error: any) {
      setTestReceipt((prev) => ({
        ...prev,
        [target.id]: { ok: false, text: error?.message || "测试发送失败" },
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
            <p className="cc-subtitle">把机器人接到钉钉、准备推送的群，或让分身帮你看消息。</p>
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
                  setNotice(null);
                  setShowCreateChannel(true);
                }}
              >
                接入机器人
              </button>
            ) : tab === "targets" ? (
              <button
                type="button"
                className="cc-btn-primary"
                onClick={() => {
                  setTForm(emptyTargetForm(home?.user?.department || ""));
                  setShowTargetAdvanced(false);
                  setShowTargetForm((v) => !v);
                }}
              >
                {showTargetForm ? "收起" : "添加推群"}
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
            {CHANNEL_CENTER_TABS.channels}
            {channels.length ? `（${channels.length}）` : ""}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "targets"}
            className={`cc-tab${tab === "targets" ? " active" : ""}`}
            onClick={() => setTab("targets")}
          >
            {CHANNEL_CENTER_TABS.targets}
            {targets.length ? `（${targets.length}）` : ""}
          </button>
          <button
            type="button"
            role="tab"
            data-testid="cc-tab-personal"
            aria-selected={tab === "personal"}
            className={`cc-tab${tab === "personal" ? " active" : ""}`}
            onClick={() => setTab("personal")}
          >
            {CHANNEL_CENTER_TABS.personal}
          </button>
        </div>

        <p className="cc-tab-hint">{CHANNEL_CENTER_HINTS[tab]}</p>

        {channelNoticeHost(isEnterpriseAdmin && (showCreateChannel || Boolean(editingChannelId)), notice) === "page" ? (
          <div className={`cc-banner ${notice?.kind === "ok" ? "cc-banner--ok" : "cc-banner--err"}`}>
            {notice?.text}
          </div>
        ) : null}

        {tab === "personal" ? (
          <DwsPersonalAvatarPanel home={home} />
        ) : tab === "channels" ? (
          <>
            <ChannelEditorModal
              open={isEnterpriseAdmin && (showCreateChannel || Boolean(editingChannelId))}
              editingChannelId={editingChannelId}
              form={chForm}
              bots={bots}
              defaultIsPrivate={defaultIsPrivate}
              saving={savingChannel}
              notice={
                channelNoticeHost(true, notice) === "modal"
                  ? notice
                  : null
              }
              onChange={setChForm}
              onNotice={setNotice}
              onClose={() => {
                if (savingChannel) return;
                setShowCreateChannel(false);
                setEditingChannelId(null);
                setNotice(null);
              }}
              onSave={saveChannel}
            />

            {loading && channels.length === 0 ? (
              <div className="cc-card"><div className="cc-hint">正在加载已接入的机器人…</div></div>
            ) : channels.length === 0 ? (
              <div className="cc-empty">
                <strong>还没有接入钉钉机器人</strong>
                <p>点右上角「接入机器人」，按三步选 Bot、填钉钉凭证、选接待方式。</p>
              </div>
            ) : (
              channels.map((ch) => {
                const props = ch.properties || {};
                const botName = botNameOf(ch.default_agent_id);
                return (
                  <article key={ch.channel_id} className="cc-card">
                    <div className="cc-card-head">
                      <div>
                        <h3 className="cc-card-title">{botName}</h3>
                        <p className="cc-card-lead">
                          {channelStatusLabel(Boolean(ch.disabled))}
                          {" · "}
                          {channelAskSummary(props)}
                        </p>
                      </div>
                      {isEnterpriseAdmin ? (
                      <div className="cc-actions">
                        <button type="button" className="cc-btn-primary" onClick={() => startEditChannel(ch)}>
                          设置
                        </button>
                        <details className="cc-more">
                          <summary>更多</summary>
                          <div className="cc-more-menu">
                            <button
                              type="button"
                              className="soft-btn"
                              onClick={async () => {
                                try {
                                  await api.patchPlazaChannel(ch.channel_id, { disabled: !ch.disabled });
                                  await refreshAll();
                                } catch (e: any) {
                                  setNotice({ kind: "err", text: e?.message || "切换接待状态失败" });
                                }
                              }}
                            >
                              {ch.disabled ? "开始接待" : "暂停接待"}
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
                        </details>
                      </div>
                      ) : null}
                    </div>
                  </article>
                );
              })
            )}
          </>
        ) : (
          <>
            {showTargetForm ? (
              <section className="cc-card" aria-label="添加推群">
                <div className="cc-card-head">
                  <h2 className="cc-card-title">{tForm.id ? "编辑推群" : "添加推群"}</h2>
                  <button type="button" className="soft-btn" onClick={() => setShowTargetForm(false)}>
                    取消
                  </button>
                </div>

                <div className="cc-form-grid">
                  <div className="cc-field">
                    <label>这个群叫什么</label>
                    <input
                      className="cc-input"
                      placeholder="例如：研发早报群"
                      value={tForm.name}
                      onChange={(e) => setTForm((f) => ({ ...f, name: e.target.value }))}
                    />
                  </div>
                  <div className="cc-field">
                    <label>谁能用</label>
                    <select
                      className="cc-select"
                      value={tForm.scope}
                      onChange={(e) => setTForm((f) => ({ ...f, scope: e.target.value as any }))}
                    >
                      <option value="public">全企业可用（仅管理员）</option>
                      <option value="department">本部门可用</option>
                      <option value="personal">仅自己可用</option>
                    </select>
                  </div>
                  {tForm.scope === "department" ? (
                    <div className="cc-field">
                      <label>部门名称</label>
                      <input
                        className="cc-input"
                        placeholder="输入部门名称"
                        value={tForm.department}
                        onChange={(e) => setTForm((f) => ({ ...f, department: e.target.value }))}
                      />
                    </div>
                  ) : null}

                  {tForm.targetType === "webhook" ? (
                    <>
                      <div className="cc-field cc-field--full">
                        <label>粘贴群机器人 Webhook</label>
                        <input
                          type="password"
                          autoComplete="new-password"
                          className="cc-input"
                          placeholder={tForm.id ? "已保存，留空则不改" : "在钉钉群设置里复制机器人 Webhook"}
                          value={tForm.webhookUrl}
                          onChange={(e) => setTForm((f) => ({ ...f, webhookUrl: e.target.value }))}
                        />
                      </div>
                      <div className="cc-field cc-field--full">
                        <label>加签密码（选填）</label>
                        <input
                          type="password"
                          autoComplete="new-password"
                          className="cc-input"
                          placeholder={tForm.id ? "已保存，留空则不改" : "如果群机器人开启了加签，把 SEC 开头的密码贴进来"}
                          value={tForm.webhookSecret}
                          onChange={(e) => setTForm((f) => ({ ...f, webhookSecret: e.target.value }))}
                        />
                      </div>
                    </>
                  ) : (
                    <>
                      <div className="cc-field">
                        <label>用哪个已接入的机器人</label>
                        <select
                          className="cc-select"
                          value={tForm.channelId}
                          onChange={(e) => setTForm((f) => ({ ...f, channelId: e.target.value }))}
                        >
                          <option value="">请选择</option>
                          {channels.map((ch) => (
                            <option key={ch.channel_id} value={ch.channel_id}>
                              {botNameOf(ch.default_agent_id)}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div className="cc-field">
                        <label>群会话编号</label>
                        <input
                          className="cc-input"
                          placeholder="找不到群名时再填这个编号"
                          value={tForm.openConversationId}
                          onChange={(e) => setTForm((f) => ({ ...f, openConversationId: e.target.value }))}
                        />
                      </div>
                    </>
                  )}
                </div>

                <button
                  type="button"
                  className="cc-more-toggle"
                  onClick={() => setShowTargetAdvanced((v) => !v)}
                >
                  {showTargetAdvanced ? "收起其他推送方式" : "其他推送方式"}
                </button>
                {showTargetAdvanced ? (
                  <div className="cc-field">
                    <label>推送方式</label>
                    <select
                      className="cc-select"
                      value={tForm.targetType}
                      onChange={(e) => setTForm((f) => ({ ...f, targetType: e.target.value as any }))}
                    >
                      <option value="webhook">群自定义机器人（推荐）</option>
                      <option value="app_robot">企业应用机器人</option>
                    </select>
                  </div>
                ) : null}

                <div className="cc-actions">
                  <button type="button" className="cc-btn-primary" onClick={saveTarget}>
                    保存
                  </button>
                </div>
              </section>
            ) : null}

            {targets.length === 0 ? (
              <div className="cc-empty">
                <strong>还没有推群</strong>
                <p>添加后，Bot 的定时任务就能把简报发到这个群。</p>
              </div>
            ) : (
              targets.map((t) => {
                const receipt = testReceipt[t.id];
                return (
                  <article key={t.id} className="cc-card">
                    <div className="cc-card-head">
                      <div>
                        <h3 className="cc-card-title">{t.name}</h3>
                        <p className="cc-card-lead">
                          {t.status === "active" ? "可用" : "已停用"}
                          {" · "}
                          {scopeLabel(t.scope)}
                          {t.department ? ` · ${t.department}` : ""}
                        </p>
                      </div>
                      <div className="cc-actions">
                        <button
                          type="button"
                          className="cc-btn-primary"
                          disabled={testingTargetId === t.id || t.status !== "active"}
                          onClick={() => void runTestPush(t)}
                        >
                          {testingTargetId === t.id ? "发送中…" : "发一条测试"}
                        </button>
                        {canManageDingtalkTarget(home?.user, t) ? (
                          <details className="cc-more">
                            <summary>更多</summary>
                            <div className="cc-more-menu">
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
                                  setShowTargetAdvanced(t.targetType === "app_robot");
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
                            </div>
                          </details>
                        ) : null}
                      </div>
                    </div>
                    {receipt ? (
                      <div className={`cc-banner ${receipt.ok ? "cc-banner--ok" : "cc-banner--err"}`}>
                        {receipt.text}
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
