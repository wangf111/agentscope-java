import { useCallback, useEffect, useState } from "react";
import { api } from "./api";

type AutoMemoryMode = "auto" | "confirm" | "off";
type ReplyStyle = "concise" | "detailed" | "custom";

type UserMemoryProfile = {
  user_id: string;
  global_enabled: boolean;
  auto_memory_mode: AutoMemoryMode;
  role_title: string;
  reply_style: ReplyStyle;
  reply_style_custom: string;
  custom_rules: string;
  created_at: number;
  updated_at: number;
};

type UserProject = {
  id: string;
  user_id: string;
  name: string;
  summary: string;
  enabled: boolean;
  sort_order: number;
  created_at: number;
  updated_at: number;
};

type UserSuggestion = {
  id: string;
  user_id: string;
  scope: "profile" | "project" | "bot_private";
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

function formatBeijingTime(ms?: number | null): string {
  if (!ms || ms <= 0) return "尚未记录";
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

function scopeLabel(scope: UserSuggestion["scope"]): string {
  if (scope === "project") return "项目背景";
  if (scope === "profile") return "个人偏好";
  return "Bot 专属记忆";
}

export function UserMemoryCenterView({ onBack }: { onBack: () => void }) {
  const [loading, setLoading] = useState(true);
  const [savingProfile, setSavingProfile] = useState(false);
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
  const [projects, setProjects] = useState<UserProject[]>([]);
  const [suggestions, setSuggestions] = useState<UserSuggestion[]>([]);
  const [botMemories, setBotMemories] = useState<BotMemoryOverview[]>([]);

  // Add / edit project form (minimal 2 fields)
  const [addProjectOpen, setAddProjectOpen] = useState(false);
  const [projectName, setProjectName] = useState("");
  const [projectSummary, setProjectSummary] = useState("");
  const [savingProject, setSavingProject] = useState(false);

  const [editingProjectId, setEditingProjectId] = useState("");
  const [editProjectName, setEditProjectName] = useState("");
  const [editProjectSummary, setEditProjectSummary] = useState("");
  const [confirmDeleteProjectId, setConfirmDeleteProjectId] = useState("");

  // In-page confirmation for deleting bot memory item
  const [confirmDeleteBotMem, setConfirmDeleteBotMem] = useState<{ agentId: string; path: string } | null>(null);
  const [busyId, setBusyId] = useState("");

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [bundle, botsRes] = await Promise.all([
        api.userMemory(),
        api.listUserBotMemories(),
      ]);
      if (bundle?.profile) {
        setProfile(bundle.profile);
      }
      setProjects(Array.isArray(bundle?.projects) ? bundle.projects : []);
      setSuggestions(Array.isArray(bundle?.suggestions) ? bundle.suggestions : []);
      setBotMemories(Array.isArray(botsRes?.bots) ? botsRes.bots : []);
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "加载个人记忆与偏好失败" });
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
    const optimistic = { ...profile, ...patch };
    setProfile(optimistic);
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

  const handleSaveProfile = async () => {
    setSavingProfile(true);
    setNotice(null);
    try {
      const res = await api.updateUserMemoryProfile({
        role_title: profile.role_title,
        reply_style: profile.reply_style,
        reply_style_custom: profile.reply_style_custom,
        custom_rules: profile.custom_rules,
      });
      if (res?.profile) setProfile(res.profile);
      setNotice({ kind: "ok", text: "个人偏好已保存，将跨 Bot 自动生效" });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "保存个人偏好失败" });
    } finally {
      setSavingProfile(false);
    }
  };

  const handleCreateProject = async () => {
    const name = projectName.trim();
    const summary = projectSummary.trim();
    if (!name || !summary) {
      setNotice({ kind: "err", text: "请填写项目名称和一句话背景" });
      return;
    }
    setSavingProject(true);
    setNotice(null);
    try {
      const res = await api.createUserProject({ name, summary, enabled: true });
      if (res?.project) {
        setProjects((prev) => [res.project, ...prev]);
      }
      setProjectName("");
      setProjectSummary("");
      setAddProjectOpen(false);
      setNotice({ kind: "ok", text: `已添加项目背景「${name}」` });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "添加项目背景失败" });
    } finally {
      setSavingProject(false);
    }
  };

  const handleToggleProject = async (proj: UserProject) => {
    setBusyId(proj.id);
    setNotice(null);
    try {
      const res = await api.updateUserProject(proj.id, { enabled: !proj.enabled });
      if (res?.project) {
        setProjects((prev) => prev.map((p) => (p.id === proj.id ? res.project : p)));
      }
      setNotice({ kind: "ok", text: proj.enabled ? `已停用项目「${proj.name}」` : `已启用项目「${proj.name}」` });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "切换项目状态失败" });
    } finally {
      setBusyId("");
    }
  };

  const handleSaveEditProject = async (projId: string) => {
    const name = editProjectName.trim();
    const summary = editProjectSummary.trim();
    if (!name || !summary) {
      setNotice({ kind: "err", text: "项目名称和背景不能为空" });
      return;
    }
    setBusyId(projId);
    setNotice(null);
    try {
      const res = await api.updateUserProject(projId, { name, summary });
      if (res?.project) {
        setProjects((prev) => prev.map((p) => (p.id === projId ? res.project : p)));
      }
      setEditingProjectId("");
      setNotice({ kind: "ok", text: "项目背景已更新" });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "更新项目失败" });
    } finally {
      setBusyId("");
    }
  };

  const handleDeleteProject = async (projId: string) => {
    setBusyId(projId);
    setNotice(null);
    try {
      await api.deleteUserProject(projId);
      setProjects((prev) => prev.filter((p) => p.id !== projId));
      setConfirmDeleteProjectId("");
      setNotice({ kind: "ok", text: "已删除该项目背景" });
    } catch (err: any) {
      setNotice({ kind: "err", text: err?.message || "删除项目失败" });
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
        setNotice({ kind: "ok", text: "已采纳该记忆建议并写入对应记忆库" });
      } else {
        await api.dismissUserMemorySuggestion(sug.id);
        setSuggestions((prev) => prev.filter((s) => s.id !== sug.id));
        setNotice({ kind: "ok", text: "已忽略该记忆建议" });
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

  const totalBotMemoryItems = botMemories.reduce((acc, b) => acc + (b.items?.length || 0), 0);

  return (
    <div className="um-page" data-testid="user-memory-center">
      <div className="um-shell">
        {/* Top Control Card */}
        <section className="um-card">
          <div className="um-header-row">
            <div>
              <h1 className="um-title">我的记忆与偏好</h1>
              <p className="um-subtitle">
                跨 Bot 自动记住你的个人偏好与项目背景，无需在每个对话中重复说明。
              </p>
              <span className="um-privacy-pill">严格仅本人可见 · 管理员不可查看</span>
            </div>
            <button type="button" className="um-btn-secondary" onClick={onBack}>
              返回工作台
            </button>
          </div>

          <div className="um-controls-grid">
            <div className="um-control-group">
              <span className="um-control-label">全局记忆开关</span>
              <button
                type="button"
                data-testid="um-global-toggle"
                className={`um-switch-btn ${profile.global_enabled ? "on" : ""}`}
                onClick={() =>
                  void patchTopControl(
                    { global_enabled: !profile.global_enabled },
                    profile.global_enabled
                      ? "已关闭全局记忆，下一轮对话起不再注入个人偏好与记忆"
                      : "已开启全局记忆，跨 Bot 偏好与项目背景即时生效",
                  )
                }
              >
                {profile.global_enabled ? "已开启" : "已暂停"}
              </button>
            </div>

            <div className="um-control-group">
              <span className="um-control-label">自动记忆模式</span>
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

        {loading ? (
          <section className="um-card">
            <div className="um-empty">正在加载你的个人记忆与偏好…</div>
          </section>
        ) : (
          <>
            {/* Card 1: Personal Preferences */}
            <section className="um-card">
              <div className="um-section-head">
                <div>
                  <h2 className="um-section-title">我的个人偏好</h2>
                  <p className="um-section-hint">
                    所有 Bot 回复都会参考这里的身份、风格与长期规则（系统自动拦截明文密钥）。
                  </p>
                </div>
                {profile.updated_at > 0 ? (
                  <span className="um-item-meta">更新于 {formatBeijingTime(profile.updated_at)}</span>
                ) : null}
              </div>

              <div className="um-form-grid">
                <div className="um-field">
                  <label className="um-field-label" htmlFor="um-role-title">
                    称呼与岗位
                  </label>
                  <input
                    id="um-role-title"
                    className="um-input"
                    type="text"
                    maxLength={120}
                    placeholder="例如：研究院研发负责人 / 产品经理"
                    value={profile.role_title}
                    onChange={(e) => setProfile((prev) => ({ ...prev, role_title: e.target.value }))}
                  />
                </div>

                <div className="um-field">
                  <span className="um-field-label">回复风格</span>
                  <div className="um-pill-group" role="radiogroup" aria-label="回复风格">
                    {(
                      [
                        { id: "concise", label: "简洁结论优先" },
                        { id: "detailed", label: "详细展开" },
                        { id: "custom", label: "自定义" },
                      ] as const
                    ).map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        role="radio"
                        aria-checked={profile.reply_style === opt.id}
                        data-testid={`um-style-${opt.id}`}
                        className={`um-pill ${profile.reply_style === opt.id ? "active" : ""}`}
                        onClick={() => setProfile((prev) => ({ ...prev, reply_style: opt.id }))}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                  {profile.reply_style === "custom" ? (
                    <input
                      className="um-input"
                      type="text"
                      maxLength={200}
                      placeholder="用一句话描述你希望的回复风格，例如：先给表格对比再给建议"
                      value={profile.reply_style_custom}
                      onChange={(e) =>
                        setProfile((prev) => ({ ...prev, reply_style_custom: e.target.value }))
                      }
                    />
                  ) : null}
                </div>

                <div className="um-field">
                  <label className="um-field-label" htmlFor="um-custom-rules">
                    补充长期规则（选填）
                  </label>
                  <textarea
                    id="um-custom-rules"
                    className="um-textarea"
                    maxLength={2000}
                    placeholder="例如：所有时间默认按北京时间展示；汇报优先用三点清单。"
                    value={profile.custom_rules}
                    onChange={(e) => setProfile((prev) => ({ ...prev, custom_rules: e.target.value }))}
                  />
                </div>

                <div className="um-actions-row">
                  <button
                    type="button"
                    data-testid="um-save-profile"
                    className="um-btn-primary"
                    disabled={savingProfile}
                    onClick={() => void handleSaveProfile()}
                  >
                    {savingProfile ? "保存中…" : "保存个人偏好"}
                  </button>
                </div>
              </div>
            </section>

            {/* Card 2: Project Contexts */}
            <section className="um-card">
              <div className="um-section-head">
                <div>
                  <h2 className="um-section-title">我的项目背景</h2>
                  <p className="um-section-hint">
                    把正在推进的项目写在这里，切换任何 Bot 都能立刻懂你的上下文。
                  </p>
                </div>
                <button
                  type="button"
                  data-testid="um-add-project-btn"
                  className="um-btn-primary"
                  onClick={() => setAddProjectOpen((v) => !v)}
                >
                  {addProjectOpen ? "收起表单" : "+ 添加项目"}
                </button>
              </div>

              {addProjectOpen ? (
                <div className="um-inline-form" data-testid="um-add-project-form">
                  <div className="um-field">
                    <label className="um-field-label" htmlFor="um-proj-name">
                      项目名称
                    </label>
                    <input
                      id="um-proj-name"
                      className="um-input"
                      type="text"
                      maxLength={80}
                      placeholder="例如：智能体 Harness 平台"
                      value={projectName}
                      onChange={(e) => setProjectName(e.target.value)}
                    />
                  </div>
                  <div className="um-field">
                    <label className="um-field-label" htmlFor="um-proj-summary">
                      一句话背景
                    </label>
                    <textarea
                      id="um-proj-summary"
                      className="um-textarea"
                      maxLength={600}
                      placeholder="例如：面向院内员工建设安全隔离的企业 Bot 广场与多端协同平台。"
                      value={projectSummary}
                      onChange={(e) => setProjectSummary(e.target.value)}
                    />
                  </div>
                  <div className="um-actions-row">
                    <button
                      type="button"
                      data-testid="um-save-project-btn"
                      className="um-btn-primary"
                      disabled={savingProject}
                      onClick={() => void handleCreateProject()}
                    >
                      {savingProject ? "保存中…" : "保存项目"}
                    </button>
                    <button
                      type="button"
                      className="um-btn-secondary"
                      onClick={() => {
                        setAddProjectOpen(false);
                        setProjectName("");
                        setProjectSummary("");
                      }}
                    >
                      取消
                    </button>
                  </div>
                </div>
              ) : null}

              {projects.length === 0 ? (
                <div className="um-empty">
                  还没有添加项目背景。点击右上角「+ 添加项目」，填 2 项即可跨 Bot 生效。
                </div>
              ) : (
                <div className="um-list">
                  {projects.map((proj) => {
                    const isEditing = editingProjectId === proj.id;
                    const isConfirmingDel = confirmDeleteProjectId === proj.id;
                    return (
                      <div
                        key={proj.id}
                        className={`um-item-card ${proj.enabled ? "" : "paused"}`}
                        data-testid={`um-project-${proj.id}`}
                      >
                        {isEditing ? (
                          <div className="um-form-grid">
                            <input
                              className="um-input"
                              type="text"
                              maxLength={80}
                              value={editProjectName}
                              onChange={(e) => setEditProjectName(e.target.value)}
                            />
                            <textarea
                              className="um-textarea"
                              maxLength={600}
                              value={editProjectSummary}
                              onChange={(e) => setEditProjectSummary(e.target.value)}
                            />
                            <div className="um-actions-row">
                              <button
                                type="button"
                                className="um-btn-primary um-btn-sm"
                                disabled={busyId === proj.id}
                                onClick={() => void handleSaveEditProject(proj.id)}
                              >
                                保存修改
                              </button>
                              <button
                                type="button"
                                className="um-btn-secondary um-btn-sm"
                                onClick={() => setEditingProjectId("")}
                              >
                                取消
                              </button>
                            </div>
                          </div>
                        ) : (
                          <>
                            <div className="um-item-top">
                              <div className="um-item-title-row">
                                <span className="um-item-name">{proj.name}</span>
                                <span className={`um-tag ${proj.enabled ? "um-tag-on" : ""}`}>
                                  {proj.enabled ? "跨 Bot 生效中" : "已停用"}
                                </span>
                              </div>
                              <div className="um-actions-row">
                                <button
                                  type="button"
                                  className="um-btn-secondary um-btn-sm"
                                  disabled={busyId === proj.id}
                                  onClick={() => void handleToggleProject(proj)}
                                >
                                  {proj.enabled ? "停用" : "启用"}
                                </button>
                                <button
                                  type="button"
                                  className="um-btn-secondary um-btn-sm"
                                  onClick={() => {
                                    setEditingProjectId(proj.id);
                                    setEditProjectName(proj.name);
                                    setEditProjectSummary(proj.summary);
                                    setConfirmDeleteProjectId("");
                                  }}
                                >
                                  编辑
                                </button>
                                <button
                                  type="button"
                                  className="um-btn-danger um-btn-sm"
                                  onClick={() => setConfirmDeleteProjectId(proj.id)}
                                >
                                  删除
                                </button>
                              </div>
                            </div>
                            <p className="um-item-summary">{proj.summary}</p>
                            <span className="um-item-meta">更新于 {formatBeijingTime(proj.updated_at)}</span>
                            {isConfirmingDel ? (
                              <div className="um-confirm-bar">
                                <span>确定删除项目「{proj.name}」吗？删除后不再注入上下文。</span>
                                <div className="um-actions-row">
                                  <button
                                    type="button"
                                    data-testid={`um-confirm-del-${proj.id}`}
                                    className="um-btn-danger um-btn-sm"
                                    disabled={busyId === proj.id}
                                    onClick={() => void handleDeleteProject(proj.id)}
                                  >
                                    确认删除
                                  </button>
                                  <button
                                    type="button"
                                    className="um-btn-secondary um-btn-sm"
                                    onClick={() => setConfirmDeleteProjectId("")}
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

            {/* Card 3A: Pending Suggestions (highlighted when non-empty, lightweight collapsed when empty) */}
            {suggestions.length > 0 ? (
              <section className="um-card um-card-highlight" data-testid="um-suggestions-card">
                <div className="um-section-head">
                  <div>
                    <h2 className="um-section-title">
                      待确认记忆建议（{suggestions.length} 条）
                    </h2>
                    <p className="um-section-hint">
                      在对话中识别到的偏好或项目背景，点「采纳」后立即写入你的长期记忆。
                    </p>
                  </div>
                </div>
                <div className="um-list">
                  {suggestions.map((sug) => (
                    <div key={sug.id} className="um-item-card" data-testid={`um-suggestion-${sug.id}`}>
                      <div className="um-item-top">
                        <div className="um-item-title-row">
                          <span className="um-tag um-tag-blue">{scopeLabel(sug.scope)}</span>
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
                      <span className="um-item-meta">捕获于 {formatBeijingTime(sug.created_at)}</span>
                    </div>
                  ))}
                </div>
              </section>
            ) : (
              <details className="um-collapse" data-testid="um-suggestions-empty">
                <summary className="um-collapse-summary">
                  <span>待确认记忆建议</span>
                  <span className="um-item-meta">暂无待处理项（0 条）</span>
                </summary>
                <div className="um-collapse-body">
                  <div className="um-empty">
                    当自动记忆模式设为「先提醒我确认」时，对话中识别到的新偏好与项目背景会出现在这里等你一键确认。
                  </div>
                </div>
              </details>
            )}

            {/* Card 3B: Per-Bot Exclusive Memory Overview (lightweight collapsible, synced with BotMemoryEvolutionPanel) */}
            <details className="um-collapse" data-testid="um-bot-memories-section">
              <summary className="um-collapse-summary">
                <span>各 Bot 专属记忆总览</span>
                <span className="um-item-meta">
                  {botMemories.length} 个 Bot · 共 {totalBotMemoryItems} 条记忆
                </span>
              </summary>
              <div className="um-collapse-body">
                {botMemories.length === 0 ? (
                  <div className="um-empty">
                    暂无单 Bot 专属记忆。你也可以在任意 Bot 对话右侧栏「记忆与可控进化」中查看和管理。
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
                              {bot.item_count} 条 · 更新于 {formatBeijingTime(bot.updated_at)}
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
                                  更新于 {formatBeijingTime(item.updated_at)}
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
              </div>
            </details>
          </>
        )}
      </div>
    </div>
  );
}
