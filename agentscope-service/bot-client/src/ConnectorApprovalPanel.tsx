import { useEffect, useState, type ChangeEvent } from "react";
import { api } from "./api";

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

const SAMPLE_MANIFEST = JSON.stringify(
  {
    templateId: "bio-lit-mcp",
    name: "生物文献检索 MCP",
    description: "通过 Streamable HTTP 接入院内生物文献检索服务",
    category: "信息检索",
    transport: "streamable-http",
    urlTemplate: "{{baseUrl}}/mcp",
    headersTemplate: { Authorization: "Bearer {{apiKey}}" },
    queryParamsTemplate: {},
    paramsSchema: [
      { key: "baseUrl", label: "服务地址", type: "url", required: true, secret: false, placeholder: "https://lit.internal" },
      { key: "apiKey", label: "API Key", type: "password", required: true, secret: true, placeholder: "请输入 API Key" },
    ],
  },
  null,
  2,
);

function statusLabel(status: string) {
  switch (status) {
    case "draft":
      return { text: "草稿", cls: "cm-tag" };
    case "pending":
      return { text: "待审核", cls: "cm-tag cm-tag-warning" };
    case "approved":
      return { text: "已通过", cls: "cm-tag cm-tag-success" };
    case "rejected":
      return { text: "已驳回", cls: "cm-tag cm-tag-danger" };
    default:
      return { text: status, cls: "cm-tag" };
  }
}

