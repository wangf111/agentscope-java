import { useEffect, useState } from "react";
import { api } from "./api";

export function BotConnectorsSection({
  agentId,
  mcpServers,
  setMcpServers,
  mcpName,
  setMcpName,
  mcpUrl,
  setMcpUrl,
  mcpError,
  setMcpError,
}: {
  agentId: string;
  mcpServers: any[];
  setMcpServers: (next: any[]) => void;
  mcpName: string;
  setMcpName: (val: string) => void;
  mcpUrl: string;
  setMcpUrl: (val: string) => void;
  mcpError: string;
  setMcpError: (val: string) => void;
}) {
  const [bindings, setBindings] = useState<any[]>([]);
  const [templates, setTemplates] = useState<any[]>([]);
  const [connError, setConnError] = useState("");
  const [connNotice, setConnNotice] = useState("");
  const [addOpen, setAddOpen] = useState(false);
  const [selectedTplId, setSelectedTplId] = useState("");
  const [serverName, setServerName] = useState("");
  const [addValues, setAddValues] = useState<Record<string, string>>({});
  const [editingId, setEditingId] = useState("");
  const [editValues, setEditValues] = useState<Record<string, string>>({});
  const [legacyOpen, setLegacyOpen] = useState(false);
  const [busy, setBusy] = useState(false);

  async function refreshConnectors() {
    setConnError("");
    try {
      const [bRes, tRes] = await Promise.all([
        api.botConnectors(agentId),
        api.connectorTemplates(false),
      ]);
      setBindings(Array.isArray(bRes?.items) ? bRes.items : []);
      const list = Array.isArray(tRes?.items) ? tRes.items : [];
      setTemplates(list);
      if (!selectedTplId && list.length > 0) {
        setSelectedTplId(list[0].templateId);
      }
    } catch (e: any) {
      setConnError(e?.message || "加载连接器失败");
    }
  }

  useEffect(() => {
    void refreshConnectors();
  }, [agentId]);

  const selectedTpl = templates.find((t) => t.templateId === selectedTplId) || templates[0];

  async function handleConnect() {
    if (!selectedTpl) return;
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      await api.createBotConnector(agentId, {
        templateId: selectedTpl.templateId,
        serverName: serverName.trim() || undefined,
        enabled: true,
        values: addValues,
      });
      setAddOpen(false);
      setServerName("");
      setAddValues({});
      setConnNotice(`已连接「${selectedTpl.name}」`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "连接失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleToggle(binding: any) {
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      const nextEnabled = !binding.enabled;
      await api.patchBotConnector(agentId, binding.bindingId, { enabled: nextEnabled });
      setConnNotice(nextEnabled ? `已启用「${binding.serverName}」` : `已关闭「${binding.serverName}」（保留参数，对话不再尝试连接）`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "切换状态失败");
    } finally {
      setBusy(false);
    }
  }

  function startEdit(binding: any) {
    if (editingId === binding.bindingId) {
      setEditingId("");
      setEditValues({});
      return;
    }
    const init: Record<string, string> = {};
    for (const p of binding.template?.paramsSchema || []) {
      if (p.secret) {
        init[p.key] = "";
      } else {
        init[p.key] = binding.params?.[p.key] || "";
      }
    }
    setEditingId(binding.bindingId);
    setEditValues(init);
  }

  async function handleSaveEdit(binding: any) {
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      const params: Record<string, string> = {};
      const secrets: Record<string, string> = {};
      for (const p of binding.template?.paramsSchema || []) {
        const val = (editValues[p.key] || "").trim();
        if (p.secret) {
          if (val) secrets[p.key] = val;
        } else {
          params[p.key] = val;
        }
      }
      await api.patchBotConnector(agentId, binding.bindingId, { params, secrets });
      setEditingId("");
      setEditValues({});
      setConnNotice(`已更新「${binding.serverName}」参数`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "保存参数失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleUnbind(binding: any) {
    if (!window.confirm(`确认解绑连接器「${binding.serverName}」？`)) return;
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      await api.deleteBotConnector(agentId, binding.bindingId);
      setConnNotice(`已解绑「${binding.serverName}」`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "解绑失败");
    } finally {
      setBusy(false);
    }
  }

  return (
    <section>
      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 8 }}>
        <h3 style={{ margin: 0 }}>连接器（MCP）</h3>
        <button
          className="primary"
          type="button"
          onClick={() => {
            setAddOpen((v) => !v);
            setConnError("");
          }}
        >
          {addOpen ? "收起选配" : "+ 从连接器市场添加"}
        </button>
      </div>
      <div className="muted" style={{ marginTop: 4, marginBottom: 8 }}>
        从连接器市场按需选配并填写参数；关闭后立即生效，本 Bot 对话不再连接且保留已填参数。
      </div>

      {connError ? <div className="error" style={{ marginBottom: 8 }}>{connError}</div> : null}
      {connNotice ? <div className="muted" style={{ marginBottom: 8, color: "#15803d" }}>{connNotice}</div> : null}

      {addOpen ? (
        <div
          style={{
            border: "1px solid #d1d5db",
            borderRadius: 8,
            padding: 10,
            marginBottom: 10,
            background: "#f9fafb",
            display: "flex",
            flexDirection: "column",
            gap: 8,
          }}
        >
          <strong style={{ fontSize: 13 }}>从连接器市场选配</strong>
          <select
            className="field"
            aria-label="选择连接器模板"
            value={selectedTpl?.templateId || ""}
            onChange={(e) => {
              setSelectedTplId(e.target.value);
              setAddValues({});
            }}
          >
            {templates.map((tpl) => (
              <option key={tpl.templateId} value={tpl.templateId}>
                {tpl.name} ({tpl.transport})
              </option>
            ))}
          </select>
          {selectedTpl ? (
            <>
              <div className="muted" style={{ fontSize: 12 }}>{selectedTpl.description}</div>
              <input
                className="field"
                value={serverName}
                onChange={(e) => setServerName(e.target.value)}
                placeholder="实例连接名（可选，留空自动生成）"
                aria-label="实例连接名"
              />
              {(selectedTpl.paramsSchema || []).map((param: any) => (
                <div key={param.key} style={{ display: "flex", flexDirection: "column", gap: 3 }}>
                  <label style={{ fontSize: 12, fontWeight: 500 }}>
                    {param.label || param.key}
                    {param.required ? <span style={{ color: "#dc2626" }}> *</span> : null}
                    {param.secret ? <span className="muted">（敏感密钥，加密存储）</span> : null}
                  </label>
                  <input
                    className="field"
                    type={param.secret ? "password" : "text"}
                    aria-label={param.label || param.key}
                    value={addValues[param.key] || ""}
                    onChange={(e) => setAddValues((prev) => ({ ...prev, [param.key]: e.target.value }))}
                    placeholder={param.placeholder || ""}
                    autoComplete="new-password"
                  />
                </div>
              ))}
              <div style={{ display: "flex", gap: 8 }}>
                <button className="primary" type="button" disabled={busy} onClick={() => void handleConnect()}>
                  {busy ? "连接中..." : "连接并保存"}
                </button>
                <button className="chip" type="button" onClick={() => setAddOpen(false)}>取消</button>
              </div>
            </>
          ) : (
            <div className="muted">市场暂无可用模板</div>
          )}
        </div>
      ) : null}

      <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
        {bindings.length === 0 ? (
          <div className="muted">暂未挂载市场连接器</div>
        ) : (
          bindings.map((b) => (
            <div
              key={b.bindingId}
              style={{
                border: "1px solid #e5e7eb",
                borderRadius: 8,
                padding: 10,
                background: "#fff",
              }}
            >
              <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 8 }}>
                <div>
                  <strong>{b.serverName}</strong>{" "}
                  <span className="muted" style={{ fontSize: 12 }}>
                    ({b.template?.name || b.templateId} · {b.template?.transport || "mcp"})
                  </span>
                </div>
                <span
                  className="chip"
                  style={{
                    fontSize: 11,
                    color: b.enabled ? "#15803d" : "#6b7280",
                    background: b.enabled ? "#dcfce7" : "#f3f4f6",
                  }}
                >
                  {b.enabled ? "已启用" : "已关闭"}
                </span>
              </div>

              <div className="muted" style={{ fontSize: 12, marginTop: 4 }}>
                {Object.entries(b.params || {}).map(([k, v]) => `${k}: ${String(v)}`).join(" · ") || "无普通参数"}
                {(b.secretKeysConfigured || []).length > 0
                  ? ` · 密钥：${(b.secretKeysConfigured || []).map((k: string) => `${k}=********`).join("、")}`
                  : ""}
              </div>

              <div style={{ display: "flex", gap: 6, marginTop: 8, flexWrap: "wrap" }}>
                <button className="chip" type="button" disabled={busy} onClick={() => void handleToggle(b)}>
                  {b.enabled ? "关闭" : "启用"}
                </button>
                <button className="chip" type="button" onClick={() => startEdit(b)}>
                  {editingId === b.bindingId ? "收起编辑" : "编辑参数"}
                </button>
                <button className="chip" type="button" disabled={busy} style={{ color: "#b91c1c" }} onClick={() => void handleUnbind(b)}>
                  解绑
                </button>
              </div>

              {editingId === b.bindingId ? (
                <div style={{ marginTop: 8, paddingTop: 8, borderTop: "1px dashed #e5e7eb", display: "flex", flexDirection: "column", gap: 6 }}>
                  {(b.template?.paramsSchema || []).map((param: any) => (
                    <div key={param.key} style={{ display: "flex", flexDirection: "column", gap: 2 }}>
                      <label style={{ fontSize: 12 }}>
                        {param.label || param.key}
                        {param.secret && b.secrets?.[param.key] === "********" ? (
                          <span className="muted">（已保存：********，留空保持不变）</span>
                        ) : null}
                      </label>
                      <input
                        className="field"
                        type={param.secret ? "password" : "text"}
                        aria-label={`编辑 ${param.label || param.key}`}
                        value={editValues[param.key] || ""}
                        onChange={(e) => setEditValues((prev) => ({ ...prev, [param.key]: e.target.value }))}
                        placeholder={
                          param.secret && b.secrets?.[param.key] === "********"
                            ? "********（留空保持不变）"
                            : param.placeholder || ""
                        }
                        autoComplete="new-password"
                      />
                    </div>
                  ))}
                  <div style={{ display: "flex", gap: 6 }}>
                    <button className="primary" type="button" disabled={busy} onClick={() => void handleSaveEdit(b)}>
                      保存修改
                    </button>
                    <button className="chip" type="button" onClick={() => setEditingId("")}>
                      取消
                    </button>
                  </div>
                </div>
              ) : null}
            </div>
          ))
        )}
      </div>

      <div style={{ marginTop: 12 }}>
        <button className="chip" type="button" onClick={() => setLegacyOpen((v) => !v)}>
          {legacyOpen ? "收起手动 MCP（兼容旧配置）" : `手动 MCP（兼容旧配置：${(mcpServers || []).length}）`}
        </button>
        {legacyOpen ? (
          <div style={{ marginTop: 8, display: "flex", flexDirection: "column", gap: 6 }}>
            {(mcpServers || []).map((server: any, index: number) => (
              <div className="detail-row" key={server.name || index}>
                <div>
                  <strong>{server.name}</strong>
                  <div className="muted">{server.url || server.transport || "stdio"}</div>
                </div>
                <div style={{ display: "flex", gap: 6 }}>
                  <button
                    className="chip"
                    onClick={async () => {
                      const nextUrl = window.prompt("修改 MCP URL", server.url || "");
                      if (!nextUrl) return;
                      const next = mcpServers.map((item: any, i: number) =>
                        i === index ? { ...item, url: nextUrl.trim() } : item,
                      );
                      const saved = await api.saveBotMcp(agentId, next);
                      setMcpServers(saved.mcp_servers || next);
                    }}
                  >
                    编辑
                  </button>
                  <button
                    className="chip"
                    onClick={async () => {
                      const next = mcpServers.filter((_: any, i: number) => i !== index);
                      const saved = await api.saveBotMcp(agentId, next);
                      setMcpServers(saved.mcp_servers || next);
                    }}
                  >
                    删除
                  </button>
                </div>
              </div>
            ))}
            <input className="field" value={mcpName} onChange={(e) => setMcpName(e.target.value)} placeholder="连接名（字母数字_-）" />
            <input className="field" value={mcpUrl} onChange={(e) => setMcpUrl(e.target.value)} placeholder="https://..." />
            <button
              className="chip"
              onClick={async () => {
                setMcpError("");
                const name = mcpName.trim();
                const url = mcpUrl.trim();
                if (!name || !url) {
                  setMcpError("请填写连接名和 URL");
                  return;
                }
                try {
                  const next = [
                    ...mcpServers.filter((item: any) => item.name !== name),
                    { name, transport: "sse", url },
                  ];
                  const saved = await api.saveBotMcp(agentId, next);
                  setMcpServers(saved.mcp_servers || next);
                } catch (error: any) {
                  setMcpError(error?.message || "保存 MCP 失败");
                }
              }}
            >
              保存手动 MCP
            </button>
            {mcpError ? <div className="error">{mcpError}</div> : null}
          </div>
        ) : null}
      </div>
    </section>
  );
}
