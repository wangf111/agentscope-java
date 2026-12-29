// Bot 详情右侧栏：连接器与 IM 通道的展示模型（纯函数，便于单测）。

export type ConnectorSource = "global" | "personal" | "bot";
export type ConnectorStatus = "启用" | "停用" | "异常";

export type ConnectorRow = {
  key: string;
  name: string;
  source: ConnectorSource;
  sourceLabel: "全局" | "个人" | "Bot 专属";
  legacy: boolean;
  legacyKind?: "binding" | "manual";
  status: ConnectorStatus;
  statusDetail?: string;
  raw: any;
};

export type ConnectorChoice = {
  connectorId: string;
  name: string;
  sourceLabel: "全局" | "个人";
};

const SOURCE_LABEL: Record<ConnectorSource, ConnectorRow["sourceLabel"]> = {
  global: "全局",
  personal: "个人",
  bot: "Bot 专属",
};

export function connectorDisplayName(item: any): string {
  return String(item?.displayName || item?.templateName || item?.template?.name || item?.serverName || item?.name || item?.connectorId || "").trim();
}

export function connectorSource(item: any): ConnectorSource {
  const explicit = String(item?.source || "").trim().toLowerCase();
  if (explicit === "global" || explicit === "org") return "global";
  if (explicit === "personal") return "personal";
  if (explicit === "bot") return "bot";
  return item?.scope === "personal" ? "personal" : "global";
}

export function globalConnectorStatus(item: any): { status: ConnectorStatus; detail?: string } {
  if (item?.enabled === false) return { status: "停用" };
  const test = String(item?.lastTestStatus || "").toLowerCase();
  if (test === "error" || test === "failed" || test === "fail") {
    return { status: "异常", detail: String(item?.lastTestMessage || "").trim() || undefined };
  }
  return { status: "启用" };
}

export function buildConnectorRows(input: {
  effectiveGlobalConnectors?: any[] | null;
  bindings?: any[] | null;
  mcpServers?: any[] | null;
}): ConnectorRow[] {
  const rows: ConnectorRow[] = [];
  for (const item of input.effectiveGlobalConnectors || []) {
    if (!item) continue;
    const source = connectorSource(item);
    const st = globalConnectorStatus(item);
    rows.push({
      key: "global:" + String(item.connectorId || item.serverName || rows.length),
      name: connectorDisplayName(item),
      source,
      sourceLabel: SOURCE_LABEL[source],
      legacy: false,
      status: st.status,
      statusDetail: st.detail,
      raw: item,
    });
  }
  for (const b of input.bindings || []) {
    if (!b) continue;
    rows.push({
      key: "binding:" + String(b.bindingId || b.serverName || rows.length),
      name: String(b.serverName || b.templateName || b.template?.name || "").trim(),
      source: "bot",
      sourceLabel: "Bot 专属",
      legacy: true,
      legacyKind: "binding",
      status: b.enabled === false ? "停用" : "启用",
      raw: b,
    });
  }
  for (const s of input.mcpServers || []) {
    if (!s) continue;
    const url = String(s.url || "").trim();
    rows.push({
      key: "manual:" + String(s.name || rows.length),
      name: String(s.name || "").trim(),
      source: "bot",
      sourceLabel: "Bot 专属",
      legacy: true,
      legacyKind: "manual",
      status: url ? "启用" : "异常",
      statusDetail: url ? undefined : "未配置 MCP URL",
      raw: s,
    });
  }
  return rows;
}

export function legacyConnectorCount(bindings?: any[] | null, mcpServers?: any[] | null): number {
  return (bindings || []).filter(Boolean).length + (mcpServers || []).filter(Boolean).length;
}

export function connectorChoices(available?: any[] | null): ConnectorChoice[] {
  return (available || [])
    .filter((item) => item && item.connectorId)
    .map((item) => ({
      connectorId: String(item.connectorId),
      name: connectorDisplayName(item),
      sourceLabel: connectorSource(item) === "personal" ? "个人" : "全局",
    }));
}

