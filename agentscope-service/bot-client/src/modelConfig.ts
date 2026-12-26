export type ModelProtocol = "openai" | "anthropic" | "dashscope";

export interface ModelParams {
  temperature?: number;
  topP?: number;
  maxTokens?: number;
  historyRounds?: number;
  enableThinking?: boolean;
  thinkingBudget?: number;
  reasoningEffort?: string;
}

export interface PlatformModel {
  id: string;
  displayName: string;
  protocol: string;
  modelId: string;
  baseUrl: string;
  apiKeyConfigured: boolean;
  apiKeyMask: string;
  enabled: boolean;
  isDefault: boolean;
  maxTokensLimit: number;
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
}

export interface PersonalModel {
  id: string;
  userId: string;
  displayName: string;
  protocol: string;
  modelId: string;
  baseUrl: string;
  apiKeyConfigured: boolean;
  apiKeyMask: string;
  enabled: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface BotModelConfig {
  agentId: string;
  modelSource: "" | "platform" | "user";
  modelRefId: string;
  params: ModelParams;
  locked: boolean;
  updatedBy: string;
  updatedAt: string;
}

export interface BotModelConfigResponse {
  config: BotModelConfig;
  platformDefault: PlatformModel | null;
  canEdit: boolean;
}

export interface ConversationModelPref {
  userId: string;
  sessionId: string;
  agentId: string;
  modelSource: "" | "platform" | "user";
  modelRefId: string;
  params: ModelParams;
  updatedAt: string;
}

export interface ConversationModelPrefResponse {
  pref: ConversationModelPref | null;
  botConfig: BotModelConfig;
  locked: boolean;
  canOverride: boolean;
  platformModels: PlatformModel[];
  personalModels: PersonalModel[];
  platformDefault: PlatformModel | null;
}

export type ParamPresetKey = "strict" | "balanced" | "creative";

export interface ParamPresetDef {
  key: ParamPresetKey;
  label: string;
  description: string;
  temperature: number;
  topP: number;
}

export const PARAM_PRESETS: readonly ParamPresetDef[] = [
  { key: "strict", label: "严谨", description: "低随机性，适合代码、分析与事实问答", temperature: 0.2, topP: 0.85 },
  { key: "balanced", label: "均衡", description: "稳健与自然兼顾，适合日常办公协作", temperature: 0.7, topP: 0.95 },
  { key: "creative", label: "发散", description: "高创造力，适合头脑风暴与文案撰写", temperature: 1.0, topP: 0.98 },
];

export function detectParamPreset(params?: ModelParams | null): ParamPresetKey | "custom" {
  if (!params) return "custom";
  const temp = params.temperature;
  const topP = params.topP;
  if (typeof temp !== "number" || typeof topP !== "number") return "custom";
  for (const preset of PARAM_PRESETS) {
    if (Math.abs(temp - preset.temperature) < 0.001 && Math.abs(topP - preset.topP) < 0.001) {
      return preset.key;
    }
  }
  return "custom";
}

export function applyParamPreset(params: ModelParams, presetKey: ParamPresetKey): ModelParams {
  const found = PARAM_PRESETS.find((p) => p.key === presetKey);
  if (!found) return { ...params };
  return {
    ...params,
    temperature: found.temperature,
    topP: found.topP,
  };
}

export function validateModelParams(params: ModelParams): string | null {
  if (params.temperature !== undefined) {
    if (!Number.isFinite(params.temperature) || params.temperature < 0 || params.temperature > 2) {
      return "temperature 须在 0 到 2 之间";
    }
  }
  if (params.topP !== undefined) {
    if (!Number.isFinite(params.topP) || params.topP < 0 || params.topP > 1) {
      return "top_p 须在 0 到 1 之间";
    }
  }
  if (params.maxTokens !== undefined) {
    if (!Number.isInteger(params.maxTokens) || params.maxTokens < 1 || params.maxTokens > 262144) {
      return "max_tokens 须为 1 到 262144 之间的整数";
    }
  }
  if (params.historyRounds !== undefined) {
    if (!Number.isInteger(params.historyRounds) || params.historyRounds < 1 || params.historyRounds > 200) {
      return "上下文保留轮数须为 1 到 200 之间的整数（留空则不裁剪）";
    }
  }
  return null;
}

export function validateBaseUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return "Base URL 格式无效，请输入完整 http(s):// 地址";
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return "Base URL 仅支持 http 或 https 协议";
  }
  if (!parsed.hostname) {
    return "Base URL 缺少主机名";
  }
  return null;
}

export function formatApiKeyStatus(configured: boolean, mask?: string): string {
  if (!configured) return "未配置";
  const clean = (mask || "").trim();
  return clean ? `已配置（${clean}）` : "已配置";
}

export function protocolLabel(protocol: string): string {
  const p = (protocol || "").trim().toLowerCase();
  if (p === "anthropic") return "Anthropic";
  if (p === "dashscope") return "DashScope";
  return "OpenAI 兼容";
}

export function resolveEffectiveModelLabel(data?: ConversationModelPrefResponse | null): string {
  if (!data) return "默认模型";
  const findPlatform = (id: string) => data.platformModels.find((m) => m.id === id);
  const findPersonal = (id: string) => data.personalModels.find((m) => m.id === id);

  if (!data.locked && data.pref && data.pref.modelSource && data.pref.modelRefId) {
    if (data.pref.modelSource === "user") {
      const m = findPersonal(data.pref.modelRefId);
      if (m) return `${m.displayName}（个人）`;
    } else if (data.pref.modelSource === "platform") {
      const m = findPlatform(data.pref.modelRefId);
      if (m) return m.displayName;
    }
  }

  if (data.botConfig?.modelSource === "platform" && data.botConfig.modelRefId) {
    const m = findPlatform(data.botConfig.modelRefId);
    if (m) return m.displayName;
  }

  if (data.platformDefault) {
    return data.platformDefault.displayName;
  }

  return "环境默认模型";
}

export function summarizeModelParams(params?: ModelParams | null): string {
  if (!params) return "使用默认参数";
  const parts: string[] = [];
  const preset = detectParamPreset(params);
  if (preset !== "custom") {
    const label = PARAM_PRESETS.find((p) => p.key === preset)?.label || preset;
    parts.push(`档位：${label}`);
  } else {
    if (typeof params.temperature === "number") parts.push(`T=${params.temperature}`);
    if (typeof params.topP === "number") parts.push(`topP=${params.topP}`);
  }
  if (typeof params.maxTokens === "number") parts.push(`上限 ${params.maxTokens}`);
  if (typeof params.historyRounds === "number") parts.push(`保留 ${params.historyRounds} 轮`);
  if (params.enableThinking === true) parts.push("深度思考开");
  if (params.enableThinking === false) parts.push("深度思考关");
  return parts.length ? parts.join(" · ") : "使用默认参数";
}
