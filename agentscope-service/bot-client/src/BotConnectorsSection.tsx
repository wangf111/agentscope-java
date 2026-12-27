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
  onOpenConnectorCenter,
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
  onOpenConnectorCenter?: () => void;
}) {
  // Global connector inheritance & allowlist policy
  const [policy, setPolicy] = useState<any | null>(null);
  const [policyLoading, setPolicyLoading] = useState(true);
  const [allowlistEditing, setAllowlistEditing] = useState(false);
  const [selectedAllowedIds, setSelectedAllowedIds] = useState<string[]>([]);
  const [policySaving, setPolicySaving] = useState(false);

  // Legacy per-bot bindings & manual MCP (collapsed by default for compatibility)
  const [bindings, setBindings] = useState<any[]>([]);
  const [canManage, setCanManage] = useState(true);
  const [templates, setTemplates] = useState<any[]>([]);
  const [connError, setConnError] = useState("");
  const [connNotice, setConnNotice] = useState("");
  const [legacySectionOpen, setLegacySectionOpen] = useState(false);
  const [addOpen, setAddOpen] = useState(false);
  const [selectedTplId, setSelectedTplId] = useState("");
  const [serverName, setServerName] = useState("");
  const [addValues, setAddValues] = useState<Record<string, string>>({});
  const [editingId, setEditingId] = useState("");
  const [editValues, setEditValues] = useState<Record<string, string>>({});
  const [confirmUnbindId, setConfirmUnbindId] = useState("");
  const [editingLegacyName, setEditingLegacyName] = useState("");
  const [editingLegacyUrl, setEditingLegacyUrl] = useState("");
  const [confirmDeleteLegacy, setConfirmDeleteLegacy] = useState("");
  const [busy, setBusy] = useState(false);

  async function refreshConnectors() {
    setConnError("");
    setPolicyLoading(true);
    try {
      const [pRes, bRes, tRes] = await Promise.all([
        api.botConnectorPolicy(agentId).catch(() => null),
        api.botConnectors(agentId).catch(() => ({ items: [], canManage: true })),
        api.connectorTemplates(false).catch(() => ({ items: [] })),
      ]);
      if (pRes) {
        setPolicy(pRes);
        setSelectedAllowedIds(
          Array.isArray(pRes.allowedConnectorIds) ? pRes.allowedConnectorIds : [],
        );
      } else {
        setPolicy(null);
      }
      setBindings(Array.isArray(bRes?.items) ? bRes.items : []);
      const manageFlag =
        typeof pRes?.canManage === "boolean"
          ? pRes.canManage
          : typeof bRes?.canManage === "boolean"
            ? bRes.canManage
            : true;
      setCanManage(manageFlag);
      const list = Array.isArray(tRes?.items) ? tRes.items : [];
      setTemplates(list);
      if (!selectedTplId && list.length > 0) {
        setSelectedTplId(list[0].templateId);
      }
    } catch (e: any) {
      setConnError(e?.message || "加载连接器配置失败");
    } finally {
      setPolicyLoading(false);
    }
  }

  useEffect(() => {
    setAllowlistEditing(false);
    setAddOpen(false);
    setEditingId("");
    setConfirmUnbindId("");
    void refreshConnectors();
  }, [agentId]);

  const effectiveGlobals: any[] = Array.isArray(policy?.effectiveGlobalConnectors)
    ? policy.effectiveGlobalConnectors
    : [];
  const availableGlobals: any[] = Array.isArray(policy?.availableGlobalConnectors)
    ? policy.availableGlobalConnectors
    : [];
  const policyMode: "inherit_all" | "allowlist" =
    policy?.mode === "allowlist" ? "allowlist" : "inherit_all";
  const isPublicBot = Boolean(policy?.isPublicBot);

  function openAllowlistEditor() {
    if (policyMode === "allowlist") {
      setSelectedAllowedIds(
        Array.isArray(policy?.allowedConnectorIds) ? policy.allowedConnectorIds : [],
      );
    } else {
      setSelectedAllowedIds(availableGlobals.map((g) => g.connectorId));
    }
    setAllowlistEditing(true);
  }

  function toggleAllowedId(connectorId: string) {
    setSelectedAllowedIds((prev) =>
      prev.includes(connectorId)
        ? prev.filter((id) => id !== connectorId)
        : [...prev, connectorId],
    );
  }

  async function savePolicy(mode: "inherit_all" | "allowlist", allowedIds: string[]) {
    if (!canManage) return;
    setConnError("");
    setConnNotice("");
    setPolicySaving(true);
    try {
      const updated = await api.updateBotConnectorPolicy(agentId, {
        mode,
        allowedConnectorIds: mode === "allowlist" ? allowedIds : [],
      });
      setPolicy(updated);
      setSelectedAllowedIds(
        Array.isArray(updated?.allowedConnectorIds) ? updated.allowedConnectorIds : [],
      );
      setAllowlistEditing(false);
      setConnNotice(
        mode === "allowlist"
          ? `已启用白名单模式，当前允许 ${allowedIds.length} 个全局连接器`
          : "已切回默认模式：继承全部已启用的全局连接器",
      );
    } catch (e: any) {
      setConnError(e?.message || "保存连接器范围策略失败");
    } finally {
      setPolicySaving(false);
    }
  }

  // Legacy per-bot binding handlers (preserved for full backward compatibility)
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
      setConnNotice(`已添加 Bot 专属连接器「${selectedTpl.name}」`);
      await refreshConnectors();
    } catch (e: any) {
      setConnError(e?.message || "添加连接器失败");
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
      setConnNotice(binding.enabled ? `已关闭「${binding.serverName}」` : `已启用「${binding.serverName}」`);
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
      setConnNotice(`已更新「${binding.serverName}」参数`);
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

  const legacyTotal = bindings.length + mcpServers.length;

  return (
    <div className="bc-wrap">
      <div className="bc-head">
        <h3>连接器（MCP）</h3>
        {onOpenConnectorCenter ? (
          <button type="button" className="bc-link-btn" onClick={onOpenConnectorCenter}>
            前往连接器中心管理
          </button>
        ) : null}
      </div>

      {connError ? <div className="error">{connError}</div> : null}
      {connNotice ? <div className="notice">{connNotice}</div> : null}

      <div className="bc-policy-card">
        <div className="bc-policy-head">
          <div className="bc-policy-title">
            {policyMode === "allowlist"
              ? `仅允许指定连接器（白名单 · 当前生效 ${effectiveGlobals.length} 个）`
              : `已继承全部全局连接器（当前生效 ${effectiveGlobals.length} 个）`}
          </div>
          <span className={`bc-mode-pill ${policyMode === "allowlist" ? "bc-mode-allowlist" : "bc-mode-inherit"}`}>
            {policyMode === "allowlist" ? "白名单" : "默认继承"}
          </span>
        </div>

        {isPublicBot ? (
          <div className="bc-public-note">
            公共空间 Bot 仅继承企业公共连接器，个人连接器在个人 Bot 中生效
          </div>
        ) : null}

        {policyLoading ? (
          <div className="muted">正在加载生效连接器…</div>
        ) : effectiveGlobals.length === 0 ? (
          <div className="muted">
            {policyMode === "allowlist"
              ? "当前白名单未勾选任何已启用的全局连接器。"
              : "暂无已启用的全局连接器，可在「连接器中心」一键开启。"}
          </div>
        ) : (
          <ul className="bc-global-list">
            {effectiveGlobals.map((item) => (
              <li key={item.connectorId} className="bc-global-item">
                <span className="bc-dot-active" aria-hidden="true" />
                <span className="bc-global-name">{item.displayName || item.templateName || item.serverName}</span>
                <span className={`gc-scope-badge ${item.scope === "org" ? "gc-scope-org" : "gc-scope-personal"}`}>
                  {item.scope === "org" ? "企业公共" : "个人"}
                </span>
              </li>
            ))}
          </ul>
        )}

        {canManage && !allowlistEditing ? (
          <div className="bc-policy-actions">
            {policyMode === "inherit_all" ? (
              <button
                type="button"
                className="cm-btn cm-btn-sm"
                onClick={openAllowlistEditor}
              >
                按需限制范围（白名单）
              </button>
            ) : (
              <>
                <button
                  type="button"
                  className="cm-btn cm-btn-sm"
                  onClick={openAllowlistEditor}
                >
                  调整白名单
                </button>
                <button
                  type="button"
                  className="cm-btn cm-btn-sm"
                  disabled={policySaving}
                  onClick={() => void savePolicy("inherit_all", [])}
                >
                  切回继承全部
                </button>
              </>
            )}
          </div>
        ) : null}

        {canManage && allowlistEditing ? (
          <div className="bc-allowlist-editor">
            <div className="bc-allowlist-hint">勾选允许此 Bot 调用的全局连接器子集：</div>
            {availableGlobals.length === 0 ? (
              <div className="muted">当前无可勾选的已启用全局连接器。</div>
            ) : (
              <div className="bc-allowlist-checks">
                {availableGlobals.map((item) => {
                  const checked = selectedAllowedIds.includes(item.connectorId);
                  return (
                    <label key={item.connectorId} className="bc-check-row">
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleAllowedId(item.connectorId)}
                      />
                      <span className="bc-check-name">{item.displayName || item.templateName || item.serverName}</span>
                      <span className={`gc-scope-badge ${item.scope === "org" ? "gc-scope-org" : "gc-scope-personal"}`}>
                        {item.scope === "org" ? "企业公共" : "个人"}
                      </span>
                    </label>
                  );
                })}
              </div>
            )}
            <div className="bc-policy-actions">
              <button
                type="button"
                className="cm-btn cm-btn-sm cm-btn-primary"
                disabled={policySaving}
                onClick={() => void savePolicy("allowlist", selectedAllowedIds)}
              >
                {policySaving ? "保存中…" : "保存白名单"}
              </button>
              <button
                type="button"
                className="cm-btn cm-btn-sm"
                disabled={policySaving}
                onClick={() => void savePolicy("inherit_all", [])}
              >
                切回继承全部
              </button>
              <button
                type="button"
                className="cm-btn cm-btn-sm"
                disabled={policySaving}
                onClick={() => setAllowlistEditing(false)}
              >
                取消
              </button>
            </div>
          </div>
        ) : null}
      </div>

      {/* Collapsible legacy section for backward compatibility */}
      <div className="bc-legacy-box">
        <button
          type="button"
          className="bc-legacy-toggle"
          onClick={() => setLegacySectionOpen((v) => !v)}
        >
          {legacySectionOpen ? "▼" : "▶"} 历史 Bot 专属/手动 MCP（兼容旧配置，共 {legacyTotal} 项）
        </button>

        {legacySectionOpen ? (
          <div className="bc-legacy-body">
            {canManage ? (
              <div className="bc-legacy-top-act">
                <button type="button" className="cm-btn cm-btn-sm" onClick={() => setAddOpen((v) => !v)}>
                  {addOpen ? "收起添加" : "+ 添加 Bot 专属绑定"}
                </button>
              </div>
            ) : null}

            {addOpen && canManage && selectedTpl ? (
              <div className="config-form">
                <select
                  className="field"
                  value={selectedTplId}
                  onChange={(e) => {
                    setSelectedTplId(e.target.value);
                    setAddValues({});
                  }}
                >
                  {templates.map((t) => (
                    <option key={t.templateId} value={t.templateId}>
                      {t.name}（{t.transport}）
                    </option>
                  ))}
                </select>
                <input
                  className="field"
                  value={serverName}
                  onChange={(e) => setServerName(e.target.value)}
                  placeholder="服务标识（可选）"
                />
                {(selectedTpl.paramsSchema || []).map((field: any) => (
                  <input
                    key={field.key}
                    className="field"
                    type={field.secret ? "password" : "text"}
                    value={addValues[field.key] || ""}
                    onChange={(e) => setAddValues({ ...addValues, [field.key]: e.target.value })}
                    placeholder={field.placeholder || field.label || field.key}
                  />
                ))}
                <button type="button" className="cm-btn cm-btn-sm cm-btn-primary" disabled={busy} onClick={() => void handleConnect()}>
                  {busy ? "保存中…" : "确认添加"}
                </button>
              </div>
            ) : null}

            {bindings.map((b) => (
              <div key={b.bindingId} className="bc-binding-card">
                <div className="bc-binding-head">
                  <strong>{b.serverName}</strong>
                  <span className={`bc-status-tag ${b.enabled ? "on" : "off"}`}>{b.enabled ? "已启用" : "已停用"}</span>
                </div>
                <div className="muted">模板：{b.templateName || b.templateId}</div>
                {canManage ? (
                  <div className="bc-binding-actions">
                    <button type="button" className="cm-btn cm-btn-sm" disabled={busy} onClick={() => void handleToggle(b)}>
                      {b.enabled ? "关闭" : "启用"}
                    </button>
                    <button type="button" className="cm-btn cm-btn-sm" onClick={() => startEdit(b)}>
                      编辑参数
                    </button>
                    {confirmUnbindId === b.bindingId ? (
                      <>
                        <button type="button" className="cm-btn cm-btn-sm cm-btn-danger" disabled={busy} onClick={() => void handleUnbind(b)}>
                          确认解绑
                        </button>
                        <button type="button" className="cm-btn cm-btn-sm" onClick={() => setConfirmUnbindId("")}>
                          取消
                        </button>
                      </>
                    ) : (
                      <button type="button" className="cm-btn cm-btn-sm" onClick={() => setConfirmUnbindId(b.bindingId)}>
                        解绑
                      </button>
                    )}
                  </div>
                ) : null}
                {editingId === b.bindingId ? (
                  <div className="config-form">
                    {(b.template?.paramsSchema || []).map((field: any) => (
                      <input
                        key={field.key}
                        className="field"
                        type={field.secret ? "password" : "text"}
                        value={editValues[field.key] ?? ""}
                        onChange={(e) => setEditValues({ ...editValues, [field.key]: e.target.value })}
                        placeholder={field.secret ? "留空保持不变" : (field.label || field.key)}
                      />
                    ))}
                    <div className="bc-binding-actions">
                      <button type="button" className="cm-btn cm-btn-sm cm-btn-primary" disabled={busy} onClick={() => void handleSaveEdit(b)}>
                        保存
                      </button>
                      <button type="button" className="cm-btn cm-btn-sm" onClick={() => setEditingId("")}>
                        取消
                      </button>
                    </div>
                  </div>
                ) : null}
              </div>
            ))}

            {mcpServers.map((s) => (
              <div key={s.name} className="bc-binding-card">
                <div className="bc-binding-head">
                  <strong>{s.name}</strong>
                  <span className="muted">手动 MCP</span>
                </div>
                {editingLegacyName === s.name ? (
                  <div className="config-form">
                    <input
                      className="field"
                      value={editingLegacyUrl}
                      onChange={(e) => setEditingLegacyUrl(e.target.value)}
                    />
                    <div className="bc-binding-actions">
                      <button type="button" className="cm-btn cm-btn-sm cm-btn-primary" onClick={() => void handleLegacySaveUrl(s.name)}>
                        保存
                      </button>
                      <button type="button" className="cm-btn cm-btn-sm" onClick={() => setEditingLegacyName("")}>
                        取消
                      </button>
                    </div>
                  </div>
                ) : (
                  <div className="muted">{s.url}</div>
                )}
                {canManage ? (
                  <div className="bc-binding-actions">
                    <button
                      type="button"
                      className="cm-btn cm-btn-sm"
                      onClick={() => {
                        setEditingLegacyName(s.name);
                        setEditingLegacyUrl(s.url || "");
                      }}
                    >
                      编辑 URL
                    </button>
                    {confirmDeleteLegacy === s.name ? (
                      <>
                        <button type="button" className="cm-btn cm-btn-sm cm-btn-danger" onClick={() => void handleLegacyDelete(s.name)}>
                          确认删除
                        </button>
                        <button type="button" className="cm-btn cm-btn-sm" onClick={() => setConfirmDeleteLegacy("")}>
                          取消
                        </button>
                      </>
                    ) : (
                      <button type="button" className="cm-btn cm-btn-sm" onClick={() => setConfirmDeleteLegacy(s.name)}>
                        删除
                      </button>
                    )}
                  </div>
                ) : null}
              </div>
            ))}

            {canManage ? (
              <div className="config-form">
                <input
                  className="field"
                  value={mcpName}
                  onChange={(e) => setMcpName(e.target.value)}
                  placeholder="手动 MCP 名称"
                />
                <input
                  className="field"
                  value={mcpUrl}
                  onChange={(e) => setMcpUrl(e.target.value)}
                  placeholder="https://..."
                />
                <button type="button" className="cm-btn cm-btn-sm" onClick={() => void handleLegacyAdd()}>
                  添加手动 MCP
                </button>
                {mcpError ? <div className="error">{mcpError}</div> : null}
              </div>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );
}
