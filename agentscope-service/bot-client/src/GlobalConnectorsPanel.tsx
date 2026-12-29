import { useEffect, useMemo, useState } from "react";
import { api } from "./api";

export function formatBeijingDateTime(ts: number): string {
  if (!ts || ts <= 0) return "";
  try {
    const formatted = new Intl.DateTimeFormat("zh-CN", {
      timeZone: "Asia/Shanghai",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    }).format(new Date(ts));
    return `${formatted} (UTC+8)`;
  } catch {
    return "";
  }
}

function isPersonalOnlyTemplate(tpl: any): boolean {
  const scopes = tpl?.allowedScopes;
  return Array.isArray(scopes) && scopes.length > 0 && !scopes.includes("org") && scopes.includes("personal");
}

function getSupportedAuthModes(tpl: any): string[] {
  const modes = tpl?.authConfig?.supportedModes;
  return Array.isArray(modes) ? modes.filter((m: unknown) => typeof m === "string" && m.trim()) : [];
}

function buildTemplateDefaultValues(tpl: any): Record<string, string> {
  const defaults: Record<string, string> = {};
  for (const f of tpl?.paramsSchema || []) {
    if (!f.secret && f.defaultValue) defaults[f.key] = f.defaultValue;
  }
  const modes = getSupportedAuthModes(tpl);
  if (modes.length > 0 && !defaults.auth_mode) {
    defaults.auth_mode = tpl?.authConfig?.defaultMode || modes[0];
  }
  return defaults;
}

