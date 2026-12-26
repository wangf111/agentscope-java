import { useCallback, useEffect, useMemo, useState } from "react";
import { api } from "./api";
import { canManageBots, canManageRoles, primaryEnterpriseRole, primaryRoleLabel } from "./enterpriseRoles";
import {
  PARAM_PRESETS,
  applyParamPreset,
  detectParamPreset,
  formatApiKeyStatus,
  protocolLabel,
  validateBaseUrl,
  validateModelParams,
  type BotModelConfigResponse,
  type ModelParams,
  type PersonalModel,
  type PlatformModel,
} from "./modelConfig";
import "./model-config.css";

type ConfigTab = "platform" | "personal" | "bots";

interface PlatformFormState {
  id: string;
  displayName: string;
  protocol: string;
  modelId: string;
  baseUrl: string;
  apiKey: string;
  enabled: boolean;
  isDefault: boolean;
  maxTokensLimit: string;
}

interface PersonalFormState {
  id: string;
  displayName: string;
  protocol: string;
  modelId: string;
  baseUrl: string;
  apiKey: string;
  enabled: boolean;
}

const EMPTY_PLATFORM_FORM: PlatformFormState = {
  id: "",
  displayName: "",
  protocol: "openai",
  modelId: "",
  baseUrl: "",
  apiKey: "",
  enabled: true,
  isDefault: false,
  maxTokensLimit: "8192",
};

const EMPTY_PERSONAL_FORM: PersonalFormState = {
  id: "",
  displayName: "",
  protocol: "openai",
  modelId: "",
  baseUrl: "",
  apiKey: "",
  enabled: true,
};

function parseOptionalNumber(raw: string): number | undefined {
  const s = raw.trim();
  if (!s) return undefined;
  const n = Number(s);
  return Number.isFinite(n) ? n : NaN;
}

function parseOptionalInt(raw: string): number | undefined {
  const s = raw.trim();
  if (!s) return undefined;
  const n = Number(s);
  return Number.isInteger(n) ? n : NaN;
}