export type ManageView = {
  showManageButton: boolean;
  noChoices: boolean;
  showSave: boolean;
  showSwitchBack: boolean;
  saveDisabled: boolean;
  emptySelectionHint: boolean;
};

export function manageView(input: {
  canManage: boolean;
  open: boolean;
  choiceCount: number;
  draftMode: "inherit_all" | "allowlist";
  selectedCount: number;
  saving?: boolean;
}): ManageView {
  const showManageButton = Boolean(input.canManage);
  if (!showManageButton || !input.open) {
    return { showManageButton, noChoices: false, showSave: false, showSwitchBack: false, saveDisabled: true, emptySelectionHint: false };
  }
  if (input.choiceCount === 0) {
    return { showManageButton, noChoices: true, showSave: false, showSwitchBack: false, saveDisabled: true, emptySelectionHint: false };
  }
  const emptySelection = input.draftMode === "allowlist" && input.selectedCount === 0;
  return {
    showManageButton,
    noChoices: false,
    showSave: true,
    showSwitchBack: false,
    saveDisabled: emptySelection || Boolean(input.saving),
    emptySelectionHint: emptySelection,
  };
}

export type ChannelStatus = "运行中" | "已停用" | "已暂停";

export type ImChannelRow = {
  key: string;
  name: string;
  title?: string;
  typeLabel: "钉钉机器人" | "群路由" | "个人钉钉分身";
  status: ChannelStatus;
  readonly: boolean;
};

export function channelRuntimeStatus(ch: any): ChannelStatus {
  return ch?.disabled !== false ? "已停用" : "运行中";
}

export function shortGroupLabel(groupId: string): string {
  const id = String(groupId || "");
  return "群 ···" + id.slice(-6);
}

export function groupDisplayName(groupId: string, groupTargets?: any[] | null): { name: string; title: string } {
  const id = String(groupId || "");
  const hit = (groupTargets || []).find((t) => t && String(t.openConversationId || "").trim() === id && String(t.name || "").trim());
  if (hit) return { name: String(hit.name).trim(), title: id };
  return { name: shortGroupLabel(id), title: id };
}

export function dwsAvatarStatus(account: any, route: any): ChannelStatus {
  if (account?.emergencyStopped || account?.status === "paused") return "已暂停";
  if (!route || route.enabled === false) return "已停用";
  if (!account || account.status !== "connected") return "已停用";
  return "运行中";
}

export function buildImChannelRows(input: {
  agentId: string;
  channels?: any[] | null;
  groupTargets?: any[] | null;
  dwsAccount?: any;
  dwsRoutes?: any[] | null;
}): ImChannelRow[] {
  const agentId = String(input.agentId || "");
  const rows: ImChannelRow[] = [];
  if (!agentId) return rows;
  for (const ch of input.channels || []) {
    if (!ch) continue;
    const channelId = String(ch.channel_id || ch.channelId || "");
    const status = channelRuntimeStatus(ch);
    const defaultAgent = String(ch.default_agent_id ?? ch.defaultAgentId ?? "");
    if (defaultAgent === agentId) {
      rows.push({
        key: "default:" + channelId,
        name: channelId,
        typeLabel: "钉钉机器人",
        status,
        readonly: true,
      });
    }
    const gb = ch.properties?.groupBindings;
    if (gb && typeof gb === "object") {
      for (const [groupId, target] of Object.entries(gb)) {
        if (String(target) !== agentId) continue;
        const label = groupDisplayName(groupId, input.groupTargets);
        rows.push({
          key: "group:" + channelId + ":" + groupId,
          name: label.name,
          title: label.title,
          typeLabel: "群路由",
          status,
          readonly: true,
        });
      }
    }
  }
  const account = input.dwsAccount;
  if (account && account.status !== "unbound") {
    for (const route of input.dwsRoutes || []) {
      if (!route || String(route.targetAgentId || "") !== agentId) continue;
      rows.push({
        key: "dws:" + String(route.id || route.name || rows.length),
        name: String(route.name || account.displayName || "个人钉钉分身").trim(),
        typeLabel: "个人钉钉分身",
        status: dwsAvatarStatus(account, route),
        readonly: true,
      });
    }
  }
  return rows;
}
