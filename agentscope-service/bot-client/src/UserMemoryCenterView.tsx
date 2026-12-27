import { useCallback, useEffect, useMemo, useState } from "react";
import { api } from "./api";

type AutoMemoryMode = "auto" | "confirm" | "off";
type FactCategory = "profile" | "behavior" | "project";
type FilterTab = "all" | FactCategory | "bots";

type UserMemoryProfile = {
  user_id: string;
  global_enabled: boolean;
  auto_memory_mode: AutoMemoryMode;
  role_title: string;
  reply_style: string;
  reply_style_custom: string;
  custom_rules: string;
  created_at: number;
  updated_at: number;
};

type UserMemoryFact = {
  id: string;
  user_id: string;
  category: FactCategory;
  fact: string;
  previous_fact: string;
  source: "auto" | "manual";
  last_action: "created" | "updated";
  last_session_id: string;
  last_agent_id: string;
  notice_dismissed: boolean;
  created_at: number;
  updated_at: number;
};

type UserSuggestion = {
  id: string;
  user_id: string;
  scope: "profile" | "behavior" | "project" | "bot_private";
  agent_id: string;
  target_path: string;
  title: string;
  content: string;
  source_excerpt: string;
  status: string;
  created_at: number;
  updated_at: number;
};

type BotMemoryItem = {
  memory_id: string;
  store_id: string;
  path: string;
  content: string;
  head_version: number;
  created_at: number;
  updated_at: number;
};

type BotMemoryOverview = {
  agent_id: string;
  bot_name: string;
  enabled: boolean;
  store_id: string;
  updated_at: number;
  item_count: number;
  items: BotMemoryItem[];
};

function formatBeijingDateTime(ms?: number | null): string {
  if (!ms || ms <= 0) return "";
  try {
    const formatted = new Intl.DateTimeFormat("zh-CN", {
      timeZone: "Asia/Shanghai",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    }).format(new Date(ms));
    return `${formatted} (北京时间)`;
  } catch {
    return "北京时间";
  }
}

function categoryLabel(cat: string): string {
  if (cat === "profile") return "关于我";
  if (cat === "behavior") return "偏好与规矩";
  if (cat === "project") return "项目与决策";
  return "Bot 专属";
}

function categoryTagClass(cat: string): string {
  if (cat === "profile") return "um-tag um-tag-profile";
  if (cat === "behavior") return "um-tag um-tag-behavior";
  if (cat === "project") return "um-tag um-tag-project";
  return "um-tag um-tag-blue";
}

