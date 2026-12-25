import { useEffect, useMemo, useState } from "react";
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

export function ConnectorMarketplaceView({
  isAdmin,
  onBack,
}: {
  isAdmin: boolean;
  onBack: () => void;
}) {
  const [templates, setTemplates] = useState<any[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [category, setCategory] = useState("全部");
  const [showCreate, setShowCreate] = useState(false);

  // Create form state (admin only)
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
      const data = await api.connectorTemplates(isAdmin);
      setTemplates(Array.isArray(data?.items) ? data.items : []);
    } catch (e: any) {
      setError(e?.message || "加载连接器市场失败");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
  }, [isAdmin]);

  const categories = useMemo(() => {
    const set = new Set<string>(["全部"]);
    for (const t of templates) {
      if (t.category) set.add(t.category);
    }
    return [...set];
  }, [templates]);

  const visible = useMemo(() => {
    if (category === "全部") return templates;
    return templates.filter((t) => t.category === category);
  }, [templates, category]);

  async function handleCreate() {
    setError("");
    setNotice("");
    let headersTemplate: Record<string, string> = {};
    let queryParamsTemplate: Record<string, string> = {};
    try {
      headersTemplate = headersJson.trim() ? JSON.parse(headersJson) : {};
      queryParamsTemplate = queryJson.trim() ? JSON.parse(queryJson) : {};
    } catch {
      setError("Headers 或 Query 参数模板必须为合法 JSON 对象");
      return;
    }
    const cleanSchema = paramsSchema
      .filter((p) => p.key.trim())
      .map((p) => ({
        ...p,
        key: p.key.trim(),
        label: p.label.trim() || p.key.trim(),
        type: p.secret ? "password" : p.type || "text",
      }));
    setSaving(true);
    try {
      await api.createConnectorTemplate({
        templateId: templateId.trim() || undefined,
        name: name.trim(),
        description: description.trim(),
        category: catInput.trim() || "自定义扩展",
        transport,
        urlTemplate: urlTemplate.trim(),
        headersTemplate,
        queryParamsTemplate,
        paramsSchema: cleanSchema,
        published: true,
      });
      setNotice("连接器模板已上架");
      setShowCreate(false);
      setTemplateId("");
      setName("");
      setDescription("");
      await load();
    } catch (e: any) {
      setError(e?.message || "上架连接器失败");
    } finally {
      setSaving(false);
    }
  }

  async function handleTogglePublish(tpl: any) {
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

  async function handleDelete(tpl: any) {
    if (!window.confirm(`确认删除连接器模板「${tpl.name}」？`)) return;
    setError("");
    setNotice("");
    try {
      await api.deleteConnectorTemplate(tpl.templateId);
      setNotice(`已删除「${tpl.name}」`);
      await load();
    } catch (e: any) {
      setError(e?.message || "删除模板失败");
    }
  }

  return (
    <div className="plaza" style={{ padding: "24px", overflowY: "auto" }}>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 16, gap: 12, flexWrap: "wrap" }}>
        <div>
          <h2 style={{ margin: 0 }}>连接器市场</h2>
          <div className="muted" style={{ marginTop: 4 }}>
            浏览可用 MCP 连接器模板；在任意 Bot 的详情右侧栏可一键选配、填写参数并随时开启或关闭。
          </div>
        </div>
        <div style={{ display: "flex", gap: 8 }}>
          {isAdmin ? (
            <button className="primary" onClick={() => setShowCreate((v) => !v)}>
              {showCreate ? "收起上架表单" : "+ 上架新连接器"}
            </button>
          ) : null}
          <button className="chip" onClick={onBack}>返回 Bot 广场</button>
        </div>
      </div>

      {error ? <div className="error" style={{ marginBottom: 12 }}>{error}</div> : null}
      {notice ? <div className="muted" style={{ marginBottom: 12, color: "#15803d" }}>{notice}</div> : null}

      {isAdmin && showCreate ? (
        <div
          style={{
            border: "1px solid #d1d5db",
            borderRadius: 10,
            padding: 16,
            marginBottom: 20,
            background: "#f9fafb",
          }}
        >
          <h3 style={{ marginTop: 0 }}>上架新连接器模板</h3>
          <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 10 }}>
            <input className="field" value={name} onChange={(e) => setName(e.target.value)} placeholder="连接器名称（必填，如：内部知识库 MCP）" aria-label="连接器名称" />
            <input className="field" value={templateId} onChange={(e) => setTemplateId(e.target.value)} placeholder="模板 ID（可选，小写字母/数字/-）" aria-label="模板 ID" />
            <input className="field" value={catInput} onChange={(e) => setCatInput(e.target.value)} placeholder="分类（如：研发协作 / 信息检索）" aria-label="分类" />
            <select className="field" value={transport} onChange={(e) => setTransport(e.target.value)} aria-label="协议类型">
              <option value="streamable-http">streamable-http</option>
              <option value="sse">sse</option>
              <option value="http">http</option>
            </select>
            <input className="field" style={{ gridColumn: "1 / -1" }} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="连接器简介" aria-label="连接器简介" />
            <input className="field" style={{ gridColumn: "1 / -1" }} value={urlTemplate} onChange={(e) => setUrlTemplate(e.target.value)} placeholder="URL 模板（如 {{baseUrl}} 或 https://api.example.com/mcp）" aria-label="URL 模板" />
            <input className="field" value={headersJson} onChange={(e) => setHeadersJson(e.target.value)} placeholder='Headers 模板 JSON，如 {"Authorization":"Bearer {{apiKey}}"}' aria-label="Headers 模板" />
            <input className="field" value={queryJson} onChange={(e) => setQueryJson(e.target.value)} placeholder="Query 参数模板 JSON，如 {}" aria-label="Query 模板" />
          </div>

          <div style={{ marginTop: 12 }}>
            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 6 }}>
              <strong>参数表单 Schema</strong>
              <button className="chip" type="button" onClick={() => setParamsSchema((prev) => [...prev, emptyParam()])}>
                + 添加参数项
              </button>
            </div>
            {paramsSchema.map((param, idx) => (
              <div key={idx} style={{ display: "grid", gridTemplateColumns: "1fr 1fr 1fr auto auto auto", gap: 6, alignItems: "center", marginBottom: 6 }}>
                <input
                  className="field"
                  value={param.key}
                  onChange={(e) => setParamsSchema((prev) => prev.map((p, i) => (i === idx ? { ...p, key: e.target.value } : p)))}
                  placeholder="参数 key"
                />
                <input
                  className="field"
                  value={param.label}
                  onChange={(e) => setParamsSchema((prev) => prev.map((p, i) => (i === idx ? { ...p, label: e.target.value } : p)))}
                  placeholder="显示标签"
                />
                <input
                  className="field"
                  value={param.placeholder}
                  onChange={(e) => setParamsSchema((prev) => prev.map((p, i) => (i === idx ? { ...p, placeholder: e.target.value } : p)))}
                  placeholder="占位提示"
                />
                <label style={{ fontSize: 12, display: "flex", alignItems: "center", gap: 4 }}>
                  <input
                    type="checkbox"
                    checked={param.required}
                    onChange={(e) => setParamsSchema((prev) => prev.map((p, i) => (i === idx ? { ...p, required: e.target.checked } : p)))}
                  />
                  必填
                </label>
                <label style={{ fontSize: 12, display: "flex", alignItems: "center", gap: 4 }}>
                  <input
                    type="checkbox"
                    checked={param.secret}
                    onChange={(e) =>
                      setParamsSchema((prev) =>
                        prev.map((p, i) =>
                          i === idx ? { ...p, secret: e.target.checked, type: e.target.checked ? "password" : "text" } : p,
                        ),
                      )
                    }
                  />
                  敏感密钥
                </label>
                <button className="chip" type="button" onClick={() => setParamsSchema((prev) => prev.filter((_, i) => i !== idx))}>
                  删除
                </button>
              </div>
            ))}
          </div>

          <div style={{ marginTop: 12, display: "flex", gap: 8 }}>
            <button className="primary" type="button" disabled={saving || !name.trim()} onClick={() => void handleCreate()}>
              {saving ? "提交中..." : "确认上架"}
            </button>
            <button className="chip" type="button" onClick={() => setShowCreate(false)}>取消</button>
          </div>
        </div>
      ) : null}

      <div style={{ display: "flex", gap: 8, marginBottom: 16, flexWrap: "wrap" }}>
        {categories.map((cat) => (
          <button
            key={cat}
            className={category === cat ? "primary" : "chip"}
            onClick={() => setCategory(cat)}
          >
            {cat}
          </button>
        ))}
      </div>

      {loading ? (
        <div className="muted">加载中...</div>
      ) : visible.length === 0 ? (
        <div className="muted">暂无连接器模板</div>
      ) : (
        <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))", gap: 14 }}>
          {visible.map((tpl) => (
            <div
              key={tpl.templateId}
              style={{
                border: "1px solid #e5e7eb",
                borderRadius: 10,
                padding: 14,
                background: "#fff",
                display: "flex",
                flexDirection: "column",
                gap: 8,
              }}
            >
              <div style={{ display: "flex", justifyContent: "space-between", alignItems: "flex-start", gap: 8 }}>
                <div>
                  <strong style={{ fontSize: 15 }}>{tpl.name}</strong>
                  <div className="muted" style={{ fontSize: 12 }}>{tpl.templateId}</div>
                </div>
                <div style={{ display: "flex", gap: 4, flexWrap: "wrap", justifyContent: "flex-end" }}>
                  <span className="chip" style={{ fontSize: 11 }}>{tpl.category}</span>
                  <span className="chip" style={{ fontSize: 11 }}>{tpl.transport}</span>
                  {tpl.builtin ? <span className="chip" style={{ fontSize: 11 }}>官方预置</span> : null}
                  {!tpl.published ? <span className="chip" style={{ fontSize: 11, color: "#b91c1c" }}>已下架</span> : null}
                </div>
              </div>
              <div style={{ fontSize: 13, color: "#374151" }}>{tpl.description || "无简介"}</div>
              <div className="muted" style={{ fontSize: 12 }}>
                端点模板：<code>{tpl.urlTemplate}</code>
              </div>
              <div style={{ fontSize: 12, color: "#4b5563" }}>
                参数项：
                {(tpl.paramsSchema || []).length === 0
                  ? "无需参数"
                  : (tpl.paramsSchema || [])
                      .map((p: any) => `${p.label || p.key}${p.required ? "*" : ""}${p.secret ? "(敏感)" : ""}`)
                      .join("、")}
              </div>
              {isAdmin ? (
                <div style={{ display: "flex", gap: 8, marginTop: "auto", paddingTop: 6 }}>
                  <button className="chip" onClick={() => void handleTogglePublish(tpl)}>
                    {tpl.published ? "下架" : "重新上架"}
                  </button>
                  {!tpl.builtin ? (
                    <button className="chip" style={{ color: "#b91c1c" }} onClick={() => void handleDelete(tpl)}>
                      删除
                    </button>
                  ) : null}
                </div>
              ) : null}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