export function ConnectorApprovalPanel({
  mode,
  onApproved,
  onPendingCountChange,
}: {
  mode: "mine" | "admin";
  onApproved?: () => void;
  onPendingCountChange?: (count: number) => void;
}) {
  const [items, setItems] = useState<any[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  // Admin filter & reject state
  const [statusFilter, setStatusFilter] = useState("pending");
  const [rejectingId, setRejectingId] = useState("");
  const [rejectNote, setRejectNote] = useState("");

  // Developer submission editor state
  const [inputMode, setInputMode] = useState<"form" | "json">("form");
  const [editingSubId, setEditingSubId] = useState("");
  const [templateId, setTemplateId] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [category, setCategory] = useState("自定义扩展");
  const [transport, setTransport] = useState("streamable-http");
  const [urlTemplate, setUrlTemplate] = useState("{{baseUrl}}");
  const [headersJson, setHeadersJson] = useState('{"Authorization": "Bearer {{apiKey}}"}');
  const [queryJson, setQueryJson] = useState("{}");
  const [paramsSchema, setParamsSchema] = useState<ParamField[]>([
    { key: "baseUrl", label: "服务地址", type: "url", required: true, secret: false, placeholder: "https://...", defaultValue: "" },
    { key: "apiKey", label: "API Key", type: "password", required: true, secret: true, placeholder: "请输入密钥", defaultValue: "" },
  ]);
  const [manifestJsonText, setManifestJsonText] = useState(SAMPLE_MANIFEST);

  async function load() {
    setLoading(true);
    setError("");
    try {
      if (mode === "mine") {
        const res = await api.myConnectorSubmissions();
        setItems(Array.isArray(res?.items) ? res.items : []);
      } else {
        const res = await api.connectorSubmissions(statusFilter);
        setItems(Array.isArray(res?.items) ? res.items : []);
        if (typeof res?.pendingCount === "number") {
          onPendingCountChange?.(res.pendingCount);
        }
      }
    } catch (e: any) {
      setError(e?.message || "加载提交列表失败");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
  }, [mode, statusFilter]);

  function resetEditor() {
    setEditingSubId("");
    setTemplateId("");
    setName("");
    setDescription("");
    setCategory("自定义扩展");
    setTransport("streamable-http");
    setUrlTemplate("{{baseUrl}}");
    setHeadersJson('{"Authorization": "Bearer {{apiKey}}"}');
    setQueryJson("{}");
    setParamsSchema([
      { key: "baseUrl", label: "服务地址", type: "url", required: true, secret: false, placeholder: "https://...", defaultValue: "" },
      { key: "apiKey", label: "API Key", type: "password", required: true, secret: true, placeholder: "请输入密钥", defaultValue: "" },
    ]);
    setManifestJsonText(SAMPLE_MANIFEST);
  }

  function startEditSubmission(sub: any) {
    const m = sub.manifest || {};
    setEditingSubId(sub.submissionId);
    setTemplateId(m.templateId || sub.templateId || "");
    setName(m.name || "");
    setDescription(m.description || "");
    setCategory(m.category || "自定义扩展");
    setTransport(m.transport || "streamable-http");
    setUrlTemplate(m.urlTemplate || "{{baseUrl}}");
    setHeadersJson(JSON.stringify(m.headersTemplate || {}, null, 2));
    setQueryJson(JSON.stringify(m.queryParamsTemplate || {}, null, 2));
    setParamsSchema(
      Array.isArray(m.paramsSchema) && m.paramsSchema.length > 0
        ? m.paramsSchema.map((p: any) => ({
            key: p.key || "",
            label: p.label || "",
            type: p.type || (p.secret ? "password" : "text"),
            required: Boolean(p.required),
            secret: Boolean(p.secret),
            placeholder: p.placeholder || "",
            defaultValue: p.defaultValue || "",
          }))
        : [emptyParam()],
    );
    setManifestJsonText(JSON.stringify(m, null, 2));
    setNotice(`正在编辑提交 ${sub.submissionId}，修改后可保存草稿或重新提交审核。`);
    setError("");
  }

  async function handleFileUpload(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      JSON.parse(text);
      setManifestJsonText(text);
      setInputMode("json");
      setError("");
      setNotice(`已读取清单文件「${file.name}」，可核对后保存草稿或提交审核。`);
    } catch {
      setError("所选文件不是合法的 JSON 格式");
    } finally {
      e.target.value = "";
    }
  }

  async function handleSubmitDeveloper(targetStatus: "draft" | "pending") {
    setError("");
    setNotice("");
    let payload: Record<string, unknown>;
    if (inputMode === "json") {
      try {
        const parsed = JSON.parse(manifestJsonText);
        payload = { status: targetStatus, manifest: parsed };
      } catch {
        setError("JSON Manifest 格式无效，请检查语法");
        return;
      }
    } else {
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
      payload = {
        status: targetStatus,
        manifest: {
          templateId: templateId.trim(),
          name: name.trim(),
          description: description.trim(),
          category: category.trim() || "自定义扩展",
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
        },
      };
    }

    setBusy(true);
    try {
      if (editingSubId) {
        await api.updateConnectorSubmission(editingSubId, payload);
        setNotice(targetStatus === "pending" ? "已重新提交管理员审核" : "草稿已更新");
      } else {
        await api.createConnectorSubmission(payload);
        setNotice(targetStatus === "pending" ? "已提交管理员审核，审批通过后将自动上架市场" : "已保存为草稿");
      }
      resetEditor();
      await load();
    } catch (e: any) {
      setError(e?.message || "提交失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleApprove(sub: any) {
    setError("");
    setNotice("");
    setBusy(true);
    try {
      await api.approveConnectorSubmission(sub.submissionId, "审核通过并上架");
      setNotice(`已批准「${sub.manifest?.name || sub.templateId}」并同步上架连接器市场`);
      onApproved?.();
      await load();
    } catch (e: any) {
      setError(e?.message || "审批通过失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleReject(sub: any) {
    const note = rejectNote.trim();
    if (!note) {
      setError("驳回时必须填写原因");
      return;
    }
    setError("");
    setNotice("");
    setBusy(true);
    try {
      await api.rejectConnectorSubmission(sub.submissionId, note);
      setRejectingId("");
      setRejectNote("");
      setNotice(`已驳回「${sub.manifest?.name || sub.templateId}」`);
      await load();
    } catch (e: any) {
      setError(e?.message || "驳回失败");
    } finally {
      setBusy(false);
    }
  }

  if (mode === "mine") {
    return (
      <div className="cm-sub-list">
        {error && <div className="cm-banner cm-banner-error" role="alert">{error}</div>}
        {notice && <div className="cm-banner cm-banner-success">{notice}</div>}

        <section className="cm-panel">
          <div className="cm-panel-head">
            <h3>{editingSubId ? `修改提交 (${editingSubId})` : "提交新连接器 / 发起更新审批"}</h3>
            <div className="cm-pills">
              <button
                type="button"
                className={`cm-pill ${inputMode === "form" ? "active" : ""}`}
                onClick={() => setInputMode("form")}
              >
                表单填写
              </button>
              <button
                type="button"
                className={`cm-pill ${inputMode === "json" ? "active" : ""}`}
                onClick={() => setInputMode("json")}
              >
                上传 / 粘贴 JSON Manifest
              </button>
            </div>
          </div>

          <p className="cm-help">
            仅支持远程 <code>sse</code> / <code>streamable-http</code> 协议；凭据请使用{" "}
            <code>{"{{paramKey}}"}</code> 占位符并在参数 Schema 勾选「敏感密钥」，严禁硬编码真实 Token。
          </p>

          {inputMode === "json" ? (
            <div className="cm-field">
              <div className="cm-upload-row">
                <label className="cm-label" htmlFor="sub-manifest-file">从本地选择 Manifest JSON 文件</label>
                <input
                  id="sub-manifest-file"
                  type="file"
                  accept=".json,application/json"
                  onChange={handleFileUpload}
                />
              </div>
              <label className="cm-label" htmlFor="sub-manifest-json">Manifest JSON 内容</label>
              <textarea
                id="sub-manifest-json"
                className="cm-textarea"
                value={manifestJsonText}
                onChange={(e) => setManifestJsonText(e.target.value)}
              />
            </div>
          ) : (
            <>
              <div className="cm-form-grid">
                <div className="cm-field">
                  <label className="cm-label" htmlFor="sub-name">
                    连接器名称 <span className="cm-label-req">*</span>
                  </label>
                  <input
                    id="sub-name"
                    className="cm-input"
                    placeholder="如：院内知识库 MCP"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="sub-tpl-id">模板 ID（更新已有模板时填相同 ID）</label>
                  <input
                    id="sub-tpl-id"
                    className="cm-input"
                    placeholder="小写字母/数字/-，留空自动生成"
                    value={templateId}
                    onChange={(e) => setTemplateId(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="sub-cat">分类</label>
                  <input
                    id="sub-cat"
                    className="cm-input"
                    value={category}
                    onChange={(e) => setCategory(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="sub-transport">传输协议</label>
                  <select
                    id="sub-transport"
                    className="cm-select"
                    value={transport}
                    onChange={(e) => setTransport(e.target.value)}
                  >
                    <option value="streamable-http">streamable-http</option>
                    <option value="sse">sse</option>
                  </select>
                </div>
                <div className="cm-field cm-field-full">
                  <label className="cm-label" htmlFor="sub-desc">连接器简介</label>
                  <input
                    id="sub-desc"
                    className="cm-input"
                    placeholder="说明适用场景与能力边界"
                    value={description}
                    onChange={(e) => setDescription(e.target.value)}
                  />
                </div>
                <div className="cm-field cm-field-full">
                  <label className="cm-label" htmlFor="sub-url">
                    端点 URL 模板 <span className="cm-label-req">*</span>
                  </label>
                  <input
                    id="sub-url"
                    className="cm-input"
                    value={urlTemplate}
                    onChange={(e) => setUrlTemplate(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="sub-headers">Headers 模板（JSON）</label>
                  <input
                    id="sub-headers"
                    className="cm-input"
                    value={headersJson}
                    onChange={(e) => setHeadersJson(e.target.value)}
                  />
                </div>
                <div className="cm-field">
                  <label className="cm-label" htmlFor="sub-query">Query 参数模板（JSON）</label>
                  <input
                    id="sub-query"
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
                      <label className="cm-label" htmlFor={`sub-pk-${idx}`}>变量名</label>
                      <input
                        id={`sub-pk-${idx}`}
                        className="cm-input"
                        placeholder="如 apiKey"
                        value={param.key}
                        onChange={(e) =>
                          setParamsSchema((prev) =>
                            prev.map((item, i) => (i === idx ? { ...item, key: e.target.value } : item)),
                          )
                        }
                      />
                    </div>
                    <div className="cm-field">
                      <label className="cm-label" htmlFor={`sub-pl-${idx}`}>显示名称</label>
                      <input
                        id={`sub-pl-${idx}`}
                        className="cm-input"
                        placeholder="如 API Key"
                        value={param.label}
                        onChange={(e) =>
                          setParamsSchema((prev) =>
                            prev.map((item, i) => (i === idx ? { ...item, label: e.target.value } : item)),
                          )
                        }
                      />
                    </div>
                    <div className="cm-field">
                      <label className="cm-label" htmlFor={`sub-pp-${idx}`}>输入提示</label>
                      <input
                        id={`sub-pp-${idx}`}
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
            </>
          )}

          <div className="cm-form-footer">
            <button
              type="button"
              className="cm-btn cm-btn-primary"
              disabled={busy}
              onClick={() => void handleSubmitDeveloper("pending")}
            >
              {busy ? "提交中..." : editingSubId ? "重新提交审核" : "提交审核"}
            </button>
            <button
              type="button"
              className="cm-btn"
              disabled={busy}
              onClick={() => void handleSubmitDeveloper("draft")}
            >
              保存草稿
            </button>
            {editingSubId && (
              <button type="button" className="cm-btn" onClick={resetEditor}>
                取消编辑
              </button>
            )}
          </div>
        </section>

        <section className="cm-sub-list">
          <h3>我的提交记录</h3>
          {loading ? (
            <div className="cm-empty">正在加载提交记录...</div>
          ) : items.length === 0 ? (
            <div className="cm-empty">
              <strong>暂无提交记录</strong>
              <span>在上方填写表单或上传 JSON Manifest 即可提交审批。</span>
            </div>
          ) : (
            items.map((sub) => {
              const st = statusLabel(sub.status);
              return (
                <article key={sub.submissionId} className="cm-sub-card">
                  <div className="cm-card-head">
                    <div className="cm-card-title-wrap">
                      <h4 className="cm-card-title">{sub.manifest?.name || sub.templateId}</h4>
                      <div className="cm-card-id">
                        {sub.templateId} · {sub.submissionId}
                      </div>
                    </div>
                    <div className="cm-card-tags">
                      <span className="cm-tag">{sub.action === "update" ? "更新线上模板" : "新建上架"}</span>
                      <span className={st.cls}>{st.text}</span>
                    </div>
                  </div>
                  <div className="cm-card-meta">
                    <div>
                      协议：<code>{sub.manifest?.transport}</code> · 端点：<code>{sub.manifest?.urlTemplate}</code>
                    </div>
                    {sub.reviewNote && (
                      <div className={sub.status === "rejected" ? "cm-banner cm-banner-error" : "cm-banner"}>
                        审批意见：{sub.reviewNote}
                      </div>
                    )}
                  </div>
                  {(sub.status === "draft" || sub.status === "rejected") && (
                    <div className="cm-card-actions">
                      <button
                        type="button"
                        className="cm-btn cm-btn-sm cm-btn-primary"
                        onClick={() => startEditSubmission(sub)}
                      >
                        修改并重提
                      </button>
                    </div>
                  )}
                </article>
              );
            })
          )}
        </section>
      </div>
    );
  }

  // Admin approval workbench
  return (
    <div className="cm-sub-list">
      {error && <div className="cm-banner cm-banner-error" role="alert">{error}</div>}
      {notice && <div className="cm-banner cm-banner-success">{notice}</div>}

      <div className="cm-toolbar toolbar-floating">
        <div className="cm-pills">
          {[
            { id: "pending", label: "待审核" },
            { id: "approved", label: "已通过" },
            { id: "rejected", label: "已驳回" },
            { id: "all", label: "全部" },
          ].map((tab) => (
            <button
              key={tab.id}
              type="button"
              className={`cm-pill ${statusFilter === tab.id ? "active" : ""}`}
              onClick={() => setStatusFilter(tab.id)}
            >
              {tab.label}
            </button>
          ))}
        </div>
        <button type="button" className="cm-btn cm-btn-sm" onClick={() => void load()}>
          刷新列表
        </button>
      </div>

      {loading ? (
        <div className="cm-empty">正在加载审批队列...</div>
      ) : items.length === 0 ? (
        <div className="cm-empty">
          <strong>当前筛选下无记录</strong>
          <span>切换状态筛选或等待开发者提交新连接器清单。</span>
        </div>
      ) : (
        items.map((sub) => {
          const st = statusLabel(sub.status);
          const m = sub.manifest || {};
          const isRejecting = rejectingId === sub.submissionId;
          return (
            <article key={sub.submissionId} className="cm-sub-card">
              <div className="cm-card-head">
                <div className="cm-card-title-wrap">
                  <h4 className="cm-card-title">{m.name || sub.templateId}</h4>
                  <div className="cm-card-id">
                    {sub.templateId} · 提交者：{sub.submittedByName || sub.submittedBy}
                  </div>
                </div>
                <div className="cm-card-tags">
                  <span className="cm-tag">{sub.action === "update" ? "更新审批" : "新建审批"}</span>
                  <span className={st.cls}>{st.text}</span>
                </div>
              </div>

              <p className="cm-card-desc">{m.description || "无简介"}</p>

              <div className="cm-card-meta">
                <div>
                  分类：{m.category || "未分类"} · 协议：<code>{m.transport}</code> · 端点：
                  <code>{m.urlTemplate}</code>
                </div>
                <div>
                  Headers：<code>{JSON.stringify(m.headersTemplate || {})}</code>
                </div>
                <div>
                  参数 Schema：
                  {Array.isArray(m.paramsSchema) && m.paramsSchema.length > 0
                    ? m.paramsSchema
                        .map((p: any) => `${p.label || p.key}(${p.key}${p.required ? "*" : ""}${p.secret ? ",敏感" : ""})`)
                        .join("、")
                    : "无参数"}
                </div>
                {sub.reviewNote && <div>审批备注：{sub.reviewNote}</div>}
              </div>

              {sub.status === "pending" && (
                <>
                  <div className="cm-card-actions">
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm cm-btn-primary"
                      disabled={busy}
                      onClick={() => void handleApprove(sub)}
                    >
                      通过并上架
                    </button>
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm cm-btn-danger"
                      disabled={busy}
                      onClick={() => {
                        setRejectingId(isRejecting ? "" : sub.submissionId);
                        setRejectNote("");
                      }}
                    >
                      {isRejecting ? "取消驳回" : "驳回"}
                    </button>
                  </div>
                  {isRejecting && (
                    <div className="cm-reject-box">
                      <label className="cm-label" htmlFor={`rej-${sub.submissionId}`}>
                        驳回原因 <span className="cm-label-req">*</span>
                      </label>
                      <input
                        id={`rej-${sub.submissionId}`}
                        className="cm-input"
                        placeholder="请说明驳回原因，开发者修改后可重新提交"
                        value={rejectNote}
                        onChange={(e) => setRejectNote(e.target.value)}
                      />
                      <div className="cm-card-actions">
                        <button
                          type="button"
                          className="cm-btn cm-btn-sm cm-btn-danger"
                          disabled={busy}
                          onClick={() => void handleReject(sub)}
                        >
                          确认驳回
                        </button>
                        <button
                          type="button"
                          className="cm-btn cm-btn-sm"
                          onClick={() => {
                            setRejectingId("");
                            setRejectNote("");
                          }}
                        >
                          取消
                        </button>
                      </div>
                    </div>
                  )}
                </>
              )}
            </article>
          );
        })
      )}
    </div>
  );
}
