export type TemplateScope = "public" | "department" | "personal";
export type SharedKbScope = "public" | "department";
export type ActorTier = "admin" | "bot_admin" | "member" | "viewer";

export interface BotTemplate {
  id: string;
  name: string;
  summary: string;
  scopeType: TemplateScope;
  department: string;
  systemPrompt: string;
  communicationRules: string;
  suggestedRoutines: string[];
  recommendedModelId: string;
  recommendedModelParams: Record<string, unknown>;
  recommendedConnectorIds: string[];
  sourceAgentId: string;
  status: "active" | "disabled";
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
}

export interface SharedKnowledgeDocument {
  id: string;
  kbId: string;
  originalName: string;
  storageKey: string;
  sizeBytes: number;
  sha256: string;
  uploadedBy: string;
  createdAt: string;
}

export interface SharedKnowledgeBase {
  id: string;
  name: string;
  description: string;
  scopeType: SharedKbScope;
  department: string;
  status: "active" | "disabled";
  documentCount: number;
  documents?: SharedKnowledgeDocument[];
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
}

export interface BotKnowledgeBinding {
  agentId: string;
  kbId: string;
  boundBy: string;
  createdAt: string;
  kb: SharedKnowledgeBase;
}

export interface SoftDegradationCheck {
  warnings: string[];
  modelAvailable: boolean;
  missingConnectorIds: string[];
}

export const ALLOWED_KB_EXTENSIONS = [".md", ".txt", ".json", ".csv", ".yaml", ".yml"] as const;
export const MAX_KB_DOC_BYTES = 5 * 1024 * 1024;

const SENSITIVE_KEY_RE = /(api[_-]?key|secret|password|passwd|authorization|cookie|private[_-]?key|credential|ciphertext|access[_-]?key|signing[_-]?key|token)/i;
const SAFE_TOKEN_COUNT_KEYS = new Set([
  "maxtokens",
  "limittokens",
  "usedtokens",
  "totaltokens",
  "inputtokens",
  "outputtokens",
  "maxtokenslimit",
  "thinkingbudget",
]);

export function templateScopeLabel(scope: TemplateScope | string): string {
  if (scope === "public") return "全企业公共";
  if (scope === "department") return "部门级";
  return "个人级";
}

export function sharedKbScopeLabel(scope: SharedKbScope | string): string {
  return scope === "public" ? "全企业公共" : "部门共享";
}

export function allowedTemplateCreateScopes(tier: ActorTier | string): TemplateScope[] {
  if (tier === "admin") return ["public", "department", "personal"];
  if (tier === "bot_admin") return ["department", "personal"];
  if (tier === "member") return ["personal"];
  return [];
}

export function canEditTemplate(
  tpl: BotTemplate,
  actorUserId: string,
  tier: ActorTier | string,
  actorDepartment: string,
): boolean {
  if (tier === "viewer") return false;
  if (tier === "admin") return true;
  if (tpl.scopeType === "public") return false;
  if (tpl.scopeType === "department") {
    return tier === "bot_admin" && Boolean(actorDepartment) && tpl.department === actorDepartment;
  }
  return tpl.createdBy === actorUserId;
}

export function allowedSharedKbCreateScopes(tier: ActorTier | string): SharedKbScope[] {
  if (tier === "admin") return ["public", "department"];
  if (tier === "bot_admin") return ["department"];
  return [];
}

export function canManageSharedKb(
  kb: SharedKnowledgeBase,
  tier: ActorTier | string,
  actorDepartment: string,
): boolean {
  if (tier === "admin") return true;
  if (tier === "bot_admin" && kb.scopeType === "department") {
    return Boolean(actorDepartment) && kb.department === actorDepartment;
  }
  return false;
}