export function ModelConfigView({
  user,
  bots,
  onBack,
}: {
  user: any;
  bots: any[];
  onBack: () => void;
}) {
  const isAdmin = canManageRoles(user);
  const canManageAnyBot = isAdmin || canManageBots(user);
  const roleKey = primaryEnterpriseRole(user);
  const roleLabel = primaryRoleLabel(user);

  const [tab, setTab] = useState<ConfigTab>("platform");
  const [error, setError] = useState("");
  const [success, setSuccess] = useState("");

  // Platform catalog state
  const [platformModels, setPlatformModels] = useState<PlatformModel[]>([]);
  const [platformLoading, setPlatformLoading] = useState(false);
  const [platformFormOpen, setPlatformFormOpen] = useState(false);
  const [platformForm, setPlatformForm] = useState<PlatformFormState>(EMPTY_PLATFORM_FORM);
  const [platformSaving, setPlatformSaving] = useState(false);
  const [confirmDeletePlatformId, setConfirmDeletePlatformId] = useState("");

  // Personal custom models state
  const [personalModels, setPersonalModels] = useState<PersonalModel[]>([]);
  const [personalLoading, setPersonalLoading] = useState(false);
  const [personalFormOpen, setPersonalFormOpen] = useState(false);
  const [personalForm, setPersonalForm] = useState<PersonalFormState>(EMPTY_PERSONAL_FORM);
  const [personalSaving, setPersonalSaving] = useState(false);
  const [confirmDeletePersonalId, setConfirmDeletePersonalId] = useState("");

  // Bot default & lock state
  const [selectedBotId, setSelectedBotId] = useState<string>("");
  const [botConfigResp, setBotConfigResp] = useState<BotModelConfigResponse | null>(null);
  const [botLoading, setBotLoading] = useState(false);
  const [botSaving, setBotSaving] = useState(false);
  const [botModelRefId, setBotModelRefId] = useState("");
  const [botLocked, setBotLocked] = useState(false);
  const [botTemp, setBotTemp] = useState("");
  const [botTopP, setBotTopP] = useState("");
  const [botMaxTokens, setBotMaxTokens] = useState("");
  const [botHistoryRounds, setBotHistoryRounds] = useState("");
  const [botThinking, setBotThinking] = useState<"default" | "on" | "off">("default");

  const enabledPlatformModels = useMemo(
    () => platformModels.filter((m) => m.enabled),
    [platformModels],
  );

  const loadPlatformModels = useCallback(async () => {
    setPlatformLoading(true);
    try {
      const res = await api.listPlatformModels(isAdmin);
      setPlatformModels(Array.isArray(res?.items) ? res.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载平台模型目录失败");
    } finally {
      setPlatformLoading(false);
    }
  }, [isAdmin]);

  const loadPersonalModels = useCallback(async () => {
    setPersonalLoading(true);
    try {
      const res = await api.listPersonalModels();
      setPersonalModels(Array.isArray(res?.items) ? res.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载个人自定义模型失败");
    } finally {
      setPersonalLoading(false);
    }
  }, []);

  const loadBotConfig = useCallback(async (agentId: string) => {
    if (!agentId) return;
    setBotLoading(true);
    setError("");
    setSuccess("");
    try {
      const res: BotModelConfigResponse = await api.getBotModelConfig(agentId);
      setBotConfigResp(res);
      const cfg = res.config;
      setBotModelRefId(cfg.modelSource === "platform" ? cfg.modelRefId : "");
      setBotLocked(Boolean(cfg.locked));
      setBotTemp(typeof cfg.params?.temperature === "number" ? String(cfg.params.temperature) : "");
      setBotTopP(typeof cfg.params?.topP === "number" ? String(cfg.params.topP) : "");
      setBotMaxTokens(typeof cfg.params?.maxTokens === "number" ? String(cfg.params.maxTokens) : "");
      setBotHistoryRounds(typeof cfg.params?.historyRounds === "number" ? String(cfg.params.historyRounds) : "");
      setBotThinking(
        cfg.params?.enableThinking === true ? "on" : cfg.params?.enableThinking === false ? "off" : "default",
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载 Bot 模型配置失败");
    } finally {
      setBotLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadPlatformModels();
    void loadPersonalModels();
  }, [loadPlatformModels, loadPersonalModels]);

  useEffect(() => {
    if (tab === "bots" && canManageAnyBot && !selectedBotId && bots.length > 0) {
      const firstId = bots[0]?.agent_id || "";
      if (firstId) setSelectedBotId(firstId);
    }
  }, [tab, canManageAnyBot, selectedBotId, bots]);

  useEffect(() => {
    if (tab === "bots" && selectedBotId) {
      void loadBotConfig(selectedBotId);
    }
  }, [tab, selectedBotId, loadBotConfig]);

  // ---- Platform CRUD handlers ----
  function openCreatePlatform() {
    setError("");
    setSuccess("");
    setPlatformForm(EMPTY_PLATFORM_FORM);
    setPlatformFormOpen(true);
  }

  function openEditPlatform(item: PlatformModel) {
    setError("");
    setSuccess("");
    setPlatformForm({
      id: item.id,
      displayName: item.displayName,
      protocol: item.protocol || "openai",
      modelId: item.modelId,
      baseUrl: item.baseUrl,
      apiKey: "",
      enabled: item.enabled,
      isDefault: item.isDefault,
      maxTokensLimit: String(item.maxTokensLimit || 8192),
    });
    setPlatformFormOpen(true);
  }

  async function submitPlatformForm() {
    setError("");
    setSuccess("");
    if (!platformForm.displayName.trim() || !platformForm.modelId.trim()) {
      setError("请填写模型展示名称与 Model ID");
      return;
    }
    const urlErr = validateBaseUrl(platformForm.baseUrl);
    if (urlErr) {
      setError(urlErr);
      return;
    }
    const limitNum = Number(platformForm.maxTokensLimit);
    if (!Number.isInteger(limitNum) || limitNum < 1 || limitNum > 262144) {
      setError("单次最大输出上限须为 1 到 262144 之间的整数");
      return;
    }

    setPlatformSaving(true);
    try {
      const payload: Record<string, unknown> = {
        displayName: platformForm.displayName.trim(),
        protocol: platformForm.protocol,
        modelId: platformForm.modelId.trim(),
        baseUrl: platformForm.baseUrl.trim(),
        enabled: platformForm.enabled,
        isDefault: platformForm.isDefault,
        maxTokensLimit: limitNum,
      };
      if (platformForm.apiKey.trim()) {
        payload.apiKey = platformForm.apiKey.trim();
      }
      if (platformForm.id) {
        await api.updatePlatformModel(platformForm.id, payload);
        setSuccess("平台模型已更新");
      } else {
        await api.createPlatformModel(payload);
        setSuccess("平台模型已创建");
      }
      setPlatformFormOpen(false);
      setPlatformForm(EMPTY_PLATFORM_FORM);
      await loadPlatformModels();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存平台模型失败");
    } finally {
      setPlatformSaving(false);
    }
  }

  async function togglePlatformEnabled(item: PlatformModel) {
    setError("");
    setSuccess("");
    try {
      await api.updatePlatformModel(item.id, { enabled: !item.enabled });
      setSuccess(item.enabled ? "已停用平台模型" : "已启用平台模型");
      await loadPlatformModels();
    } catch (err) {
      setError(err instanceof Error ? err.message : "切换模型状态失败");
    }
  }

  async function setPlatformDefault(item: PlatformModel) {
    setError("");
    setSuccess("");
    try {
      await api.updatePlatformModel(item.id, { isDefault: true, enabled: true });
      setSuccess(`已将「${item.displayName}」设为平台默认模型`);
      await loadPlatformModels();
    } catch (err) {
      setError(err instanceof Error ? err.message : "设置默认模型失败");
    }
  }

  async function confirmDeletePlatform(id: string) {
    setError("");
    setSuccess("");
    try {
      await api.deletePlatformModel(id);
      setConfirmDeletePlatformId("");
      setSuccess("平台模型已删除");
      await loadPlatformModels();
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除平台模型失败");
    }
  }

  // ---- Personal CRUD handlers ----
  function openCreatePersonal() {
    setError("");
    setSuccess("");
    setPersonalForm(EMPTY_PERSONAL_FORM);
    setPersonalFormOpen(true);
  }

  function openEditPersonal(item: PersonalModel) {
    setError("");
    setSuccess("");
    setPersonalForm({
      id: item.id,
      displayName: item.displayName,
      protocol: item.protocol || "openai",
      modelId: item.modelId,
      baseUrl: item.baseUrl,
      apiKey: "",
      enabled: item.enabled,
    });
    setPersonalFormOpen(true);
  }

  async function submitPersonalForm() {
    setError("");
    setSuccess("");
    if (!personalForm.displayName.trim() || !personalForm.modelId.trim() || !personalForm.baseUrl.trim()) {
      setError("请填写展示名称、Model ID 与 Base URL");
      return;
    }
    const urlErr = validateBaseUrl(personalForm.baseUrl);
    if (urlErr) {
      setError(urlErr);
      return;
    }

    setPersonalSaving(true);
    try {
      const payload: Record<string, unknown> = {
        displayName: personalForm.displayName.trim(),
        protocol: personalForm.protocol,
        modelId: personalForm.modelId.trim(),
        baseUrl: personalForm.baseUrl.trim(),
        enabled: personalForm.enabled,
      };
      if (personalForm.apiKey.trim()) {
        payload.apiKey = personalForm.apiKey.trim();
      }
      if (personalForm.id) {
        await api.updatePersonalModel(personalForm.id, payload);
        setSuccess("个人自定义模型已更新");
      } else {
        await api.createPersonalModel(payload);
        setSuccess("个人自定义模型已创建");
      }
      setPersonalFormOpen(false);
      setPersonalForm(EMPTY_PERSONAL_FORM);
      await loadPersonalModels();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存个人自定义模型失败");
    } finally {
      setPersonalSaving(false);
    }
  }

  async function togglePersonalEnabled(item: PersonalModel) {
    setError("");
    setSuccess("");
    try {
      await api.updatePersonalModel(item.id, { enabled: !item.enabled });
      setSuccess(item.enabled ? "已停用个人模型" : "已启用个人模型");
      await loadPersonalModels();
    } catch (err) {
      setError(err instanceof Error ? err.message : "切换个人模型状态失败");
    }
  }

  async function confirmDeletePersonal(id: string) {
    setError("");
    setSuccess("");
    try {
      await api.deletePersonalModel(id);
      setConfirmDeletePersonalId("");
      setSuccess("个人自定义模型已删除");
      await loadPersonalModels();
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除个人模型失败");
    }
  }

  // ---- Bot Default & Lock handlers ----
  const currentBotParams: ModelParams = useMemo(() => {
    const p: ModelParams = {};
    const t = parseOptionalNumber(botTemp);
    const tp = parseOptionalNumber(botTopP);
    const mt = parseOptionalInt(botMaxTokens);
    const hr = parseOptionalInt(botHistoryRounds);
    if (t !== undefined) p.temperature = t;
    if (tp !== undefined) p.topP = tp;
    if (mt !== undefined) p.maxTokens = mt;
    if (hr !== undefined) p.historyRounds = hr;
    if (botThinking === "on") p.enableThinking = true;
    if (botThinking === "off") p.enableThinking = false;
    return p;
  }, [botTemp, botTopP, botMaxTokens, botHistoryRounds, botThinking]);

  const activeBotPreset = detectParamPreset(currentBotParams);

  function applyBotPreset(key: "strict" | "balanced" | "creative") {
    const next = applyParamPreset(currentBotParams, key);
    setBotTemp(next.temperature !== undefined ? String(next.temperature) : "");
    setBotTopP(next.topP !== undefined ? String(next.topP) : "");
  }

  async function saveBotConfig() {
    if (!selectedBotId) return;
    setError("");
    setSuccess("");
    const paramErr = validateModelParams(currentBotParams);
    if (paramErr) {
      setError(paramErr);
      return;
    }
    setBotSaving(true);
    try {
      const payload = {
        modelSource: botModelRefId ? "platform" : "",
        modelRefId: botModelRefId,
        params: currentBotParams,
        locked: botLocked,
      };
      await api.putBotModelConfig(selectedBotId, payload);
      setSuccess(botLocked ? "Bot 默认模型与参数已保存，并已锁定" : "Bot 默认模型与参数已保存");
      await loadBotConfig(selectedBotId);
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存 Bot 模型配置失败");
    } finally {
      setBotSaving(false);
    }
  }

  const selectedBot = bots.find((b) => b.agent_id === selectedBotId);

  return (
    <div className="mc-page">
      <div className="mc-header">
        <div className="mc-header-left">
          <div className="mc-title-row">
            <h1 className="mc-title">模型参数配置</h1>
            <span className={`mc-badge mc-badge--${roleKey}`}>{roleLabel}</span>
          </div>
          <p className="mc-subtitle">
            统一管理平台公共模型目录、个人自定义模型以及 Bot 默认模型与锁定策略。密钥均采用 AES-GCM 密文存储，只写不回显。
          </p>
        </div>
        <button type="button" className="mc-btn" onClick={onBack}>
          返回广场
        </button>
      </div>

      <div className="mc-tabs" role="tablist">
        <button
          type="button"
          role="tab"
          aria-selected={tab === "platform"}
          className={`mc-tab${tab === "platform" ? " mc-tab--active" : ""}`}
          onClick={() => {
            setTab("platform");
            setError("");
            setSuccess("");
          }}
        >
          平台模型目录
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "personal"}
          className={`mc-tab${tab === "personal" ? " mc-tab--active" : ""}`}
          onClick={() => {
            setTab("personal");
            setError("");
            setSuccess("");
          }}
        >
          我的自定义模型
        </button>
        {canManageAnyBot ? (
          <button
            type="button"
            role="tab"
            aria-selected={tab === "bots"}
            className={`mc-tab${tab === "bots" ? " mc-tab--active" : ""}`}
            onClick={() => {
              setTab("bots");
              setError("");
              setSuccess("");
            }}
          >
            Bot 默认与锁定
          </button>
        ) : null}
      </div>

      {error ? <div className="mc-error" role="alert">{error}</div> : null}
      {success ? <div className="mc-success" role="status">{success}</div> : null}

      {/* Tab 1: Platform Model Catalog */}
      {tab === "platform" ? (
        <>
          <div className="mc-toolbar">
            <div className="mc-notice">
              {isAdmin
                ? "您是超级管理员，可维护公司公共模型目录、安全输出上限（max_tokens）及默认模型。"
                : "以下为公司当前已启用的公共模型，可在未锁定的 Bot 对话中自由切换。"}
            </div>
            {isAdmin ? (
              <button type="button" className="mc-btn mc-btn--primary" onClick={openCreatePlatform}>
                ＋ 新增平台模型
              </button>
            ) : null}
          </div>

          {isAdmin && platformFormOpen ? (
            <div className="mc-card">
              <h2 className="mc-card-title">{platformForm.id ? "编辑平台模型" : "新增平台模型"}</h2>
              <div className="mc-form-grid">
                <div className="mc-field">
                  <label className="mc-label">展示名称 *</label>
                  <input
                    className="mc-input"
                    value={platformForm.displayName}
                    onChange={(e) => setPlatformForm((f) => ({ ...f, displayName: e.target.value }))}
                    placeholder="如：Qwen-Max（公司公共）"
                  />
                </div>
                <div className="mc-field">
                  <label className="mc-label">接入协议</label>
                  <select
                    className="mc-select"
                    value={platformForm.protocol}
                    onChange={(e) => setPlatformForm((f) => ({ ...f, protocol: e.target.value }))}
                  >
                    <option value="openai">OpenAI 兼容</option>
                    <option value="dashscope">DashScope</option>
                    <option value="anthropic">Anthropic</option>
                  </select>
                </div>
                <div className="mc-field">
                  <label className="mc-label">Model ID *</label>
                  <input
                    className="mc-input"
                    value={platformForm.modelId}
                    onChange={(e) => setPlatformForm((f) => ({ ...f, modelId: e.target.value }))}
                    placeholder="如：qwen-max / gpt-4o"
                  />
                </div>
                <div className="mc-field">
                  <label className="mc-label">单次最大输出上限（max_tokens）*</label>
                  <input
                    className="mc-input"
                    type="number"
                    min={1}
                    max={262144}
                    value={platformForm.maxTokensLimit}
                    onChange={(e) => setPlatformForm((f) => ({ ...f, maxTokensLimit: e.target.value }))}
                  />
                </div>
                <div className="mc-field mc-field--full">
                  <label className="mc-label">Base URL</label>
                  <input
                    className="mc-input"
                    value={platformForm.baseUrl}
                    onChange={(e) => setPlatformForm((f) => ({ ...f, baseUrl: e.target.value }))}
                    placeholder="https://dashscope.aliyuncs.com/compatible-mode/v1"
                  />
                </div>
                <div className="mc-field mc-field--full">
                  <label className="mc-label">API Key（密文存储，只写不回显）</label>
                  <input
                    className="mc-input"
                    type="password"
                    autoComplete="new-password"
                    value={platformForm.apiKey}
                    onChange={(e) => setPlatformForm((f) => ({ ...f, apiKey: e.target.value }))}
                    placeholder={platformForm.id ? "留空则保留当前已存储密钥" : "输入模型 API Key"}
                  />
                </div>
                <div className="mc-field mc-field--full">
                  <div className="mc-checkbox-row">
                    <label className="mc-checkbox-label">
                      <input
                        type="checkbox"
                        checked={platformForm.enabled}
                        onChange={(e) => setPlatformForm((f) => ({ ...f, enabled: e.target.checked }))}
                      />
                      启用此模型
                    </label>
                    <label className="mc-checkbox-label">
                      <input
                        type="checkbox"
                        checked={platformForm.isDefault}
                        onChange={(e) => setPlatformForm((f) => ({ ...f, isDefault: e.target.checked }))}
                      />
                      设为平台默认模型
                    </label>
                  </div>
                </div>
              </div>
              <div className="mc-form-actions">
                <button type="button" className="mc-btn" onClick={() => setPlatformFormOpen(false)}>
                  取消
                </button>
                <button
                  type="button"
                  className="mc-btn mc-btn--primary"
                  disabled={platformSaving}
                  onClick={() => void submitPlatformForm()}
                >
                  {platformSaving ? "保存中…" : "保存模型"}
                </button>
              </div>
            </div>
          ) : null}

          {platformLoading ? (
            <div className="mc-empty">正在加载平台模型目录…</div>
          ) : platformModels.length === 0 ? (
            <div className="mc-empty">暂无平台公共模型{isAdmin ? "，点击右上角「新增平台模型」开始配置" : ""}</div>
          ) : (
            <div className="mc-model-list">
              {platformModels.map((item) => (
                <div className="mc-model-item" key={item.id}>
                  <div className="mc-model-top">
                    <div className="mc-model-info">
                      <div className="mc-model-name-row">
                        <span className="mc-model-name">{item.displayName}</span>
                        {item.isDefault ? <span className="mc-badge mc-badge--default">默认模型</span> : null}
                        <span className={`mc-badge ${item.enabled ? "mc-badge--enabled" : "mc-badge--disabled"}`}>
                          {item.enabled ? "已启用" : "已停用"}
                        </span>
                      </div>
                      <div className="mc-model-meta">
                        <span>协议：{protocolLabel(item.protocol)}</span>
                        <span>Model ID：{item.modelId}</span>
                        <span>输出上限：{item.maxTokensLimit} tokens</span>
                        <span>密钥：{formatApiKeyStatus(item.apiKeyConfigured, item.apiKeyMask)}</span>
                      </div>
                      {item.baseUrl ? (
                        <div className="mc-model-meta">
                          <span>Base URL：{item.baseUrl}</span>
                        </div>
                      ) : null}
                    </div>
                    {isAdmin ? (
                      <div className="mc-model-actions">
                        <button type="button" className="mc-btn mc-btn--sm" onClick={() => openEditPlatform(item)}>
                          编辑
                        </button>
                        <button
                          type="button"
                          className="mc-btn mc-btn--sm"
                          onClick={() => void togglePlatformEnabled(item)}
                        >
                          {item.enabled ? "停用" : "启用"}
                        </button>
                        {!item.isDefault ? (
                          <button
                            type="button"
                            className="mc-btn mc-btn--sm"
                            onClick={() => void setPlatformDefault(item)}
                          >
                            设为默认
                          </button>
                        ) : null}
                        <button
                          type="button"
                          className="mc-btn mc-btn--sm mc-btn--danger-outline"
                          onClick={() => setConfirmDeletePlatformId(item.id)}
                        >
                          删除
                        </button>
                      </div>
                    ) : null}
                  </div>
                  {isAdmin && confirmDeletePlatformId === item.id ? (
                    <div className="mc-confirm-bar">
                      <span>确认删除平台模型「{item.displayName}」？删除后无法恢复。</span>
                      <div className="mc-confirm-actions">
                        <button
                          type="button"
                          className="mc-btn mc-btn--sm"
                          onClick={() => setConfirmDeletePlatformId("")}
                        >
                          取消
                        </button>
                        <button
                          type="button"
                          className="mc-btn mc-btn--sm mc-btn--danger"
                          onClick={() => void confirmDeletePlatform(item.id)}
                        >
                          确认删除
                        </button>
                      </div>
                    </div>
                  ) : null}
                </div>
              ))}
            </div>
          )}
        </>
      ) : null}

      {/* Tab 2: Personal Custom Models */}
      {tab === "personal" ? (
        <>
          <div className="mc-toolbar">
            <div className="mc-notice">
              个人自定义模型严格按账号隔离，仅本人可见与调用；API Key 经 AES-GCM 加密存储，只写不回显。
            </div>
            <button type="button" className="mc-btn mc-btn--primary" onClick={openCreatePersonal}>
              ＋ 新增个人模型
            </button>
          </div>

          {personalFormOpen ? (
            <div className="mc-card">
              <h2 className="mc-card-title">{personalForm.id ? "编辑个人自定义模型" : "新增个人自定义模型"}</h2>
              <div className="mc-form-grid">
                <div className="mc-field">
                  <label className="mc-label">展示名称 *</label>
                  <input
                    className="mc-input"
                    value={personalForm.displayName}
                    onChange={(e) => setPersonalForm((f) => ({ ...f, displayName: e.target.value }))}
                    placeholder="如：我的 DeepSeek-R1"
                  />
                </div>
                <div className="mc-field">
                  <label className="mc-label">接入协议</label>
                  <select
                    className="mc-select"
                    value={personalForm.protocol}
                    onChange={(e) => setPersonalForm((f) => ({ ...f, protocol: e.target.value }))}
                  >
                    <option value="openai">OpenAI 兼容</option>
                    <option value="dashscope">DashScope</option>
                    <option value="anthropic">Anthropic</option>
                  </select>
                </div>
                <div className="mc-field">
                  <label className="mc-label">Model ID *</label>
                  <input
                    className="mc-input"
                    value={personalForm.modelId}
                    onChange={(e) => setPersonalForm((f) => ({ ...f, modelId: e.target.value }))}
                    placeholder="如：deepseek-reasoner"
                  />
                </div>
                <div className="mc-field">
                  <label className="mc-label">Base URL *</label>
                  <input
                    className="mc-input"
                    value={personalForm.baseUrl}
                    onChange={(e) => setPersonalForm((f) => ({ ...f, baseUrl: e.target.value }))}
                    placeholder="https://api.deepseek.com/v1"
                  />
                </div>
                <div className="mc-field mc-field--full">
                  <label className="mc-label">个人 API Key（AES-GCM 加密落库，不回显明文）</label>
                  <input
                    className="mc-input"
                    type="password"
                    autoComplete="new-password"
                    value={personalForm.apiKey}
                    onChange={(e) => setPersonalForm((f) => ({ ...f, apiKey: e.target.value }))}
                    placeholder={personalForm.id ? "留空则保留当前已存储密钥" : "输入个人 API Key"}
                  />
                </div>
                <div className="mc-field mc-field--full">
                  <label className="mc-checkbox-label">
                    <input
                      type="checkbox"
                      checked={personalForm.enabled}
                      onChange={(e) => setPersonalForm((f) => ({ ...f, enabled: e.target.checked }))}
                    />
                    启用此模型（可在未锁定的 Bot 对话中选择）
                  </label>
                </div>
              </div>
              <div className="mc-form-actions">
                <button type="button" className="mc-btn" onClick={() => setPersonalFormOpen(false)}>
                  取消
                </button>
                <button
                  type="button"
                  className="mc-btn mc-btn--primary"
                  disabled={personalSaving}
                  onClick={() => void submitPersonalForm()}
                >
                  {personalSaving ? "保存中…" : "保存个人模型"}
                </button>
              </div>
            </div>
          ) : null}

          {personalLoading ? (
            <div className="mc-empty">正在加载个人自定义模型…</div>
          ) : personalModels.length === 0 ? (
            <div className="mc-empty">您还没有配置个人自定义模型，点击右上角「新增个人模型」添加</div>
          ) : (
            <div className="mc-model-list">
              {personalModels.map((item) => (
                <div className="mc-model-item" key={item.id}>
                  <div className="mc-model-top">
                    <div className="mc-model-info">
                      <div className="mc-model-name-row">
                        <span className="mc-model-name">{item.displayName}</span>
                        <span className={`mc-badge ${item.enabled ? "mc-badge--enabled" : "mc-badge--disabled"}`}>
                          {item.enabled ? "已启用" : "已停用"}
                        </span>
                      </div>
                      <div className="mc-model-meta">
                        <span>协议：{protocolLabel(item.protocol)}</span>
                        <span>Model ID：{item.modelId}</span>
                        <span>密钥：{formatApiKeyStatus(item.apiKeyConfigured, item.apiKeyMask)}</span>
                      </div>
                      <div className="mc-model-meta">
                        <span>Base URL：{item.baseUrl}</span>
                      </div>
                    </div>
                    <div className="mc-model-actions">
                      <button type="button" className="mc-btn mc-btn--sm" onClick={() => openEditPersonal(item)}>
                        编辑
                      </button>
                      <button
                        type="button"
                        className="mc-btn mc-btn--sm"
                        onClick={() => void togglePersonalEnabled(item)}
                      >
                        {item.enabled ? "停用" : "启用"}
                      </button>
                      <button
                        type="button"
                        className="mc-btn mc-btn--sm mc-btn--danger-outline"
                        onClick={() => setConfirmDeletePersonalId(item.id)}
                      >
                        删除
                      </button>
                    </div>
                  </div>
                  {confirmDeletePersonalId === item.id ? (
                    <div className="mc-confirm-bar">
                      <span>确认删除个人模型「{item.displayName}」？</span>
                      <div className="mc-confirm-actions">
                        <button
                          type="button"
                          className="mc-btn mc-btn--sm"
                          onClick={() => setConfirmDeletePersonalId("")}
                        >
                          取消
                        </button>
                        <button
                          type="button"
                          className="mc-btn mc-btn--sm mc-btn--danger"
                          onClick={() => void confirmDeletePersonal(item.id)}
                        >
                          确认删除
                        </button>
                      </div>
                    </div>
                  ) : null}
                </div>
              ))}
            </div>
          )}
        </>
      ) : null}

      {/* Tab 3: Bot Default Model & Lock */}
      {tab === "bots" && canManageAnyBot ? (
        bots.length === 0 ? (
          <div className="mc-empty">暂无可配置的 Bot</div>
        ) : (
          <div className="mc-bot-layout">
            <div className="mc-bot-list">
              {bots.map((bot) => (
                <button
                  key={bot.agent_id}
                  type="button"
                  className={`mc-bot-item${selectedBotId === bot.agent_id ? " mc-bot-item--active" : ""}`}
                  onClick={() => setSelectedBotId(bot.agent_id)}
                >
                  <span className="mc-bot-item-name">{bot.name || bot.agent_id}</span>
                  <span className="mc-bot-item-id">{bot.agent_id}</span>
                </button>
              ))}
            </div>

            <div className="mc-card">
              <div className="mc-title-row">
                <h2 className="mc-card-title">{selectedBot?.name || selectedBotId} · 默认模型与锁定</h2>
                {botLocked ? <span className="mc-badge mc-badge--locked">🔒 已锁定</span> : null}
              </div>

              {botLoading ? (
                <div className="mc-empty">正在加载 Bot 配置…</div>
              ) : (
                <>
                  {botConfigResp && !botConfigResp.canEdit ? (
                    <div className="mc-notice">
                      您当前对该 Bot 为只读视角（仅超级管理员或该 Bot 负责人可修改默认模型与锁定状态）。
                    </div>
                  ) : null}

                  <div className={`mc-lock-card${botLocked ? " mc-lock-card--active" : ""}`}>
                    <div className="mc-lock-text">
                      <span className="mc-lock-title">锁定此 Bot 的模型与参数</span>
                      <span className="mc-lock-desc">
                        开启后，普通员工在该 Bot 单聊中不可切换模型或覆盖参数，历史会话偏好也会在服务端被自动忽略，保护关键业务 Bot。
                      </span>
                    </div>
                    <label className="mc-checkbox-label">
                      <input
                        type="checkbox"
                        disabled={!botConfigResp?.canEdit}
                        checked={botLocked}
                        onChange={(e) => setBotLocked(e.target.checked)}
                      />
                      {botLocked ? "已开启锁定" : "未锁定"}
                    </label>
                  </div>

                  <div className="mc-field">
                    <label className="mc-label">默认平台模型</label>
                    <select
                      className="mc-select"
                      disabled={!botConfigResp?.canEdit}
                      value={botModelRefId}
                      onChange={(e) => setBotModelRefId(e.target.value)}
                    >
                      <option value="">
                        跟随平台默认模型
                        {botConfigResp?.platformDefault ? `（${botConfigResp.platformDefault.displayName}）` : ""}
                      </option>
                      {enabledPlatformModels.map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.displayName}（{m.modelId}）
                        </option>
                      ))}
                    </select>
                  </div>

                  <div className="mc-field">
                    <label className="mc-label">快捷风格档位</label>
                    <div className="mc-preset-row">
                      {PARAM_PRESETS.map((p) => (
                        <button
                          key={p.key}
                          type="button"
                          disabled={!botConfigResp?.canEdit}
                          className={`mc-preset-btn${activeBotPreset === p.key ? " mc-preset-btn--active" : ""}`}
                          onClick={() => applyBotPreset(p.key)}
                          title={p.description}
                        >
                          {p.label}（T={p.temperature}）
                        </button>
                      ))}
                    </div>
                  </div>

                  <div className="mc-form-grid">
                    <div className="mc-field">
                      <label className="mc-label">temperature（0 ~ 2）</label>
                      <input
                        className="mc-input"
                        type="number"
                        step="0.05"
                        min="0"
                        max="2"
                        disabled={!botConfigResp?.canEdit}
                        value={botTemp}
                        onChange={(e) => setBotTemp(e.target.value)}
                        placeholder="留空用模型默认"
                      />
                    </div>
                    <div className="mc-field">
                      <label className="mc-label">top_p（0 ~ 1）</label>
                      <input
                        className="mc-input"
                        type="number"
                        step="0.01"
                        min="0"
                        max="1"
                        disabled={!botConfigResp?.canEdit}
                        value={botTopP}
                        onChange={(e) => setBotTopP(e.target.value)}
                        placeholder="留空用模型默认"
                      />
                    </div>
                    <div className="mc-field">
                      <label className="mc-label">max_tokens（不超过平台安全上限）</label>
                      <input
                        className="mc-input"
                        type="number"
                        min="1"
                        max="262144"
                        disabled={!botConfigResp?.canEdit}
                        value={botMaxTokens}
                        onChange={(e) => setBotMaxTokens(e.target.value)}
                        placeholder="留空用模型默认"
                      />
                    </div>
                    <div className="mc-field">
                      <label className="mc-label">上下文保留轮数（留空不裁剪）</label>
                      <input
                        className="mc-input"
                        type="number"
                        min="1"
                        max="200"
                        disabled={!botConfigResp?.canEdit}
                        value={botHistoryRounds}
                        onChange={(e) => setBotHistoryRounds(e.target.value)}
                        placeholder="留空则保留完整上下文"
                      />
                    </div>
                    <div className="mc-field">
                      <label className="mc-label">深度思考开关</label>
                      <select
                        className="mc-select"
                        disabled={!botConfigResp?.canEdit}
                        value={botThinking}
                        onChange={(e) => setBotThinking(e.target.value as "default" | "on" | "off")}
                      >
                        <option value="default">跟随模型默认</option>
                        <option value="on">开启深度思考</option>
                        <option value="off">关闭深度思考</option>
                      </select>
                    </div>
                  </div>

                  {botConfigResp?.canEdit ? (
                    <div className="mc-form-actions">
                      <button
                        type="button"
                        className="mc-btn mc-btn--primary"
                        disabled={botSaving}
                        onClick={() => void saveBotConfig()}
                      >
                        {botSaving ? "保存中…" : "保存 Bot 配置"}
                      </button>
                    </div>
                  ) : null}
                </>
              )}
            </div>
          </div>
        )
      ) : null}
    </div>
  );
}
