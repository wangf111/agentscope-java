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
  /** 是否计入标题 N：与运行时实际加载口径一致。 */
  effective: boolean;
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

/**
 * 运行时口径（控制面 resolveRuntimeConnectors）：
 * - 全局/个人连接器：候选集只含 enabled 的连接器（loadCandidateGlobalConnectorsForBot → onlyEnabled=true），
 *   再按 Bot policy 过滤（inherit_all 全部；allowlist 只留白名单）。policy 接口返回的
 *   effectiveGlobalConnectors 就是这一结果。连通性测试失败（lastTestStatus=error）不影响加载，仍计入。
 * - 旧 Bot 专属绑定：只加载 enabled 的（loadBotConnectorBindings(..., true)）。
 * - 旧手动 MCP：保存在 Bot 定义 mcpServers 中，数据面原样并入运行时，没有 enabled 开关；
 *   仅当数据里显式 enabled=false 时视为不生效。URL 为空只标「异常」，仍会被加载，计入。
 */
export function legacyBindingEffective(binding: any): boolean {
  return Boolean(binding) && binding.enabled !== false;
}

export function legacyManualMcpEffective(server: any): boolean {
  return Boolean(server) && server.enabled !== false;
}

export function globalConnectorEffective(item: any): boolean {
  return Boolean(item) && item.enabled !== false;
}

export function isConnectorRowEffective(row: Pick<ConnectorRow, "effective">): boolean {
  return row.effective === true;
}

/** 标题「连接器 · N」的 N：只计生效的行，列表与标题共用。 */
export function effectiveConnectorCount(rows: ConnectorRow[]): number {
  return rows.filter(isConnectorRowEffective).length;
}

export type ConnectorCardView = {
  titleCount: number;
  /** 生效数为 0 时显示一行提示和「去连接器中心添加」。 */
  showZeroState: boolean;
  /** 列表展示全部行（含停用的旧配置，如实标注「停用」），便于重新启用。 */
  showList: boolean;
};

export function connectorCardView(rows: ConnectorRow[]): ConnectorCardView {
  const titleCount = effectiveConnectorCount(rows);
  return { titleCount, showZeroState: titleCount === 0, showList: rows.length > 0 };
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
      effective: globalConnectorEffective(item),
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
      effective: legacyBindingEffective(b),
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
      status: s.enabled === false ? "停用" : url ? "启用" : "异常",
      statusDetail: s.enabled === false ? undefined : url ? undefined : "未配置 MCP URL",
      effective: legacyManualMcpEffective(s),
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

export type ConnectorHintDetail = {
  agent_id?: string;
  profile?: { is_personal_primary?: unknown } | null;
} | null;

/** 连接器卡片灰字：公共与私有沿用控制面 policy.isPublicBot 的判定。 */
export function connectorCardHint(input: {
  policy?: { isPublicBot?: boolean } | null;
  agentId: string;
  primaryBotId?: string;
  detail?: ConnectorHintDetail;
}): string {
  const { policy, agentId, primaryBotId, detail } = input;
  if (!policy) {
    return "";
  }
  if (policy.isPublicBot) {
    return "只使用企业公共连接器。";
  }
  const profileFlag = detail?.agent_id === agentId ? detail.profile?.is_personal_primary : false;
  const personalPrimary =
    (Boolean(agentId) && primaryBotId === agentId) ||
    profileFlag === true ||
    profileFlag === "true";
  if (personalPrimary) {
    return "可使用企业连接器和你的个人连接器。";
  }
  return "可使用企业连接器和创建人本人的个人连接器。";
}
