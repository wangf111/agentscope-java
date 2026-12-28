import { useEffect, useMemo, useState } from "react";
import { api } from "./api";
import { ConnectorApprovalPanel } from "./ConnectorApprovalPanel";
import { GlobalConnectorsPanel } from "./GlobalConnectorsPanel";

type ParamField = {
  key: string;
  label: string;
  type: string;
  required: boolean;
  secret: boolean;
  placeholder: string;
  defaultValue: string;
};

const emptyParam = (): ParamField => ({
  key: "",
  label: "",
  type: "text",
  required: true,
  secret: false,
  placeholder: "",
  defaultValue: "",
});

export function ConnectorMarketplaceView({
  isAdmin,
  canManageTemplates,
  canReview,
  onBack,
}: {
  isAdmin: boolean;
  canManageTemplates?: boolean;
  canReview?: boolean;
  onBack: () => void;
}) {
  const allowTemplates = canManageTemplates ?? isAdmin;
  const allowReview = canReview ?? isAdmin;
  const [activeTab, setActiveTab] = useState<"global" | "browse" | "mine" | "admin">("global");
  const [presetGlobalTemplateId, setPresetGlobalTemplateId] = useState("");
  const [pendingCount, setPendingCount] = useState(0);
  const [templates, setTemplates] = useState<any[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [category, setCategory] = useState("全部");
  const [searchInput, setSearchInput] = useState("");
  const [searchQuery, setSearchQuery] = useState("");
  const [showCreate, setShowCreate] = useState(false);
  const [detailTpl, setDetailTpl] = useState<any | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState("");

  // Admin direct publish form state
  const [templateId, setTemplateId] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [catInput, setCatInput] = useState("自定义扩展");
  const [transport, setTransport] = useState("streamable-http");
  const [urlTemplate, setUrlTemplate] = useState("{{baseUrl}}");
  const [headersJson, setHeadersJson] = useState('{"Authorization": "Bearer {{apiKey}}"}');
  const [queryJson, setQueryJson] = useState("{}");
  const [paramsSchema, setParamsSchema] = useState<ParamField[]>([
    { key: "baseUrl", label: "服务地址", type: "url", required: true, secret: false, placeholder: "https://...", defaultValue: "" },
    { key: "apiKey", label: "API Key", type: "password", required: true, secret: true, placeholder: "请输入密钥", defaultValue: "" },
  ]);
  const [saving, setSaving] = useState(false);

  async function load() {
    setLoading(true);
    setError("");
    try {
      const data = await api.connectorTemplates(allowTemplates || allowReview);
      setTemplates(Array.isArray(data?.items) ? data.items : []);
      if (allowReview) {
        try {
          const subRes = await api.connectorSubmissions("pending");
          if (typeof subRes?.pendingCount === "number") {
            setPendingCount(subRes.pendingCount);
          }
        } catch {
          // Non-blocking badge fetch
        }
      }
    } catch (e: any) {
      setError(e?.message || "加载连接器市场失败");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
  }, [allowTemplates, allowReview]);

  useEffect(() => {
    if (!detailTpl) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setDetailTpl(null);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [detailTpl]);

  const categories = useMemo(() => {
    const set = new Set<string>(["全部"]);
    for (const t of templates) {
      if (t.category) set.add(t.category);
    }
    return [...set];
  }, [templates]);

  const filtered = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return templates.filter((t) => {
      if (category !== "全部" && t.category !== category) return false;
      if (!q) return true;
      const hay = `${t.name || ""} ${t.templateId || ""} ${t.description || ""} ${t.category || ""} ${t.transport || ""}`.toLowerCase();
      return hay.includes(q);
    });
  }, [templates, category, searchQuery]);

  async function handleCreate() {
    setError("");
    setNotice("");
    let headersTemplate: Record<string, string> = {};
    let queryParamsTemplate: Record<string, string> = {};
    try {
      headersTemplate = headersJson.trim() ? JSON.parse(headersJson) : {};
    } catch {
      setError("Headers 模板 JSON 格式无效");
      return;
    }
    try {
      queryParamsTemplate = queryJson.trim() ? JSON.parse(queryJson) : {};
    } catch {
      setError("Query 参数模板 JSON 格式无效");
      return;
    }
    setSaving(true);
    try {
      await api.createConnectorTemplate({
        templateId: templateId.trim(),
        name: name.trim(),
        description: description.trim(),
        category: catInput.trim() || "自定义扩展",
        transport,
        urlTemplate: urlTemplate.trim(),
        headersTemplate,
        queryParamsTemplate,
        paramsSchema: paramsSchema
          .filter((p) => p.key.trim())
          .map((p) => ({
            key: p.key.trim(),
            label: p.label.trim() || p.key.trim(),
            type: p.secret ? "password" : p.type || "text",
            required: p.required,
            secret: p.secret,
            placeholder: p.placeholder.trim(),
            defaultValue: p.secret ? "" : p.defaultValue.trim(),
          })),
        published: true,
      });
      setNotice("连接器模板已直接上架");
      setShowCreate(false);
      setTemplateId("");
      setName("");
      setDescription("");
      await load();
    } catch (e: any) {
      setError(e?.message || "上架失败");
    } finally {
      setSaving(false);
    }
  }

  async function togglePublish(tpl: any) {
    setError("");
    setNotice("");
    try {
      await api.updateConnectorTemplate(tpl.templateId, { published: !tpl.published });
      setNotice(tpl.published ? `已下架「${tpl.name}」` : `已重新上架「${tpl.name}」`);
      await load();
    } catch (e: any) {
      setError(e?.message || "更新状态失败");
    }
  }

  async function confirmRemove(tpl: any) {
    setError("");
    setNotice("");
    try {
      await api.deleteConnectorTemplate(tpl.templateId);
      setConfirmDeleteId("");
      if (detailTpl?.templateId === tpl.templateId) setDetailTpl(null);
      setNotice(`已删除「${tpl.name}」`);
      await load();
    } catch (e: any) {
      setError(e?.message || "删除失败");
    }
  }

  return (
    <div className="cm-page">
      <header className="cm-header">
        <div className="cm-header-text">
          <h2>连接器中心</h2>
          <p>全局开启后全平台所有 Bot 默认可用，无需逐个 Bot 重复配置；如需收敛权限可在单个 Bot 右侧栏按需设置白名单。</p>
        </div>
        <div className="cm-header-actions">
          {allowTemplates && activeTab === "browse" && (
            <button
              type="button"
              className="cm-btn cm-btn-primary"
              onClick={() => setShowCreate((v) => !v)}
            >
              {showCreate ? "收起直接上架" : "+ 直接上架"}
            </button>
          )}
          <button type="button" className="cm-btn" onClick={onBack}>
            返回 Bot 广场
          </button>
        </div>
      </header>

      <nav className="cm-tabs" aria-label="连接器中心视图切换">
        <button
          type="button"
          className={`cm-tab ${activeTab === "global" ? "active" : ""}`}
          onClick={() => setActiveTab("global")}
        >
          全局连接器
        </button>
        <button
          type="button"
          className={`cm-tab ${activeTab === "browse" ? "active" : ""}`}
          onClick={() => setActiveTab("browse")}
        >
          连接器市场
        </button>
        {allowTemplates && (
          <button
            type="button"
            className={`cm-tab ${activeTab === "mine" ? "active" : ""}`}
            onClick={() => setActiveTab("mine")}
          >
            我的提交
          </button>
        )}
        {allowReview && (
          <button
            type="button"
            className={`cm-tab ${activeTab === "admin" ? "active" : ""}`}
            onClick={() => setActiveTab("admin")}
          >
            审批工作台
            {pendingCount > 0 && <span className="cm-badge-count">{pendingCount}</span>}
          </button>
        )}
      </nav>

      {activeTab === "global" && (
        <GlobalConnectorsPanel
          templates={templates}
          initialTemplateId={presetGlobalTemplateId}
          onClearInitialTemplate={() => setPresetGlobalTemplateId("")}
        />
      )}

      {activeTab === "mine" && allowTemplates && (
        <ConnectorApprovalPanel mode="mine" onApproved={() => void load()} />
      )}

      {activeTab === "admin" && allowReview && (
        <ConnectorApprovalPanel
          mode="admin"
          onApproved={() => void load()}
          onPendingCountChange={(c) => setPendingCount(c)}
        />
      )}

      {activeTab === "browse" && (
        <>
          {error && <div className="cm-banner cm-banner-error" role="alert">{error}</div>}
          {notice && <div className="cm-banner cm-banner-success">{notice}</div>}

          {showCreate && allowTemplates && (
            <section className="cm-panel">
              <div className="cm-panel-head">
                <h3>管理员直接上架连接器模板</h3>
              </div>
              <div className="cm-form-grid">
                <div className="cm-field">
                  <label className="cm-label" htmlFor="cm-create-name">
                    连接器名称 <span className="cm-label-req">*</span>
                  </label>
                  <input
                    id="cm-create-name"
                    className="cm-input"
                    placeholder="如：内部知识库 MCP"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="cm-create-id">模板 ID（可选）</label>
                  <input
                    id="cm-create-id"
                    className="cm-input"
                    placeholder="小写字母/数字/-，留空自动生成"
                    value={templateId}
                    onChange={(e) => setTemplateId(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="cm-create-cat">分类</label>
                  <input
                    id="cm-create-cat"
                    className="cm-input"
                    value={catInput}
                    onChange={(e) => setCatInput(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="cm-create-transport">传输协议</label>
                  <select
                    id="cm-create-transport"
                    className="cm-select"
                    value={transport}
                    onChange={(e) => setTransport(e.target.value)}
                  >
                    <option value="streamable-http">streamable-http</option>
                    <option value="sse">sse</option>
                  </select>
                </div>
                <div className="cm-field cm-field-full">
                  <label className="cm-label" htmlFor="cm-create-desc">连接器简介</label>
                  <input
                    id="cm-create-desc"
                    className="cm-input"
                    placeholder="简明描述该连接器的用途"
                    value={description}
                    onChange={(e) => setDescription(e.target.value)}
                  />
                </div>
                <div className="cm-field cm-field-full">
                  <label className="cm-label" htmlFor="cm-create-url">
                    端点 URL 模板 <span className="cm-label-req">*</span>
                  </label>
                  <input
                    id="cm-create-url"
                    className="cm-input"
                    value={urlTemplate}
                    onChange={(e) => setUrlTemplate(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="cm-create-headers">Headers 模板（JSON）</label>
                  <input
                    id="cm-create-headers"
                    className="cm-input"
                    value={headersJson}
                    onChange={(e) => setHeadersJson(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="cm-create-query">Query 参数模板（JSON）</label>
                  <input
                    id="cm-create-query"
                    className="cm-input"
                    value={queryJson}
                    onChange={(e) => setQueryJson(e.target.value)}
                  />
                </div>
              </div>

              <div className="cm-schema-box">
                <div className="cm-schema-head">
                  <strong className="cm-label">参数表单 Schema</strong>
                  <button
                    type="button"
                    className="cm-btn cm-btn-sm"
                    onClick={() => setParamsSchema((prev) => [...prev, emptyParam()])}
                  >
                    + 添加参数项
                  </button>
                </div>
                {paramsSchema.map((param, idx) => (
                  <div key={idx} className="cm-schema-row">
                    <div className="cm-field">
                      <label className="cm-label" htmlFor={`cm-pk-${idx}`}>变量名</label>
                      <input
                        id={`cm-pk-${idx}`}
                        className="cm-input"
                        placeholder="如 baseUrl"
                        value={param.key}
                        onChange={(e) =>
                          setParamsSchema((prev) =>
                            prev.map((item, i) => (i === idx ? { ...item, key: e.target.value } : item)),
                          )
                        }
                      />
                    </div>
                    <div className="cm-field">
                      <label className="cm-label" htmlFor={`cm-pl-${idx}`}>显示名称</label>
                      <input
                        id={`cm-pl-${idx}`}
                        className="cm-input"
                        placeholder="如 服务地址"
                        value={param.label}
                        onChange={(e) =>
                          setParamsSchema((prev) =>
                            prev.map((item, i) => (i === idx ? { ...item, label: e.target.value } : item)),
                          )
                        }
                      />
                    </div>
                    <div className="cm-field">
                      <label className="cm-label" htmlFor={`cm-pp-${idx}`}>输入提示</label>
                      <input
                        id={`cm-pp-${idx}`}
                        className="cm-input"
                        placeholder="placeholder"
                        value={param.placeholder}
                        onChange={(e) =>
                          setParamsSchema((prev) =>
                            prev.map((item, i) => (i === idx ? { ...item, placeholder: e.target.value } : item)),
                          )
                        }
                      />
                    </div>
                    <label className="cm-check-label">
                      <input
                        type="checkbox"
                        checked={param.required}
                        onChange={(e) =>
                          setParamsSchema((prev) =>
                            prev.map((item, i) => (i === idx ? { ...item, required: e.target.checked } : item)),
                          )
                        }
                      />
                      必填
                    </label>
                    <label className="cm-check-label">
                      <input
                        type="checkbox"
                        checked={param.secret}
                        onChange={(e) =>
                          setParamsSchema((prev) =>
                            prev.map((item, i) =>
                              i === idx ? { ...item, secret: e.target.checked, type: e.target.checked ? "password" : "text" } : item,
                            ),
                          )
                        }
                      />
                      敏感密钥
                    </label>
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm cm-btn-danger"
                      onClick={() => setParamsSchema((prev) => prev.filter((_, i) => i !== idx))}
                    >
                      删除
                    </button>
                  </div>
                ))}
              </div>

              <div className="cm-form-footer">
                <button
                  type="button"
                  className="cm-btn cm-btn-primary"
                  disabled={saving}
                  onClick={() => void handleCreate()}
                >
                  {saving ? "上架中..." : "确认上架"}
                </button>
                <button type="button" className="cm-btn" onClick={() => setShowCreate(false)}>
                  取消
                </button>
              </div>
            </section>
          )}

          <div className="cm-toolbar toolbar-floating">
            <div className="cm-pills" role="tablist" aria-label="连接器分类筛选">
              {categories.map((cat) => (
                <button
                  key={cat}
                  type="button"
                  role="tab"
                  aria-selected={category === cat}
                  className={`cm-pill ${category === cat ? "active" : ""}`}
                  onClick={() => setCategory(cat)}
                >
                  {cat}
                </button>
              ))}
            </div>
            <div className="cm-search">
              <input
                type="search"
                className="cm-search-input"
                aria-label="搜索连接器"
                placeholder="搜索名称、ID 或简介（回车）"
                value={searchInput}
                onChange={(e) => {
                  setSearchInput(e.target.value);
                  setSearchQuery(e.target.value);
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter") setSearchQuery(searchInput);
                }}
              />
              {(searchInput || searchQuery) && (
                <button
                  type="button"
                  className="cm-search-clear"
                  onClick={() => {
                    setSearchInput("");
                    setSearchQuery("");
                  }}
                >
                  清空
                </button>
              )}
            </div>
          </div>

          {loading ? (
            <div className="cm-empty">正在加载连接器模板...</div>
          ) : templates.length === 0 ? (
            <div className="cm-empty">
              <strong>连接器市场暂无已上架模板</strong>
              <span>管理员可直接上架，或开发者前往「我的提交」上传 Manifest 审批。</span>
            </div>
          ) : filtered.length === 0 ? (
            <div className="cm-empty">
              <strong>未找到匹配的连接器</strong>
              <span>尝试更换搜索关键词或切换回「全部」分类。</span>
              <button
                type="button"
                className="cm-btn cm-btn-sm"
                onClick={() => {
                  setCategory("全部");
                  setSearchInput("");
                  setSearchQuery("");
                }}
              >
                重置筛选
              </button>
            </div>
          ) : (
            <div className="cm-grid">
              {filtered.map((tpl) => {
                const statusTag = !tpl.published
                  ? { label: "已下架", cls: "cm-tag cm-tag-warning" }
                  : tpl.builtin
                    ? { label: "官方预置", cls: "cm-tag cm-tag-accent" }
                    : { label: "社区上架", cls: "cm-tag cm-tag-success" };
                const isConfirming = confirmDeleteId === tpl.templateId;
                const isPersonalOnly =
                  Array.isArray(tpl.allowedScopes) &&
                  tpl.allowedScopes.length > 0 &&
                  !tpl.allowedScopes.includes("org") &&
                  tpl.allowedScopes.includes("personal");
                const supportsTokenExchange = Array.isArray(tpl.authConfig?.supportedModes) &&
                  tpl.authConfig.supportedModes.includes("oauth2_token_exchange");
                return (
                  <article key={tpl.templateId} className="cm-card">
                    <div className="cm-card-head">
                      <div className="cm-card-title-wrap">
                        <h3 className="cm-card-title">{tpl.name}</h3>
                        <div className="cm-card-id">{tpl.templateId}</div>
                      </div>
                      <div className="cm-card-tags">
                        <span className="cm-tag">{tpl.category || "未分类"}</span>
                        {isPersonalOnly ? <span className="cm-tag cm-tag-personal">仅限个人</span> : null}
                        {supportsTokenExchange ? <span className="cm-tag cm-tag-exchange">RFC 8693 换票</span> : null}
                        <span className={statusTag.cls}>{statusTag.label}</span>
                      </div>
                    </div>

                    <p className="cm-card-desc">{tpl.description || "远程 MCP 连接器模板"}</p>

                    <div className="cm-card-meta">
                      <div>
                        协议：<code>{tpl.transport}</code> · 参数项：
                        <span className="num">{Array.isArray(tpl.paramsSchema) ? tpl.paramsSchema.length : 0}</span>
                      </div>
                      <div>
                        端点：<code>{tpl.urlTemplate}</code>
                      </div>
                    </div>

                    <div className="cm-card-foot">
                      <div className="cm-card-actions">
                        {tpl.published && (
                          <button
                            type="button"
                            className="cm-btn cm-btn-sm cm-btn-primary"
                            onClick={() => {
                              setPresetGlobalTemplateId(tpl.templateId);
                              setActiveTab("global");
                            }}
                          >
                            {isPersonalOnly ? "配置个人连接器" : "启用到全局"}
                          </button>
                        )}
                        <button
                          type="button"
                          className="cm-btn cm-btn-sm"
                          onClick={() => setDetailTpl(tpl)}
                        >
                          查看详情
                        </button>
                        {allowTemplates && (
                          <button
                            type="button"
                            className="cm-btn cm-btn-sm"
                            onClick={() => void togglePublish(tpl)}
                          >
                            {tpl.published ? "下架" : "重新上架"}
                          </button>
                        )}
                        {allowTemplates && !tpl.builtin && !isConfirming && (
                          <button
                            type="button"
                            className="cm-btn cm-btn-sm cm-btn-danger"
                            onClick={() => setConfirmDeleteId(tpl.templateId)}
                          >
                            删除
                          </button>
                        )}
                      </div>
                      {isConfirming && (
                        <div className="cm-confirm-bar">
                          <span>确认永久删除「{tpl.name}」？</span>
                          <div className="cm-confirm-actions">
                            <button
                              type="button"
                              className="cm-btn cm-btn-sm cm-btn-danger"
                              onClick={() => void confirmRemove(tpl)}
                            >
                              确认删除
                            </button>
                            <button
                              type="button"
                              className="cm-btn cm-btn-sm"
                              onClick={() => setConfirmDeleteId("")}
                            >
                              取消
                            </button>
                          </div>
                        </div>
                      )}
                    </div>
                  </article>
                );
              })}
            </div>
          )}
        </>
      )}

      {detailTpl && (
        <div
          className="cm-drawer-backdrop"
          role="dialog"
          aria-modal="true"
          aria-label={`${detailTpl.name} 详情`}
          onClick={(e) => {
            if (e.target === e.currentTarget) setDetailTpl(null);
          }}
        >
          <aside className="cm-drawer">
            <div className="cm-drawer-head toolbar-floating">
              <div>
                <h3 className="cm-card-title">{detailTpl.name}</h3>
                <div className="cm-card-id">{detailTpl.templateId}</div>
              </div>
              <button type="button" className="cm-btn cm-btn-sm" onClick={() => setDetailTpl(null)}>
                关闭 (Esc)
              </button>
            </div>
            <div className="cm-drawer-body">
              <div className="cm-card-tags">
                <span className="cm-tag">{detailTpl.category || "未分类"}</span>
                <span className="cm-tag">{detailTpl.transport}</span>
                <span className={detailTpl.builtin ? "cm-tag cm-tag-accent" : "cm-tag cm-tag-success"}>
                  {detailTpl.builtin ? "官方预置" : "社区上架"}
                </span>
              </div>
              <div className="cm-drawer-section">
                <h4>简介</h4>
                <p className="cm-card-desc">{detailTpl.description || "无简介"}</p>
              </div>
              <div className="cm-drawer-section">
                <h4>端点 URL 模板</h4>
                <pre className="cm-code-block">{detailTpl.urlTemplate}</pre>
              </div>
              <div className="cm-drawer-section">
                <h4>Headers 模板</h4>
                <pre className="cm-code-block">{JSON.stringify(detailTpl.headersTemplate || {}, null, 2)}</pre>
              </div>
              <div className="cm-drawer-section">
                <h4>参数 Schema</h4>
                <pre className="cm-code-block">{JSON.stringify(detailTpl.paramsSchema || [], null, 2)}</pre>
              </div>
              <div className="cm-drawer-section">
                <h4>元信息</h4>
                <div className="cm-card-meta">
                  <div>创建者：{detailTpl.createdBy || "system"}</div>
                  <div>状态：{detailTpl.published ? "已上架" : "已下架"}</div>
                </div>
              </div>
            </div>
          </aside>
        </div>
      )}
    </div>
  );
}
