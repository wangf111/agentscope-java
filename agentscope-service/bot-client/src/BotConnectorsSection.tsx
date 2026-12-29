import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import {
  buildConnectorRows,
  connectorCardView,
  connectorChoices,
  legacyConnectorCount,
  manageView,
  type ConnectorRow,
} from "./botSideCards";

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
  const [manageOpen, setManageOpen] = useState(false);
  const [draftMode, setDraftMode] = useState<"inherit_all" | "allowlist">("inherit_all");
  const [menuKey, setMenuKey] = useState("");
  const menuButtonRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const [legacyAddOpen, setLegacyAddOpen] = useState(false);
  const [selectedAllowedIds, setSelectedAllowedIds] = useState<string[]>([]);
  const [policySaving, setPolicySaving] = useState(false);

  // Legacy per-bot bindings & manual MCP (collapsed by default for compatibility)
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
    setManageOpen(false);
    setMenuKey("");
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
      setManageOpen(false);
    setMenuKey("");
      setConnNotice(
        mode === "allowlist"
          ? `已保存：只使用指定的 ${allowedIds.length} 个连接器`
          : "已保存：全部继承",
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

  // 「⋯」菜单：Esc 关闭，并把焦点还给触发按钮。
  useEffect(() => {
    if (!menuKey) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      const trigger = menuButtonRefs.current[menuKey];
      setMenuKey("");
      trigger?.focus();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [menuKey]);

  const rows = buildConnectorRows({
    effectiveGlobalConnectors: effectiveGlobals,
    bindings,
    mcpServers,
  });
  const choices = connectorChoices(availableGlobals);
  const cardView = connectorCardView(rows);
  const legacyTotal = legacyConnectorCount(bindings, mcpServers);
  const manage = manageView({
    canManage,
    open: manageOpen,
    choiceCount: choices.length,
    draftMode,
    selectedCount: selectedAllowedIds.length,
    saving: policySaving,
  });

  function openManage() {
    setDraftMode(policyMode);
    setSelectedAllowedIds(
      policyMode === "allowlist"
        ? (Array.isArray(policy?.allowedConnectorIds) ? policy.allowedConnectorIds : [])
        : availableGlobals.map((g) => g.connectorId),
    );
    setManageOpen(true);
  }

  function toggleAllowedId(connectorId: string) {
    setSelectedAllowedIds((prev) =>
      prev.includes(connectorId)
        ? prev.filter((id) => id !== connectorId)
        : [...prev, connectorId],
    );
  }

  const note = isPublicBot
    ? "公共空间 Bot 只使用企业公共连接器，个人连接器在个人 Bot 中生效。"
    : policyMode === "allowlist"
      ? "当前只使用指定的连接器，可在「管理」中调整。"
      : "当前继承全部已启用的全局与个人连接器。";

  function renderLegacyActions(row: ConnectorRow) {
    if (!canManage || !row.legacy) return null;
    const b = row.raw;
    const open = menuKey === row.key;
    return (
      <div className="bsc-menu-wrap">
        <button
          type="button"
          className="bsc-more-btn"
          aria-label={"更多操作：" + row.name}
          aria-haspopup="menu"
          aria-expanded={open}
          ref={(el) => {
            menuButtonRefs.current[row.key] = el;
          }}
          onClick={() => setMenuKey(open ? "" : row.key)}
        >
          ⋯
        </button>
        {open ? (
          <div className="bsc-menu" role="menu" aria-label={row.name + " 的操作"}>
            {row.legacyKind === "binding" ? (
              <>
                <button type="button" role="menuitem" className="bsc-menu-item" disabled={busy} onClick={() => { setMenuKey(""); void handleToggle(b); }}>
                  {b.enabled ? "停用" : "启用"}
                </button>
                <button type="button" role="menuitem" className="bsc-menu-item" onClick={() => { setMenuKey(""); startEdit(b); }}>
                  编辑参数
                </button>
                <button type="button" role="menuitem" className="bsc-menu-item bsc-menu-danger" onClick={() => { setMenuKey(""); setConfirmUnbindId(b.bindingId); }}>
                  解绑
                </button>
              </>
            ) : (
              <>
                <button
                  type="button"
                  role="menuitem"
                  className="bsc-menu-item"
                  onClick={() => {
                    setMenuKey("");
                    setEditingLegacyName(b.name);
                    setEditingLegacyUrl(b.url || "");
                  }}
                >
                  编辑 URL
                </button>
                <button type="button" role="menuitem" className="bsc-menu-item bsc-menu-danger" onClick={() => { setMenuKey(""); setConfirmDeleteLegacy(b.name); }}>
                  删除
                </button>
              </>
            )}
          </div>
        ) : null}
      </div>
    );
  }

  function renderLegacyEditor(row: ConnectorRow) {
    const b = row.raw;
    if (row.legacyKind === "binding" && editingId === b.bindingId) {
      return (
        <div className="config-form bsc-inline-form">
          {(b.template?.paramsSchema || []).map((field: any) => (
            <input
              key={field.key}
              className="field"
              name={"legacy-edit-" + field.key}
              autoComplete={field.secret ? "new-password" : "off"}
              type={field.secret ? "password" : "text"}
              value={editValues[field.key] ?? ""}
              onChange={(e) => setEditValues({ ...editValues, [field.key]: e.target.value })}
              placeholder={field.secret ? "留空保持不变" : (field.label || field.key)}
              aria-label={field.label || field.key}
            />
          ))}
          <div className="bsc-inline-actions">
            <button type="button" className="cm-btn cm-btn-sm cm-btn-primary" disabled={busy} onClick={() => void handleSaveEdit(b)}>保存</button>
            <button type="button" className="cm-btn cm-btn-sm" onClick={() => setEditingId("")}>取消</button>
          </div>
        </div>
      );
    }
    if (row.legacyKind === "binding" && confirmUnbindId === b.bindingId) {
      return (
        <div className="bsc-inline-actions" role="group" aria-label="确认解绑">
          <span className="bsc-confirm-text">解绑「{b.serverName}」？</span>
          <button type="button" className="cm-btn cm-btn-sm cm-btn-danger" disabled={busy} onClick={() => void handleUnbind(b)}>确认解绑</button>
          <button type="button" className="cm-btn cm-btn-sm" onClick={() => setConfirmUnbindId("")}>取消</button>
        </div>
      );
    }
    if (row.legacyKind === "manual" && editingLegacyName === b.name) {
      return (
        <div className="config-form bsc-inline-form">
          <input
            className="field"
            name="legacy-manual-mcp-url"
            autoComplete="off"
            value={editingLegacyUrl}
            onChange={(e) => setEditingLegacyUrl(e.target.value)}
            aria-label="MCP URL"
          />
          <div className="bsc-inline-actions">
            <button type="button" className="cm-btn cm-btn-sm cm-btn-primary" onClick={() => void handleLegacySaveUrl(b.name)}>保存</button>
            <button type="button" className="cm-btn cm-btn-sm" onClick={() => setEditingLegacyName("")}>取消</button>
          </div>
        </div>
      );
    }
    if (row.legacyKind === "manual" && confirmDeleteLegacy === b.name) {
      return (
        <div className="bsc-inline-actions" role="group" aria-label="确认删除">
          <span className="bsc-confirm-text">删除「{b.name}」？</span>
          <button type="button" className="cm-btn cm-btn-sm cm-btn-danger" onClick={() => void handleLegacyDelete(b.name)}>确认删除</button>
          <button type="button" className="cm-btn cm-btn-sm" onClick={() => setConfirmDeleteLegacy("")}>取消</button>
        </div>
      );
    }
    if (row.legacyKind === "manual" && b.url) {
      return <div className="bsc-row-sub">{b.url}</div>;
    }
    return null;
  }

  return (
    <div className="bc-wrap bsc-card">
      <div className="bc-head bsc-head">
        <h3>连接器 · {policyLoading ? "…" : cardView.titleCount}</h3>
        {manage.showManageButton ? (
          <button
            type="button"
            className="bsc-manage-btn"
            aria-expanded={manageOpen}
            onClick={() => (manageOpen ? setManageOpen(false) : openManage())}
          >
            {manageOpen ? "收起" : "管理"}
          </button>
        ) : null}
      </div>

      {connError ? <div className="error" role="alert" aria-live="assertive">{connError}</div> : null}
      {connNotice ? <div className="notice" role="status" aria-live="polite">{connNotice}</div> : null}

      {manageOpen && canManage ? (
        <div className="bsc-manage" role="group" aria-label="连接器管理">
          {manage.noChoices ? (
            <div className="bsc-note">当前没有可选的连接器，请先到连接器中心启用。</div>
          ) : (
            <>
              <div className="bsc-mode-choice" role="radiogroup" aria-label="连接器使用范围">
                <label className="bsc-radio">
                  <input type="radio" name={"bsc-mode-" + agentId} checked={draftMode === "inherit_all"} onChange={() => setDraftMode("inherit_all")} />
                  <span>全部继承</span>
                </label>
                <label className="bsc-radio">
                  <input type="radio" name={"bsc-mode-" + agentId} checked={draftMode === "allowlist"} onChange={() => setDraftMode("allowlist")} />
                  <span>只用指定的</span>
                </label>
              </div>
              {draftMode === "allowlist" ? (
                <div className="bsc-checks">
                  {choices.map((choice) => (
                    <label key={choice.connectorId} className="bsc-check-row">
                      <input
                        type="checkbox"
                        checked={selectedAllowedIds.includes(choice.connectorId)}
                        onChange={() => toggleAllowedId(choice.connectorId)}
                      />
                      <span className="bsc-check-name">{choice.name}</span>
                      <span className="bsc-tag">{choice.sourceLabel}</span>
                    </label>
                  ))}
                </div>
              ) : null}
              {manage.emptySelectionHint ? (
                <div className="bsc-hint-warn" role="status">至少勾选 1 个连接器后才能保存。</div>
              ) : null}
              <div className="bsc-manage-actions">
                <button
                  type="button"
                  className="cm-btn cm-btn-sm cm-btn-primary"
                  disabled={manage.saveDisabled}
                  onClick={() => void savePolicy(draftMode, selectedAllowedIds)}
                >
                  {policySaving ? "保存中…" : "保存"}
                </button>
                <button type="button" className="cm-btn cm-btn-sm" disabled={policySaving} onClick={() => setManageOpen(false)}>
                  取消
                </button>
              </div>
            </>
          )}
        </div>
      ) : null}

      {policyLoading ? (
        <div className="bsc-note">正在加载连接器…</div>
      ) : (
        <>
      {cardView.showZeroState ? (
        <div className="bsc-empty">
          <span className="bsc-note">这个 Bot 还没有可用的连接器。</span>
          {onOpenConnectorCenter ? (
            <button type="button" className="cm-btn cm-btn-sm" onClick={onOpenConnectorCenter}>
              去连接器中心添加
            </button>
          ) : null}
        </div>
      ) : null}
      {cardView.showList ? (
        <ul className="bsc-list">
          {rows.map((row) => (
            <li key={row.key} className="bsc-row">
              <div className="bsc-row-main">
                <span className="bsc-row-name" title={row.name}>{row.name}</span>
                <span className={"bsc-tag bsc-tag--" + row.source}>{row.sourceLabel}</span>
                {row.legacy ? <span className="bsc-tag bsc-tag--legacy">旧配置</span> : null}
                <span
                  className={"bsc-status bsc-status--" + (row.status === "启用" ? "on" : row.status === "停用" ? "off" : "error")}
                  title={row.statusDetail}
                >
                  {row.status}
                </span>
                {renderLegacyActions(row)}
              </div>
              {renderLegacyEditor(row)}
            </li>
          ))}
        </ul>
      ) : null}
        </>
      )}

      {!policyLoading && cardView.titleCount > 0 ? <div className="bsc-note">{note}</div> : null}

      {legacyTotal > 0 && canManage ? (
        <div className="bsc-legacy-add">
          <button type="button" className="bsc-text-btn" aria-expanded={legacyAddOpen} onClick={() => setLegacyAddOpen((v) => !v)}>
            {legacyAddOpen ? "收起旧配置添加" : "添加旧配置"}
          </button>
          {legacyAddOpen ? (
            <div className="bsc-legacy-forms">
              {selectedTpl ? (
                <div className="config-form">
                  <select
                    className="field"
                    value={selectedTplId}
                    aria-label="Bot 专属连接器模板"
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
                    name="legacy-binding-server-name"
                    autoComplete="off"
                    value={serverName}
                    onChange={(e) => setServerName(e.target.value)}
                    placeholder="服务标识（可选）"
                  />
                  {(selectedTpl.paramsSchema || []).map((field: any) => (
                    <input
                      key={field.key}
                      className="field"
                      name={"legacy-binding-" + field.key}
                      autoComplete={field.secret ? "new-password" : "off"}
                      type={field.secret ? "password" : "text"}
                      value={addValues[field.key] || ""}
                      onChange={(e) => setAddValues({ ...addValues, [field.key]: e.target.value })}
                      placeholder={field.placeholder || field.label || field.key}
                    />
                  ))}
                  <button type="button" className="cm-btn cm-btn-sm" disabled={busy} onClick={() => void handleConnect()}>
                    {busy ? "保存中…" : "添加 Bot 专属绑定"}
                  </button>
                </div>
              ) : null}
              <div className="config-form">
                <input className="field" name="legacy-manual-mcp-name" autoComplete="off" value={mcpName} onChange={(e) => setMcpName(e.target.value)} placeholder="手动 MCP 名称" />
                <input className="field" name="legacy-manual-mcp-new-url" autoComplete="off" value={mcpUrl} onChange={(e) => setMcpUrl(e.target.value)} placeholder="https://…" />
                <button type="button" className="cm-btn cm-btn-sm" onClick={() => void handleLegacyAdd()}>
                  添加手动 MCP
                </button>
                {mcpError ? <div className="error" role="alert" aria-live="assertive">{mcpError}</div> : null}
              </div>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