export function evaluateTemplateSoftDegradation(
  tpl: Pick<BotTemplate, "recommendedModelId" | "recommendedConnectorIds">,
  availableModels: Array<{ id?: string; modelId?: string; enabled?: boolean }>,
  availableConnectors: Array<{ id?: string; templateId?: string; enabled?: boolean }>,
): SoftDegradationCheck {
  const warnings: string[] = [];
  let modelAvailable = true;
  const recModel = String(tpl.recommendedModelId || "").trim();
  if (recModel) {
    const found = (availableModels || []).find(
      (m) => (m.id === recModel || m.modelId === recModel) && m.enabled !== false,
    );
    if (!found) {
      modelAvailable = false;
      warnings.push(`推荐模型「${recModel}」当前已停用或不存在，创建时将自动软降级为平台默认模型。`);
    }
  }

  const missingConnectorIds: string[] = [];
  const recConns = Array.isArray(tpl.recommendedConnectorIds) ? tpl.recommendedConnectorIds : [];
  if (recConns.length > 0) {
    const enabledSet = new Set(
      (availableConnectors || [])
        .filter((c) => c.enabled !== false)
        .flatMap((c) => [c.id, c.templateId].filter(Boolean) as string[]),
    );
    for (const cid of recConns) {
      if (!enabledSet.has(cid)) {
        missingConnectorIds.push(cid);
      }
    }
    if (missingConnectorIds.length > 0) {
      warnings.push(`推荐连接器「${missingConnectorIds.join("、")}」已停用或缺失，已自动跳过，您仍可继续创建 Bot。`);
    }
  }

  return { warnings, modelAvailable, missingConnectorIds };
}

export function sanitizeParamsForTemplate(raw: Record<string, unknown> | undefined | null): Record<string, unknown> {
  if (!raw || typeof raw !== "object") return {};
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(raw)) {
    const norm = k.toLowerCase().replace(/[_-]/g, "");
    if (!SAFE_TOKEN_COUNT_KEYS.has(norm) && SENSITIVE_KEY_RE.test(k)) {
      continue;
    }
    if (typeof v === "string" && (/\bsk-[A-Za-z0-9_-]{8,}/.test(v) || /\bBearer\s+\S{6,}/i.test(v))) {
      continue;
    }
    out[k] = v;
  }
  return out;
}

export function sanitizeBotConfigForTemplate(detail: any) {
  const name = String(detail?.name || detail?.catalog?.displayName || "").trim();
  const summary = String(detail?.profile?.summary || detail?.summary || "").trim();
  const systemPrompt = String(detail?.system_prompt || detail?.definition?.system || "").trim();
  const communicationRules = String(detail?.profile?.rules || "").trim();
  const exampleTask = String(detail?.profile?.example_task || "").trim();
  const suggestedRoutines = exampleTask ? [exampleTask] : [];
  const recommendedModelId = String(detail?.model_config?.modelRefId || detail?.modelRefId || "").trim();
  const recommendedModelParams = sanitizeParamsForTemplate(detail?.model_config?.params || {});
  const recommendedConnectorIds = Array.isArray(detail?.connectors)
    ? detail.connectors
        .map((c: any) => String(c?.templateId || c?.template_id || "").trim())
        .filter(Boolean)
    : [];

  return {
    name: name ? `${name} 模板` : "",
    summary,
    systemPrompt,
    communicationRules,
    suggestedRoutines,
    recommendedModelId,
    recommendedModelParams,
    recommendedConnectorIds: Array.from(new Set(recommendedConnectorIds)),
    sourceAgentId: String(detail?.agent_id || ""),
  };
}

export function validateKbFileClientSide(fileName: string, sizeBytes: number): { ok: boolean; error?: string } {
  const trimmed = String(fileName || "").trim();
  if (!trimmed || trimmed.includes("..") || trimmed.includes("/") || trimmed.includes("\\")) {
    return { ok: false, error: "文件名不合法（禁止包含路径分隔符或 ..）" };
  }
  const dot = trimmed.lastIndexOf(".");
  const ext = dot >= 0 ? trimmed.slice(dot).toLowerCase() : "";
  if (!(ALLOWED_KB_EXTENSIONS as readonly string[]).includes(ext)) {
    return { ok: false, error: "不支持的文件格式，仅支持 .md、.txt、.json、.csv、.yaml、.yml" };
  }
  if (sizeBytes > MAX_KB_DOC_BYTES) {
    return { ok: false, error: "单文件体积超过 5 MB 上限" };
  }
  return { ok: true };
}

export function formatFileSize(bytes: number): string {
  const n = Number(bytes || 0);
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(2)} MB`;
}