export function GlobalConnectorsPanel({
  templates,
  initialTemplateId,
  onClearInitialTemplate,
}: {
  templates: any[];
  initialTemplateId?: string;
  onClearInitialTemplate?: () => void;
}) {
  const [items, setItems] = useState<any[]>([]);
  const [canManageOrg, setCanManageOrg] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [scopeFilter, setScopeFilter] = useState<"all" | "org" | "personal">("all");
  const [searchQuery, setSearchQuery] = useState("");

  // Add / Edit panel state
  const [formOpen, setFormOpen] = useState(false);
  const [editingItem, setEditingItem] = useState<any | null>(null);
  const [formScope, setFormScope] = useState<"org" | "personal">("personal");
  const [formTemplateId, setFormTemplateId] = useState("");
  const [formDisplayName, setFormDisplayName] = useState("");
  const [formServerName, setFormServerName] = useState("");
  const [formValues, setFormValues] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);

  // Per-item busy & delete confirm
  const [testingId, setTestingId] = useState("");
  const [togglingId, setTogglingId] = useState("");
  const [confirmDeleteId, setConfirmDeleteId] = useState("");

  const publishedTemplates = useMemo(
    () => templates.filter((t) => t.published !== false),
    [templates],
  );

  async function load() {
    setLoading(true);
    setError("");
    try {
      const data = await api.globalConnectors("all");
      setItems(Array.isArray(data?.items) ? data.items : []);
      setCanManageOrg(Boolean(data?.canManageOrg));
    } catch (e: any) {
      setError(e?.message || "加载全局连接器失败");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
  }, []);

  useEffect(() => {
    if (!initialTemplateId) return;
    const tpl = templates.find((t) => t.templateId === initialTemplateId);
    if (!tpl) return;
    setEditingItem(null);
    setFormScope(isPersonalOnlyTemplate(tpl) ? "personal" : (canManageOrg ? "org" : "personal"));
    setFormTemplateId(tpl.templateId);
    setFormDisplayName(tpl.name || "");
    setFormServerName("");
    setFormValues(buildTemplateDefaultValues(tpl));
    setFormOpen(true);
    onClearInitialTemplate?.();
  }, [initialTemplateId, templates, canManageOrg]);

  const selectedTemplate = useMemo(() => {
    if (editingItem?.template) return editingItem.template;
    return publishedTemplates.find((t) => t.templateId === formTemplateId) || publishedTemplates[0] || null;
  }, [editingItem, publishedTemplates, formTemplateId]);

  const filteredItems = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return items.filter((item) => {
      if (scopeFilter !== "all" && item.scope !== scopeFilter) return false;
      if (!q) return true;
      const hay = `${item.displayName || ""} ${item.serverName || ""} ${item.templateName || ""}`.toLowerCase();
      return hay.includes(q);
    });
  }, [items, scopeFilter, searchQuery]);

  function openCreateForm() {
    setError("");
    setNotice("");
    setEditingItem(null);
    const firstTpl = publishedTemplates[0];
    setFormScope(isPersonalOnlyTemplate(firstTpl) ? "personal" : (canManageOrg ? "org" : "personal"));
    setFormTemplateId(firstTpl?.templateId || "");
    setFormDisplayName(firstTpl?.name || "");
    setFormServerName("");
    setFormValues(buildTemplateDefaultValues(firstTpl));
    setFormOpen(true);
  }

  function openEditForm(item: any) {
    setError("");
    setNotice("");
    setEditingItem(item);
    setFormScope(item.scope === "org" ? "org" : "personal");
    setFormTemplateId(item.templateId || "");
    setFormDisplayName(item.displayName || item.templateName || "");
    setFormServerName(item.serverName || "");
    const init: Record<string, string> = buildTemplateDefaultValues(item.template);
    for (const f of item.template?.paramsSchema || []) {
      init[f.key] = f.secret ? "" : (item.params?.[f.key] ?? init[f.key] ?? "");
    }
    if (item.params?.auth_mode) {
      init.auth_mode = item.params.auth_mode;
    }
    setFormValues(init);
    setFormOpen(true);
  }

  function handleSelectTemplate(nextTplId: string) {
    setFormTemplateId(nextTplId);
    const tpl = publishedTemplates.find((t) => t.templateId === nextTplId);
    if (tpl) {
      if (isPersonalOnlyTemplate(tpl)) {
        setFormScope("personal");
      }
      setFormDisplayName(tpl.name || "");
      setFormValues(buildTemplateDefaultValues(tpl));
    }
  }

  async function handleSaveForm() {
    if (!selectedTemplate) {
      setError("请先选择一个连接器模板");
      return;
    }
    setError("");
    setNotice("");
    setSaving(true);
    try {
      const params: Record<string, string> = {};
      const secrets: Record<string, string> = {};
      for (const field of selectedTemplate.paramsSchema || []) {
        const val = (formValues[field.key] || "").trim();
        if (field.secret) {
          if (val) secrets[field.key] = val;
        } else if (val) {
          params[field.key] = val;
        }
      }
      if (editingItem) {
        await api.patchGlobalConnector(editingItem.connectorId, {
          displayName: formDisplayName.trim(),
          serverName: formServerName.trim() || undefined,
          params,
          secrets,
        });
        setNotice(`已更新全局连接器「${formDisplayName.trim() || editingItem.serverName}」`);
      } else {
        await api.createGlobalConnector({
          scope: formScope,
          templateId: selectedTemplate.templateId,
          displayName: formDisplayName.trim() || selectedTemplate.name,
          serverName: formServerName.trim() || undefined,
          enabled: true,
          params,
          secrets,
        });
        setNotice(`已添加${formScope === "org" ? "企业公共" : "个人"}全局连接器「${formDisplayName.trim() || selectedTemplate.name}」，所有适用 Bot 已默认生效`);
      }
      setFormOpen(false);
      setEditingItem(null);
      await load();
    } catch (e: any) {
      setError(e?.message || "保存全局连接器失败");
    } finally {
      setSaving(false);
    }
  }

  async function handleToggle(item: any) {
    setError("");
    setNotice("");
    setTogglingId(item.connectorId);
    try {
      await api.patchGlobalConnector(item.connectorId, { enabled: !item.enabled });
      setNotice(
        item.enabled
          ? `已全局停用「${item.displayName || item.serverName}」`
          : `已全局启用「${item.displayName || item.serverName}」，所有适用 Bot 下一轮对话即刻生效`,
      );
      await load();
    } catch (e: any) {
      setError(e?.message || "切换启停状态失败");
    } finally {
      setTogglingId("");
    }
  }

  async function handleTest(item: any) {
    setError("");
    setNotice("");
    setTestingId(item.connectorId);
    try {
      const res = await api.testGlobalConnector(item.connectorId);
      if (res?.ok) {
        setNotice(`「${item.displayName || item.serverName}」${res.message || "连通正常"}`);
      } else {
        setError(`「${item.displayName || item.serverName}」连通性测试失败：${res?.message || "未知错误"}`);
      }
      await load();
    } catch (e: any) {
      setError(e?.message || "连通性测试请求失败");
    } finally {
      setTestingId("");
    }
  }

  async function handleDelete(item: any) {
    setError("");
    setNotice("");
    try {
      await api.deleteGlobalConnector(item.connectorId);
      setConfirmDeleteId("");
      setNotice(`已删除全局连接器「${item.displayName || item.serverName}」`);
      await load();
    } catch (e: any) {
      setError(e?.message || "删除全局连接器失败");
    }
  }

  function canMutate(item: any): boolean {
    if (item.scope === "personal") return true;
    return canManageOrg;
  }

  const orgCount = items.filter((i) => i.scope === "org").length;
  const personalCount = items.filter((i) => i.scope === "personal").length;

  return (
    <div className="gc-wrap">
      {error ? <div className="error">{error}</div> : null}
      {notice ? <div className="notice">{notice}</div> : null}

      <div className="cm-toolbar glass-toolbar">
        <div className="cm-pills" role="tablist" aria-label="全局连接器范围筛选">
          <button
            type="button"
            className={`cm-pill ${scopeFilter === "all" ? "active" : ""}`}
            onClick={() => setScopeFilter("all")}
          >
            全部（{items.length}）
          </button>
          <button
            type="button"
            className={`cm-pill ${scopeFilter === "org" ? "active" : ""}`}
            onClick={() => setScopeFilter("org")}
          >
            企业公共（{orgCount}）
          </button>
          <button
            type="button"
            className={`cm-pill ${scopeFilter === "personal" ? "active" : ""}`}
            onClick={() => setScopeFilter("personal")}
          >
            我的个人（{personalCount}）
          </button>
        </div>

        <div className="gc-toolbar-right">
          <input
            className="field gc-search-input"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder="搜索连接器名称、服务标识或模板"
          />
          <button type="button" className="cm-btn cm-btn-primary" onClick={openCreateForm}>
            + 添加连接器
          </button>
        </div>
      </div>

      {formOpen ? (
        <section className="gc-form-card" aria-label={editingItem ? "编辑全局连接器" : "添加全局连接器"}>
          <div className="gc-form-head">
            <h3>{editingItem ? `编辑连接器：${editingItem.displayName || editingItem.serverName}` : "添加全局连接器"}</h3>
            <button type="button" className="cm-btn cm-btn-sm" onClick={() => { setFormOpen(false); setEditingItem(null); }}>
              取消
            </button>
          </div>

          <div className="gc-form-grid">
            {!editingItem ? (
              <div className="gc-field-block">
                <label className="gc-label">生效范围</label>
                <div className="cm-pills">
                  {canManageOrg && !isPersonalOnlyTemplate(selectedTemplate) ? (
                    <button
                      type="button"
                      className={`cm-pill ${formScope === "org" ? "active" : ""}`}
                      onClick={() => setFormScope("org")}
                    >
                      企业公共（全员 Bot 默认可用）
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className={`cm-pill ${formScope === "personal" || isPersonalOnlyTemplate(selectedTemplate) ? "active" : ""}`}
                    onClick={() => setFormScope("personal")}
                  >
                    我的个人（仅本人私密 Bot 可用）
                  </button>
                </div>
                {isPersonalOnlyTemplate(selectedTemplate) ? (
                  <div className="gc-scope-hint">此模板按员工个人凭证隔离，仅支持创建个人连接器</div>
                ) : null}
              </div>
            ) : null}

            {!editingItem ? (
              <div className="gc-field-block">
                <label className="gc-label" htmlFor="gc-tpl-select">连接器模板</label>
                <select
                  id="gc-tpl-select"
                  className="field"
                  value={formTemplateId}
                  onChange={(e) => handleSelectTemplate(e.target.value)}
                >
                  {publishedTemplates.map((t) => (
                    <option key={t.templateId} value={t.templateId}>
                      {t.name}（{t.category || "通用"} · {t.transport}）
                    </option>
                  ))}
                </select>
              </div>
            ) : null}

            <div className="gc-field-row">
              <div className="gc-field-block">
                <label className="gc-label" htmlFor="gc-display-name">显示名称</label>
                <input
                  id="gc-display-name"
                  className="field"
                  value={formDisplayName}
                  onChange={(e) => setFormDisplayName(e.target.value)}
                  placeholder="如：企业研发 GitHub / 我的个人知识库"
                />
              </div>
              <div className="gc-field-block">
                <label className="gc-label" htmlFor="gc-server-name">服务标识（serverName，可选）</label>
                <input
                  id="gc-server-name"
                  className="field"
                  value={formServerName}
                  onChange={(e) => setFormServerName(e.target.value)}
                  placeholder="留空自动按模板生成，仅限字母/数字/下划线/连字符"
                />
              </div>
            </div>

            {selectedTemplate?.paramsSchema?.length ? (() => {
              const supportedModes = getSupportedAuthModes(selectedTemplate);
              const isMultiAuth = supportedModes.length > 0;
              const activeAuthMode = isMultiAuth
                ? (formValues.auth_mode || selectedTemplate.authConfig?.defaultMode || supportedModes[0])
                : "static_headers";
              const envStatus = selectedTemplate.authConfig?.envFallbackStatus;
              const envReady = Boolean(envStatus?.clientIdConfigured && envStatus?.clientSecretConfigured);
              const staticGatewayUrl = selectedTemplate.authConfig?.staticBearerDefaults?.mcpUrl || "";
              const configuredSecrets: string[] = Array.isArray(editingItem?.secretKeysConfigured)
                ? editingItem.secretKeysConfigured
                : [];

              if (!isMultiAuth) {
                return (
                  <div className="gc-params-box">
                    <div className="gc-params-title">连接参数与凭证（所有密钥经服务端 AES-GCM 加密存储，永不明文回显）</div>
                    <div className="gc-params-grid">
                      {selectedTemplate.paramsSchema.map((field: any) => (
                        <div key={field.key} className="gc-field-block">
                          <label className="gc-label" htmlFor={`gc-param-${field.key}`}>
                            {field.label || field.key}
                            {field.required ? " *" : ""}
                            {field.secret ? "（加密密钥）" : ""}
                          </label>
                          <input
                            id={`gc-param-${field.key}`}
                            className="field"
                            type={field.secret ? "password" : "text"}
                            value={formValues[field.key] ?? ""}
                            onChange={(e) => setFormValues({ ...formValues, [field.key]: e.target.value })}
                            placeholder={
                              field.secret && editingItem && configuredSecrets.includes(field.key)
                                ? "已安全存储，留空保持不变"
                                : (field.placeholder || `请输入 ${field.label || field.key}`)
                            }
                          />
                        </div>
                      ))}
                    </div>
                  </div>
                );
              }

              const primaryKeys = activeAuthMode === "oauth2_token_exchange"
                ? ["subject_token"]
                : ["bearer_token"];
              const advancedKeys = activeAuthMode === "oauth2_token_exchange"
                ? ["mcp_url", "token_url", "resource", "scope", "client_auth_method", "client_id", "client_secret"]
                : ["mcp_url"];
              const schemaByKey = new Map<string, any>(
                (selectedTemplate.paramsSchema || []).map((f: any) => [f.key, f]),
              );

              return (
                <div className="gc-params-box">
                  <div className="gc-auth-mode-bar">
                    <div className="gc-params-title">鉴权模式与连接凭证（敏感字段经服务端 AES-GCM 加密存储，永不明文回显）</div>
                    <div className="gc-segmented" role="tablist" aria-label="连接器鉴权模式">
                      {supportedModes.includes("oauth2_token_exchange") ? (
                        <button
                          type="button"
                          role="tab"
                          aria-selected={activeAuthMode === "oauth2_token_exchange"}
                          className={`gc-seg-btn ${activeAuthMode === "oauth2_token_exchange" ? "active" : ""}`}
                          onClick={() => setFormValues({ ...formValues, auth_mode: "oauth2_token_exchange" })}
                        >
                          RFC 8693 动态换票
                        </button>
                      ) : null}
                      {supportedModes.includes("static_bearer") ? (
                        <button
                          type="button"
                          role="tab"
                          aria-selected={activeAuthMode === "static_bearer"}
                          className={`gc-seg-btn ${activeAuthMode === "static_bearer" ? "active" : ""}`}
                          onClick={() => setFormValues({ ...formValues, auth_mode: "static_bearer" })}
                        >
                          静态 Bearer
                        </button>
                      ) : null}
                    </div>
                  </div>

                  {activeAuthMode === "oauth2_token_exchange" && envStatus ? (
                    <div className={`gc-env-status ${envReady ? "gc-env-status-ok" : "gc-env-status-warn"}`}>
                      {envReady
                        ? "服务端默认应用凭证已就绪：只需填写下方「个人 PAT（subject_token）」，其余协议参数已自动预填。"
                        : "当前环境未配置默认应用凭证：请填写下方「个人 PAT」，并展开「高级参数配置」补充 Client ID 与 Client Secret。"}
                    </div>
                  ) : null}

                  {(() => {
                    const renderField = (key: string) => {
                      const field = schemaByKey.get(key);
                      if (!field) return null;
                      const needManualClientCred = activeAuthMode === "oauth2_token_exchange" && !envReady && (key === "client_id" || key === "client_secret");
                      const isRequired =
                        key === "mcp_url" ||
                        (activeAuthMode === "oauth2_token_exchange" && (key === "token_url" || key === "subject_token")) ||
                        (activeAuthMode === "static_bearer" && key === "bearer_token") ||
                        needManualClientCred;
                      const cleanLabel = String(field.label || key).replace(/[（(]可选[）)]/g, "").trim();
                      if (key === "client_auth_method") {
                        const methodVal = formValues.client_auth_method || "client_secret_basic";
                        return (
                          <div key={key} className="gc-field-block">
                            <label className="gc-label" htmlFor="gc-param-client_auth_method">Client 认证方式</label>
                            <select
                              id="gc-param-client_auth_method"
                              name="client_auth_method"
                              className="field"
                              value={methodVal}
                              onChange={(e) => setFormValues({ ...formValues, client_auth_method: e.target.value })}
                            >
                              <option value="client_secret_basic">Basic 认证（Authorization: Basic）</option>
                              <option value="client_secret_post">Form Body（client_id / client_secret）</option>
                            </select>
                          </div>
                        );
                      }
                      return (
                        <div key={key} className="gc-field-block">
                          <div className="gc-label-row">
                            <label className="gc-label" htmlFor={`gc-param-${key}`}>
                              {cleanLabel}
                              {isRequired ? " *" : "（可选）"}
                              {field.secret ? " · 加密存储" : ""}
                            </label>
                            {activeAuthMode === "static_bearer" && key === "mcp_url" && staticGatewayUrl ? (
                              <button
                                type="button"
                                className="gc-helper-btn"
                                onClick={() => setFormValues({ ...formValues, mcp_url: staticGatewayUrl })}
                              >
                                填入中台网关地址
                              </button>
                            ) : null}
                          </div>
                          <input
                            id={`gc-param-${key}`}
                            name={key}
                            autoComplete="off"
                            className="field"
                            type={field.secret ? "password" : "text"}
                            value={formValues[key] ?? ""}
                            onChange={(e) => setFormValues({ ...formValues, [key]: e.target.value })}
                            placeholder={
                              field.secret && editingItem && configuredSecrets.includes(key)
                                ? "已安全存储，留空保持不变"
                                : (key === "client_id" || key === "client_secret"
                                    ? (envReady ? "可留空，自动使用服务端默认凭证" : `请输入 ${cleanLabel}`)
                                    : (field.placeholder || `请输入 ${cleanLabel}`))
                            }
                          />
                        </div>
                      );
                    };
                    return (
                      <>
                        <div className="gc-params-grid gc-params-primary">
                          {primaryKeys.map(renderField)}
                        </div>
                        <details className="gc-advanced-details" open={activeAuthMode === "oauth2_token_exchange" && !envReady}>
                          <summary className="gc-advanced-summary">
                            高级参数配置（端点地址、协议范围与 Client 凭证，已按模板预填）
                          </summary>
                          <div className="gc-params-grid gc-advanced-grid">
                            {advancedKeys.map(renderField)}
                          </div>
                        </details>
                      </>
                    );
                  })()}
                </div>
              );
            })() : null}
          </div>

          <div className="gc-form-footer">
            <button type="button" className="cm-btn cm-btn-primary" disabled={saving} onClick={handleSaveForm}>
              {saving ? "保存中…" : (editingItem ? "保存修改" : (formScope === "personal" || isPersonalOnlyTemplate(selectedTemplate) ? "保存并仅对本人启用" : "保存并全局启用"))}
            </button>
          </div>
        </section>
      ) : null}

      {loading ? (
        <div className="gc-empty">正在加载全局连接器…</div>
      ) : filteredItems.length === 0 ? (
        <div className="gc-empty">
          <strong>暂无全局连接器</strong>
          <p>点击右上角「+ 添加连接器」或从「连接器市场」一键启用后，所有适用 Bot 将自动继承使用。</p>
        </div>
      ) : (
        <div className="gc-list">
          {filteredItems.map((item) => {
            const editable = canMutate(item);
            const testOk = item.lastTestStatus === "ok";
            const testErr = item.lastTestStatus === "error";
            const testedLabel = formatBeijingDateTime(item.lastTestAt);
            const secretsList = Array.isArray(item.secretKeysConfigured) ? item.secretKeysConfigured : [];
            return (
              <article key={item.connectorId} className={`gc-card ${item.enabled ? "" : "gc-card-disabled"}`}>
                <div className="gc-card-main">
                  <div className="gc-card-title-row">
                    <h3 className="gc-card-title">{item.displayName || item.templateName || item.serverName}</h3>
                    <span className={`gc-scope-badge ${item.scope === "org" ? "gc-scope-org" : "gc-scope-personal"}`}>
                      {item.scope === "org" ? "企业公共" : "我的个人"}
                    </span>
                    {item.params?.auth_mode === "oauth2_token_exchange" ? (
                      <span className="gc-auth-badge">RFC 8693 动态换票</span>
                    ) : item.params?.auth_mode === "static_bearer" ? (
                      <span className="gc-auth-badge">静态 Bearer</span>
                    ) : null}
                    <span className={`gc-probe-badge ${testOk ? "gc-probe-ok" : testErr ? "gc-probe-err" : "gc-probe-idle"}`}>
                      {testOk
                        ? (item.lastTestMessage || "连通正常")
                        : testErr
                          ? `连通失败 · ${item.lastTestMessage || "请检查配置"}`
                          : "未测试"}
                    </span>
                  </div>
                  <div className="gc-card-meta">
                    <span>模板：{item.templateName || item.templateId}</span>
                    <span>标识：{item.serverName}</span>
                    <span>协议：{item.template?.transport || "streamable-http"}</span>
                    {secretsList.length > 0 ? (
                      <span>已加密密钥：{secretsList.join("、")}（********）</span>
                    ) : null}
                    {testedLabel ? <span>最近测试：{testedLabel}</span> : null}
                  </div>
                </div>

                <div className="gc-card-actions">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={Boolean(item.enabled)}
                    disabled={!editable || togglingId === item.connectorId}
                    className={`gc-switch ${item.enabled ? "gc-switch-on" : ""}`}
                    onClick={() => handleToggle(item)}
                    title={editable ? (item.enabled ? "点击全局停用" : "点击全局启用") : "仅管理员可调整企业公共连接器"}
                  >
                    <span className="gc-switch-thumb" />
                    <span className="gc-switch-label">{item.enabled ? "已启用" : "已停用"}</span>
                  </button>

                  {editable ? (
                    <>
                      <button
                        type="button"
                        className="cm-btn cm-btn-sm"
                        disabled={testingId === item.connectorId}
                        onClick={() => handleTest(item)}
                      >
                        {testingId === item.connectorId ? "测试中…" : "测试连通性"}
                      </button>
                      <button type="button" className="cm-btn cm-btn-sm" onClick={() => openEditForm(item)}>
                        编辑
                      </button>
                      {confirmDeleteId === item.connectorId ? (
                        <span className="gc-confirm-inline">
                          <button type="button" className="cm-btn cm-btn-sm cm-btn-danger" onClick={() => handleDelete(item)}>
                            确认删除
                          </button>
                          <button type="button" className="cm-btn cm-btn-sm" onClick={() => setConfirmDeleteId("")}>
                            取消
                          </button>
                        </span>
                      ) : (
                        <button type="button" className="cm-btn cm-btn-sm cm-btn-danger" onClick={() => setConfirmDeleteId(item.connectorId)}>
                          删除
                        </button>
                      )}
                    </>
                  ) : null}
                </div>
              </article>
            );
          })}
        </div>
      )}
    </div>
  );
}