export function UserMemoryCenterView({ onBack }: { onBack: () => void }) {
  const [loading, setLoading] = useState(true);
  const [notice, setNotice] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  const [profile, setProfile] = useState<UserMemoryProfile>({
    user_id: "",
    global_enabled: true,
    auto_memory_mode: "auto",
    role_title: "",
    reply_style: "concise",
    reply_style_custom: "",
    custom_rules: "",
    created_at: 0,
    updated_at: 0,
  });
  const [facts, setFacts] = useState<UserMemoryFact[]>([]);
  const [suggestions, setSuggestions] = useState<UserSuggestion[]>([]);
  const [botMemories, setBotMemories] = useState<BotMemoryOverview[]>([]);

  const [activeTab, setActiveTab] = useState<FilterTab>("all");
  const [searchQuery, setSearchQuery] = useState("");

  // Compact 1-line quick add (hidden until user clicks "+ 补一条")
  const [addOpen, setAddOpen] = useState(false);
  const [newCategory, setNewCategory] = useState<FactCategory>("behavior");
  const [newFactText, setNewFactText] = useState("");
  const [savingNew, setSavingNew] = useState(false);

  // Inline edit / delete state for facts
  const [editingFactId, setEditingFactId] = useState("");
  const [editFactCategory, setEditFactCategory] = useState<FactCategory>("behavior");
  const [editFactText, setEditFactText] = useState("");
  const [confirmDeleteFactId, setConfirmDeleteFactId] = useState("");

  // In-page delete confirmation for bot memory item
  const [confirmDeleteBotMem, setConfirmDeleteBotMem] = useState<{ agentId: string; path: string } | null>(null);
  const [busyId, setBusyId] = useState("");

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [bundle, botsRes] = await Promise.all([
        api.userMemory(),
        api.listUserBotMemories(),
      ]);
      if (bundle?.profile) setProfile(bundle.profile);
      setFacts(Array.isArray(bundle?.facts) ? bundle.facts : []);
      setSuggestions(Array.isArray(bundle?.suggestions) ? bundle.suggestions : []);
      setBotMemories(Array.isArray(botsRes?.bots) ? botsRes.bots : []);
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "加载个人记忆失败" });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const patchTopControl = async (patch: Partial<UserMemoryProfile>, okText: string) => {
    setNotice(null);
    const prev = profile;
    setProfile((cur) => ({ ...cur, ...patch }));
    try {
      const res = await api.updateUserMemoryProfile(patch);
      if (res?.profile) {
        setProfile((cur) => ({
          ...cur,
          global_enabled: res.profile.global_enabled,
          auto_memory_mode: res.profile.auto_memory_mode,
          updated_at: res.profile.updated_at,
        }));
      }
      setNotice({ kind: "ok", text: okText });
    } catch (err: any) {
      setProfile(prev);
      setNotice({ kind: "err", text: err?.message || "保存设置失败" });
    }
  };

  const handleAddFact = async () => {
    const text = newFactText.trim();
    if (!text) {
      setNotice({ kind: "err", text: "请先输入一条需要记住的事实" });
      return;
    }
    setSavingNew(true);
    setNotice(null);
    try {
      const res = await api.upsertUserMemoryFact({
        category: newCategory,
        fact: text,
        source: "manual",
      });
      if (res?.fact) {
        setFacts((prev) => [res.fact, ...prev.filter((f) => f.id !== res.fact.id)]);
      } else {
        await loadAll();
      }
      setNewFactText("");
      setAddOpen(false);
      setNotice({ kind: "ok", text: "已记住该条事实，将跨 Bot 自动生效" });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "保存记忆失败" });
    } finally {
      setSavingNew(false);
    }
  };

  const handleSaveEditFact = async (factId: string) => {
    const text = editFactText.trim();
    if (!text) {
      setNotice({ kind: "err", text: "记忆内容不能为空" });
      return;
    }
    setBusyId(factId);
    setNotice(null);
    try {
      const res = await api.updateUserMemoryFact(factId, {
        category: editFactCategory,
        fact: text,
      });
      if (res?.fact) {
        setFacts((prev) => prev.map((f) => (f.id === factId ? res.fact : f)));
      }
      setEditingFactId("");
      setNotice({ kind: "ok", text: "已更新该条记忆" });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "更新记忆失败" });
    } finally {
      setBusyId("");
    }
  };

  const handleDeleteFact = async (factId: string) => {
    setBusyId(factId);
    setNotice(null);
    try {
      await api.deleteUserMemoryFact(factId);
      setFacts((prev) => prev.filter((f) => f.id !== factId));
      setConfirmDeleteFactId("");
      setNotice({ kind: "ok", text: "已删除该条记忆" });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "删除记忆失败" });
    } finally {
      setBusyId("");
    }
  };

  const handleSuggestionAction = async (sug: UserSuggestion, action: "accept" | "dismiss") => {
    setBusyId(sug.id);
    setNotice(null);
    try {
      if (action === "accept") {
        await api.acceptUserMemorySuggestion(sug.id);
        await loadAll();
        setNotice({ kind: "ok", text: "已采纳并写入长期记忆" });
      } else {
        await api.dismissUserMemorySuggestion(sug.id);
        setSuggestions((prev) => prev.filter((s) => s.id !== sug.id));
        setNotice({ kind: "ok", text: "已忽略该条建议" });
      }
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "处理记忆建议失败" });
    } finally {
      setBusyId("");
    }
  };

  const handleToggleBotMemory = async (bot: BotMemoryOverview) => {
    setBusyId(`bot:${bot.agent_id}`);
    setNotice(null);
    try {
      await api.toggleBotMemory(bot.agent_id, !bot.enabled);
      setBotMemories((prev) =>
        prev.map((b) => (b.agent_id === bot.agent_id ? { ...b, enabled: !bot.enabled } : b)),
      );
      setNotice({ kind: "ok", text: bot.enabled ? `已暂停「${bot.bot_name}」专属记忆` : `已启用「${bot.bot_name}」专属记忆` });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "切换 Bot 记忆状态失败" });
    } finally {
      setBusyId("");
    }
  };

  const handleDeleteBotMemoryItem = async (agentId: string, itemPath: string) => {
    setBusyId(`mem:${agentId}:${itemPath}`);
    setNotice(null);
    try {
      await api.deleteBotMemoryItem(agentId, itemPath);
      setConfirmDeleteBotMem(null);
      await loadAll();
      setNotice({ kind: "ok", text: `已删除 Bot 记忆「${itemPath}」` });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "删除 Bot 记忆失败" });
    } finally {
      setBusyId("");
    }
  };

  const filteredFacts = useMemo(() => {
    const kw = searchQuery.trim().toLowerCase();
    return facts.filter((item) => {
      if (activeTab !== "all" && activeTab !== "bots" && item.category !== activeTab) {
        return false;
      }
      if (kw && !item.fact.toLowerCase().includes(kw)) {
        return false;
      }
      return true;
    });
  }, [facts, activeTab, searchQuery]);

  const totalBotMemoryItems = botMemories.reduce((acc, b) => acc + (b.items?.length || 0), 0);

  return (
    <div className="um-page" data-testid="user-memory-center">
      <div className="um-shell">
        {/* Top Compact Control Bar */}
        <section className="um-card">
          <div className="um-header-row">
            <div>
              <div className="um-title-group">
                <h1 className="um-title">我的记忆</h1>
                <span className="um-privacy-pill">严格仅本人可见 · 管理员不可查看</span>
              </div>
              <p className="um-subtitle">
                像老同事一样自然记住你的偏好与项目背景，无需填表；系统自动拦截明文密钥、手机号与银行卡号。
              </p>
            </div>
            <button type="button" className="um-btn-secondary" onClick={onBack}>
              返回工作台
            </button>
          </div>

          <div className="um-controls-row">
            <div className="um-control-group">
              <span className="um-control-label">全局记忆</span>
              <button
                type="button"
                data-testid="um-global-toggle"
                className={`um-switch-btn ${profile.global_enabled ? "on" : ""}`}
                onClick={() =>
                  void patchTopControl(
                    { global_enabled: !profile.global_enabled },
                    profile.global_enabled
                      ? "已暂停全局记忆，下一轮对话起不再注入个人记忆"
                      : "已开启全局记忆，跨 Bot 即时生效",
                  )
                }
              >
                {profile.global_enabled ? "已开启" : "已暂停"}
              </button>
            </div>

            <div className="um-control-group">
              <span className="um-control-label">自动记忆</span>
              <div className="um-pill-group" role="radiogroup" aria-label="自动记忆模式">
                {(
                  [
                    { id: "auto", label: "自动记住（推荐）" },
                    { id: "confirm", label: "先提醒我确认" },
                    { id: "off", label: "关闭" },
                  ] as const
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    role="radio"
                    aria-checked={profile.auto_memory_mode === opt.id}
                    data-testid={`um-mode-${opt.id}`}
                    className={`um-pill ${profile.auto_memory_mode === opt.id ? "active" : ""}`}
                    onClick={() =>
                      void patchTopControl(
                        { auto_memory_mode: opt.id },
                        `自动记忆模式已切换为「${opt.label}」`,
                      )
                    }
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
          </div>
        </section>

        {notice ? (
          <div
            className={`um-banner ${notice.kind === "ok" ? "um-banner-ok" : "um-banner-err"}`}
            role="status"
            data-testid="um-notice"
          >
            {notice.text}
          </div>
        ) : null}

        {/* Pending Suggestions Box: ONLY rendered when pending suggestions > 0 */}
        {suggestions.length > 0 ? (
          <section className="um-card um-card-highlight" data-testid="um-suggestions-card">
            <div className="um-section-head">
              <div>
                <h2 className="um-section-title">待确认记忆（{suggestions.length} 条）</h2>
                <p className="um-section-hint">对话中识别到的长期事实，点「采纳」立即写入清单。</p>
              </div>
            </div>
            <div className="um-list">
              {suggestions.map((sug) => (
                <div key={sug.id} className="um-item-card" data-testid={`um-suggestion-${sug.id}`}>
                  <div className="um-item-top">
                    <div className="um-item-title-row">
                      <span className={categoryTagClass(sug.scope)}>{categoryLabel(sug.scope)}</span>
                      {sug.title ? <span className="um-item-name">{sug.title}</span> : null}
                    </div>
                    <div className="um-actions-row">
                      <button
                        type="button"
                        data-testid={`um-accept-${sug.id}`}
                        className="um-btn-primary um-btn-sm"
                        disabled={busyId === sug.id}
                        onClick={() => void handleSuggestionAction(sug, "accept")}
                      >
                        采纳
                      </button>
                      <button
                        type="button"
                        data-testid={`um-dismiss-${sug.id}`}
                        className="um-btn-secondary um-btn-sm"
                        disabled={busyId === sug.id}
                        onClick={() => void handleSuggestionAction(sug, "dismiss")}
                      >
                        忽略
                      </button>
                    </div>
                  </div>
                  <p className="um-item-summary">{sug.content}</p>
                  <span className="um-item-meta">捕获于 {formatBeijingDateTime(sug.created_at)}</span>
                </div>
              ))}
            </div>
          </section>
        ) : null}

        {/* Filter Pills + Search + "+ 补一条" Toolbar */}
        <div className="um-toolbar">
          <div className="um-pill-group" role="tablist" aria-label="记忆分类">
            {(
              [
                { id: "all", label: `全部 (${facts.length})` },
                { id: "profile", label: "关于我" },
                { id: "behavior", label: "偏好与规矩" },
                { id: "project", label: "项目与决策" },
                { id: "bots", label: `各 Bot 专属 (${totalBotMemoryItems})` },
              ] as const
            ).map((tab) => (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={activeTab === tab.id}
                data-testid={`um-tab-${tab.id}`}
                className={`um-pill ${activeTab === tab.id ? "active" : ""}`}
                onClick={() => setActiveTab(tab.id)}
              >
                {tab.label}
              </button>
            ))}
          </div>

          <div className="um-toolbar-right">
            <input
              type="search"
              data-testid="um-search-input"
              className="um-search-input"
              placeholder="搜索记忆…"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
            />
            <button
              type="button"
              data-testid="um-quick-add-btn"
              className="um-btn-primary"
              onClick={() => setAddOpen((v) => !v)}
            >
              {addOpen ? "收起" : "+ 补一条"}
            </button>
          </div>
        </div>

        {/* Single-line Quick Add Row (expanded only when "+ 补一条" clicked) */}
        {addOpen ? (
          <div className="um-quick-add" data-testid="um-quick-add-row">
            <div className="um-pill-group">
              {(
                [
                  { id: "profile", label: "关于我" },
                  { id: "behavior", label: "偏好与规矩" },
                  { id: "project", label: "项目与决策" },
                ] as const
              ).map((cat) => (
                <button
                  key={cat.id}
                  type="button"
                  data-testid={`um-add-cat-${cat.id}`}
                  className={`um-pill ${newCategory === cat.id ? "active" : ""}`}
                  onClick={() => setNewCategory(cat.id)}
                >
                  {cat.label}
                </button>
              ))}
            </div>
            <input
              type="text"
              data-testid="um-quick-add-input"
              className="um-quick-input"
              maxLength={400}
              placeholder="用一句话写下长期事实，例如：所有汇报先给三点结论，时间统一用北京时间"
              value={newFactText}
              onChange={(e) => setNewFactText(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") void handleAddFact();
                if (e.key === "Escape") setAddOpen(false);
              }}
            />
            <button
              type="button"
              data-testid="um-quick-add-save"
              className="um-btn-primary um-btn-sm"
              disabled={savingNew}
              onClick={() => void handleAddFact()}
            >
              {savingNew ? "保存中…" : "保存"}
            </button>
            <button
              type="button"
              className="um-btn-secondary um-btn-sm"
              onClick={() => {
                setAddOpen(false);
                setNewFactText("");
              }}
            >
              取消
            </button>
          </div>
        ) : null}

        {/* Main Content: Light Fact Checklist OR Per-Bot Exclusive Memories */}
        {loading ? (
          <section className="um-card">
            <div className="um-empty">正在加载你的记忆清单…</div>
          </section>
        ) : activeTab === "bots" ? (
          <section className="um-card" data-testid="um-bot-memories-panel">
            {botMemories.length === 0 ? (
              <div className="um-empty">
                暂无单 Bot 专属记忆。你也可以在任意 Bot 对话右侧栏「记忆与可控进化」中查看与管理。
              </div>
            ) : (
              <div className="um-list">
                {botMemories.map((bot) => (
                  <div key={bot.agent_id} className="um-bot-group">
                    <div className="um-item-top">
                      <div className="um-item-title-row">
                        <span className="um-item-name">{bot.bot_name || bot.agent_id}</span>
                        <span className={`um-tag ${bot.enabled ? "um-tag-on" : ""}`}>
                          {bot.enabled ? "已启用" : "已暂停"}
                        </span>
                        <span className="um-item-meta">
                          {bot.item_count} 条 · {formatBeijingDateTime(bot.updated_at)}
                        </span>
                      </div>
                      <button
                        type="button"
                        className="um-btn-secondary um-btn-sm"
                        disabled={busyId === `bot:${bot.agent_id}`}
                        onClick={() => void handleToggleBotMemory(bot)}
                      >
                        {bot.enabled ? "暂停该 Bot 记忆" : "恢复该 Bot 记忆"}
                      </button>
                    </div>
                    {bot.items.map((item) => {
                      const confirming =
                        confirmDeleteBotMem?.agentId === bot.agent_id &&
                        confirmDeleteBotMem?.path === item.path;
                      return (
                        <div key={item.memory_id || item.path} className="um-bot-mem-row">
                          <div className="um-bot-mem-text">
                            <div className="um-bot-mem-path">{item.path}</div>
                            <p className="um-item-summary">{item.content}</p>
                            <span className="um-item-meta">
                              更新于 {formatBeijingDateTime(item.updated_at)}
                            </span>
                            {confirming ? (
                              <div className="um-confirm-bar">
                                <span>确认删除「{item.path}」？</span>
                                <div className="um-actions-row">
                                  <button
                                    type="button"
                                    className="um-btn-danger um-btn-sm"
                                    disabled={busyId === `mem:${bot.agent_id}:${item.path}`}
                                    onClick={() => void handleDeleteBotMemoryItem(bot.agent_id, item.path)}
                                  >
                                    确认删除
                                  </button>
                                  <button
                                    type="button"
                                    className="um-btn-secondary um-btn-sm"
                                    onClick={() => setConfirmDeleteBotMem(null)}
                                  >
                                    取消
                                  </button>
                                </div>
                              </div>
                            ) : null}
                          </div>
                          {!confirming ? (
                            <button
                              type="button"
                              className="um-btn-danger um-btn-sm"
                              onClick={() => setConfirmDeleteBotMem({ agentId: bot.agent_id, path: item.path })}
                            >
                              删除
                            </button>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                ))}
              </div>
            )}
          </section>
        ) : (
          <section className="um-card" data-testid="um-facts-card">
            {filteredFacts.length === 0 ? (
              <div className="um-empty">
                {searchQuery.trim()
                  ? "没有匹配的记忆条目。"
                  : "还没有记下任何长期事实。正常和任意 Bot 对话即可自动记住，或点右上角「+ 补一条」。"}
              </div>
            ) : (
              <div className="um-fact-list">
                {filteredFacts.map((item) => {
                  const isEditing = editingFactId === item.id;
                  const isConfirmDel = confirmDeleteFactId === item.id;
                  return (
                    <div key={item.id} className="um-fact-row" data-testid={`um-fact-${item.id}`}>
                      {isEditing ? (
                        <div className="um-actions-row">
                          <div className="um-pill-group">
                            {(
                              [
                                { id: "profile", label: "关于我" },
                                { id: "behavior", label: "偏好与规矩" },
                                { id: "project", label: "项目与决策" },
                              ] as const
                            ).map((cat) => (
                              <button
                                key={cat.id}
                                type="button"
                                className={`um-pill ${editFactCategory === cat.id ? "active" : ""}`}
                                onClick={() => setEditFactCategory(cat.id)}
                              >
                                {cat.label}
                              </button>
                            ))}
                          </div>
                          <input
                            type="text"
                            className="um-quick-input"
                            maxLength={400}
                            value={editFactText}
                            onChange={(e) => setEditFactText(e.target.value)}
                          />
                          <button
                            type="button"
                            className="um-btn-primary um-btn-sm"
                            disabled={busyId === item.id}
                            onClick={() => void handleSaveEditFact(item.id)}
                          >
                            保存
                          </button>
                          <button
                            type="button"
                            className="um-btn-secondary um-btn-sm"
                            onClick={() => setEditingFactId("")}
                          >
                            取消
                          </button>
                        </div>
                      ) : (
                        <>
                          <div className="um-fact-main">
                            <div className="um-fact-body">
                              <p className="um-fact-text">{item.fact}</p>
                              <div className="um-fact-meta">
                                <span className={categoryTagClass(item.category)}>
                                  {categoryLabel(item.category)}
                                </span>
                                <span className="um-tag">
                                  {item.source === "auto" ? "自动记住" : "手动"}
                                </span>
                                {item.previous_fact ? (
                                  <span className="um-tag um-tag-updated">已更新</span>
                                ) : null}
                                <span>{formatBeijingDateTime(item.updated_at)}</span>
                              </div>
                            </div>
                            <div className="um-actions-row">
                              <button
                                type="button"
                                className="um-btn-secondary um-btn-sm"
                                onClick={() => {
                                  setEditingFactId(item.id);
                                  setEditFactCategory(item.category);
                                  setEditFactText(item.fact);
                                  setConfirmDeleteFactId("");
                                }}
                              >
                                编辑
                              </button>
                              <button
                                type="button"
                                className="um-btn-danger um-btn-sm"
                                onClick={() => setConfirmDeleteFactId(item.id)}
                              >
                                删除
                              </button>
                            </div>
                          </div>
                          {isConfirmDel ? (
                            <div className="um-confirm-bar">
                              <span>确定删除这条记忆吗？删除后下一轮对话不再注入。</span>
                              <div className="um-actions-row">
                                <button
                                  type="button"
                                  data-testid={`um-confirm-del-${item.id}`}
                                  className="um-btn-danger um-btn-sm"
                                  disabled={busyId === item.id}
                                  onClick={() => void handleDeleteFact(item.id)}
                                >
                                  确认删除
                                </button>
                                <button
                                  type="button"
                                  className="um-btn-secondary um-btn-sm"
                                  onClick={() => setConfirmDeleteFactId("")}
                                >
                                  取消
                                </button>
                              </div>
                            </div>
                          ) : null}
                        </>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </section>
        )}
      </div>
    </div>
  );
}
