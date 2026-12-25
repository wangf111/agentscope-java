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
  const [canManage, setCanManage] = useState(true);
  const [templates, setTemplates] = useState<any[]>([]);
  const [connError, setConnError] = useState("");
  const [connNotice, setConnNotice] = useState("");
  const [addOpen, setAddOpen] = useState(false);
  const [selectedTplId, setSelectedTplId] = useState("");
  const [serverName, setServerName] = useState("");
  const [addValues, setAddValues] = useState<Record<string, string>>({});
  const [editingId, setEditingId] = useState("");
  const [editValues, setEditValues] = useState<Record<string, string>>({});
  const [confirmUnbindId, setConfirmUnbindId] = useState("");
  const [legacyOpen, setLegacyOpen] = useState(false);
  const [editingLegacyName, setEditingLegacyName] = useState("");
  const [editingLegacyUrl, setEditingLegacyUrl] = useState("");
  const [confirmDeleteLegacy, setConfirmDeleteLegacy] = useState("");
  const [busy, setBusy] = useState(false);

  async function refreshConnectors() {
    setConnError("");
    try {
      const [bRes, tRes] = await Promise.all([
        api.botConnectors(agentId),
        api.connectorTemplates(false),
      ]);
      setBindings(Array.isArray(bRes?.items) ? bRes.items : []);
      setCanManage(typeof bRes?.canManage === "boolean" ? bRes.canManage : true);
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
    setAddOpen(false);
    setEditingId("");
    setConfirmUnbindId("");
    void refreshConnectors();
  }, [agentId]);

  const selectedTpl = templates.find((t) => t.templateId === selectedTplId) || templates[0];

  async function handleConnect() {
    if (!selectedTpl || !canManage) return;
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      const params: Record<string, string> = {};
      const secrets: Record<string, string> = {};
      for (const field of selectedTpl.paramsSchema || []) {
        const val = (addValues[field.key] || "").trim();
        if (field.secret) {
          if (val) secrets[field.key] = val;
        } else if (val) {
          params[field.key] = val;
        }
      }
      await api.createBotConnector(agentId, {
        templateId: selectedTpl.templateId,
        serverName: serverName.trim() || undefined,
        enabled: true,
        params,
        secrets,
      });
      setAddOpen(false);
      setServerName("");
      setAddValues({});
      setConnNotice(`已挂载连接器「${selectedTpl.name}」`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "挂载连接器失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleToggle(binding: any) {
    if (!canManage) return;
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      await api.patchBotConnector(agentId, binding.bindingId, { enabled: !binding.enabled });
      setConnNotice(binding.enabled ? `已关闭「${binding.serverName}」，新老会话立即停止连接` : `已重新启用「${binding.serverName}」`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "切换连接器状态失败");
    } finally {
      setBusy(false);
    }
  }

  function startEdit(binding: any) {
    setEditingId(binding.bindingId);
    const init: Record<string, string> = {};
    for (const field of binding.template?.paramsSchema || []) {
      init[field.key] = field.secret ? "" : (binding.params?.[field.key] || "");
    }
    setEditValues(init);
  }

  async function handleSaveEdit(binding: any) {
    if (!canManage) return;
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      const params: Record<string, string> = {};
      const secrets: Record<string, string> = {};
      for (const field of binding.template?.paramsSchema || []) {
        const val = (editValues[field.key] || "").trim();
        if (field.secret) {
          if (val) secrets[field.key] = val;
        } else {
          params[field.key] = val;
        }
      }
      await api.patchBotConnector(agentId, binding.bindingId, { params, secrets });
      setEditingId("");
      setEditValues({});
      setConnNotice(`已更新「${binding.serverName}」参数（留空密钥保持不变）`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "保存参数失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleUnbind(binding: any) {
    if (!canManage) return;
    setConnError("");
    setConnNotice("");
    setBusy(true);
    try {
      await api.deleteBotConnector(agentId, binding.bindingId);
      setConfirmUnbindId("");
      setConnNotice(`已解绑「${binding.serverName}」`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "解绑失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleLegacyAdd() {
    setMcpError("");
    const name = mcpName.trim();
    const url = mcpUrl.trim();
    if (!name || !url) {
      setMcpError("请填写名称与 MCP URL");
      return;
    }
    try {
      const next = [...mcpServers.filter((s) => s.name !== name), { name, transport: "streamable-http", url }];
      await api.saveBotMcp(agentId, next);
      setMcpServers(next);
      setMcpName("");
      setMcpUrl("");
    } catch (e: any) {
      setMcpError(e?.message || "保存手动 MCP 失败");
    }
  }

  async function handleLegacySaveUrl(serverNameToEdit: string) {
    const nextUrl = editingLegacyUrl.trim();
    if (!nextUrl) {
      setMcpError("MCP URL 不能为空");
      return;
    }
    setMcpError("");
    try {
      const next = mcpServers.map((s) => (s.name === serverNameToEdit ? { ...s, url: nextUrl } : s));
      await api.saveBotMcp(agentId, next);
      setMcpServers(next);
      setEditingLegacyName("");
      setEditingLegacyUrl("");
    } catch (e: any) {
      setMcpError(e?.message || "更新 URL 失败");
    }
  }

  async function handleLegacyDelete(serverNameToDel: string) {
    setMcpError("");
    try {
      const next = mcpServers.filter((s) => s.name !== serverNameToDel);
      await api.saveBotMcp(agentId, next);
      setMcpServers(next);
      setConfirmDeleteLegacy("");
    } catch (e: any) {
      setMcpError(e?.message || "删除手动 MCP 失败");
    }
  }

  return (
    <div className="bc-section">
      <div className="bc-head">
        <h3>连接器（MCP）</h3>
        {canManage && (
          <button
            type="button"
            className="cm-btn cm-btn-sm cm-btn-primary"
            onClick={() => setAddOpen((v) => !v)}
          >
            {addOpen ? "收起" : "+ 从连接器市场添加"}
          </button>
        )}
      </div>

      {!canManage && (
        <div className="bc-readonly-note" role="status">
          当前为公共空间 Bot，仅管理员或该 Bot 创建者可修改连接器配置（当前为只读视图）。
        </div>
      )}

      {connError && <div className="cm-banner cm-banner-error" role="alert">{connError}</div>}
      {connNotice && <div className="cm-banner cm-banner-success">{connNotice}</div>}

      {canManage && addOpen && selectedTpl && (
        <div className="bc-form">
          <div className="cm-field">
            <label className="cm-label" htmlFor="bc-tpl-select">选择连接器模板</label>
            <select
              id="bc-tpl-select"
              className="cm-select"
              value={selectedTpl.templateId}
              onChange={(e) => {
                setSelectedTplId(e.target.value);
                setAddValues({});
              }}
            >
              {templates.map((t) => (
                <option key={t.templateId} value={t.templateId}>
                  {t.name} ({t.transport})
                </option>
              ))}
            </select>
          </div>

          <div className="cm-field">
            <label className="cm-label" htmlFor="bc-srv-name">实例名称（可选）</label>
            <input
              id="bc-srv-name"
              className="cm-input"
              placeholder={selectedTpl.templateId}
              value={serverName}
              onChange={(e) => setServerName(e.target.value)}
            />
          </div>

          {(selectedTpl.paramsSchema || []).map((field: any) => (
            <div key={field.key} className="cm-field">
              <label className="cm-label" htmlFor={`bc-add-${field.key}`}>
                {field.label || field.key}
                {field.required && <span className="cm-label-req">*</span>}
              </label>
              <input
                id={`bc-add-${field.key}`}
                className="cm-input"
                type={field.secret ? "password" : "text"}
                placeholder={field.placeholder || (field.secret ? "请输入敏感密钥" : "")}
                value={addValues[field.key] || ""}
                onChange={(e) => setAddValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
              />
            </div>
          ))}

          <div className="bc-item-actions">
            <button
              type="button"
              className="cm-btn cm-btn-sm cm-btn-primary"
              disabled={busy}
              onClick={() => void handleConnect()}
            >
              {busy ? "保存中..." : "确认添加"}
            </button>
            <button type="button" className="cm-btn cm-btn-sm" onClick={() => setAddOpen(false)}>
              取消
            </button>
          </div>
        </div>
      )}

      <div className="bc-list">
        {bindings.length === 0 ? (
          <div className="bc-item-meta">尚未挂载市场连接器。</div>
        ) : (
          bindings.map((binding) => {
            const isEditing = editingId === binding.bindingId;
            const isConfirmingUnbind = confirmUnbindId === binding.bindingId;
            return (
              <div key={binding.bindingId} className="bc-item">
                <div className="bc-item-head">
                  <span className="bc-item-title">{binding.serverName}</span>
                  <span className={binding.enabled ? "cm-tag cm-tag-success" : "cm-tag"}>
                    {binding.enabled ? "已启用" : "已关闭"}
                  </span>
                </div>
                <div className="bc-item-meta">
                  模板：{binding.template?.name || binding.templateId} · 协议：{binding.template?.transport}
                </div>
                {Array.isArray(binding.secretKeysConfigured) && binding.secretKeysConfigured.length > 0 && (
                  <div className="bc-item-meta">
                    已存密钥：{binding.secretKeysConfigured.map((k: string) => `${k}=********`).join("，")}
                  </div>
                )}

                {canManage && (
                  <div className="bc-item-actions">
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm"
                      disabled={busy}
                      onClick={() => void handleToggle(binding)}
                    >
                      {binding.enabled ? "关闭" : "启用"}
                    </button>
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm"
                      disabled={busy}
                      onClick={() => (isEditing ? setEditingId("") : startEdit(binding))}
                    >
                      {isEditing ? "取消编辑" : "编辑参数"}
                    </button>
                    {!isConfirmingUnbind && (
                      <button
                        type="button"
                        className="cm-btn cm-btn-sm cm-btn-danger"
                        disabled={busy}
                        onClick={() => setConfirmUnbindId(binding.bindingId)}
                      >
                        解绑
                      </button>
                    )}
                  </div>
                )}

                {canManage && isConfirmingUnbind && (
                  <div className="cm-confirm-bar">
                    <span>确认解绑「{binding.serverName}」？</span>
                    <div className="cm-confirm-actions">
                      <button
                        type="button"
                        className="cm-btn cm-btn-sm cm-btn-danger"
                        disabled={busy}
                        onClick={() => void handleUnbind(binding)}
                      >
                        确认解绑
                      </button>
                      <button
                        type="button"
                        className="cm-btn cm-btn-sm"
                        onClick={() => setConfirmUnbindId("")}
                      >
                        取消
                      </button>
                    </div>
                  </div>
                )}

                {canManage && isEditing && (
                  <div className="bc-edit-box">
                    {(binding.template?.paramsSchema || []).map((field: any) => (
                      <div key={field.key} className="cm-field">
                        <label className="cm-label" htmlFor={`bc-edit-${binding.bindingId}-${field.key}`}>
                          {field.label || field.key}
                          {field.secret && binding.secrets?.[field.key] ? "（已保存 ********，留空保持不变）" : ""}
                        </label>
                        <input
                          id={`bc-edit-${binding.bindingId}-${field.key}`}
                          className="cm-input"
                          type={field.secret ? "password" : "text"}
                          placeholder={field.secret ? "留空则保留原密钥" : field.placeholder || ""}
                          value={editValues[field.key] || ""}
                          onChange={(e) =>
                            setEditValues((prev) => ({ ...prev, [field.key]: e.target.value }))
                          }
                        />
                      </div>
                    ))}
                    <div className="bc-item-actions">
                      <button
                        type="button"
                        className="cm-btn cm-btn-sm cm-btn-primary"
                        disabled={busy}
                        onClick={() => void handleSaveEdit(binding)}
                      >
                        保存修改
                      </button>
                      <button
                        type="button"
                        className="cm-btn cm-btn-sm"
                        onClick={() => setEditingId("")}
                      >
                        取消
                      </button>
                    </div>
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>

      <details
        className="bc-legacy-details"
        open={legacyOpen}
        onToggle={(e) => setLegacyOpen((e.target as HTMLDetailsElement).open)}
      >
        <summary className="bc-legacy-summary">手动 MCP（兼容旧配置，共 {mcpServers.length} 项）</summary>
        <div className="bc-legacy-body">
          {mcpError && <div className="cm-banner cm-banner-error">{mcpError}</div>}
          {mcpServers.map((server) => (
            <div key={server.name} className="bc-item">
              <div className="bc-item-head">
                <span className="bc-item-title">{server.name}</span>
                <span className="cm-tag">{server.transport || "http"}</span>
              </div>
              <div className="bc-item-meta">{server.url || "未设置 URL"}</div>
              {canManage && editingLegacyName === server.name ? (
                <div className="bc-inline-edit">
                  <label className="cm-label" htmlFor={`legacy-url-${server.name}`}>修改 MCP URL</label>
                  <input
                    id={`legacy-url-${server.name}`}
                    className="cm-input"
                    value={editingLegacyUrl}
                    onChange={(e) => setEditingLegacyUrl(e.target.value)}
                  />
                  <div className="bc-item-actions">
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm cm-btn-primary"
                      onClick={() => void handleLegacySaveUrl(server.name)}
                    >
                      保存
                    </button>
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm"
                      onClick={() => {
                        setEditingLegacyName("");
                        setEditingLegacyUrl("");
                      }}
                    >
                      取消
                    </button>
                  </div>
                </div>
              ) : canManage && confirmDeleteLegacy === server.name ? (
                <div className="cm-confirm-bar">
                  <span>确认删除「{server.name}」？</span>
                  <div className="cm-confirm-actions">
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm cm-btn-danger"
                      onClick={() => void handleLegacyDelete(server.name)}
                    >
                      确认删除
                    </button>
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm"
                      onClick={() => setConfirmDeleteLegacy("")}
                    >
                      取消
                    </button>
                  </div>
                </div>
              ) : canManage ? (
                <div className="bc-item-actions">
                  <button
                    type="button"
                    className="cm-btn cm-btn-sm"
                    onClick={() => {
                      setEditingLegacyName(server.name);
                      setEditingLegacyUrl(server.url || "");
                    }}
                  >
                    修改 URL
                  </button>
                  <button
                    type="button"
                    className="cm-btn cm-btn-sm cm-btn-danger"
                    onClick={() => setConfirmDeleteLegacy(server.name)}
                  >
                    删除
                  </button>
                </div>
              ) : null}
            </div>
          ))}
          {canManage && (
            <div className="bc-inline-edit">
              <label className="cm-label" htmlFor="legacy-add-name">名称</label>
              <input
                id="legacy-add-name"
                className="cm-input"
                placeholder="server-name"
                value={mcpName}
                onChange={(e) => setMcpName(e.target.value)}
              />
              <label className="cm-label" htmlFor="legacy-add-url">MCP URL</label>
              <input
                id="legacy-add-url"
                className="cm-input"
                placeholder="https://..."
                value={mcpUrl}
                onChange={(e) => setMcpUrl(e.target.value)}
              />
              <button type="button" className="cm-btn cm-btn-sm" onClick={() => void handleLegacyAdd()}>
                添加手动 MCP
              </button>
            </div>
          )}
        </div>
      </details>
    </div>
  );
}
