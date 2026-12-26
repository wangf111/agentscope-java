import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api } from "./api";
import {
  PARAM_PRESETS,
  applyParamPreset,
  detectParamPreset,
  resolveEffectiveModelLabel,
  summarizeModelParams,
  validateModelParams,
  type ConversationModelPrefResponse,
  type ModelParams,
} from "./modelConfig";
import "./model-config.css";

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

export function ChatModelSwitcher({
  agentId,
  sessionId,
}: {
  agentId: string;
  sessionId: string;
}) {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const [open, setOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [data, setData] = useState<ConversationModelPrefResponse | null>(null);
  const [saving, setSaving] = useState(false);
  const [feedback, setFeedback] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  // Editable draft state
  const [modelValue, setModelValue] = useState(""); // "" | "platform:<id>" | "user:<id>"
  const [temp, setTemp] = useState("");
  const [topP, setTopP] = useState("");
  const [maxTokens, setMaxTokens] = useState("");
  const [historyRounds, setHistoryRounds] = useState("");
  const [thinking, setThinking] = useState<"default" | "on" | "off">("default");

  const syncDraftFromResponse = useCallback((resp: ConversationModelPrefResponse) => {
    const pref = resp.pref;
    if (pref && pref.modelSource && pref.modelRefId) {
      setModelValue(`${pref.modelSource}:${pref.modelRefId}`);
    } else {
      setModelValue("");
    }
    const p = pref?.params || {};
    setTemp(typeof p.temperature === "number" ? String(p.temperature) : "");
    setTopP(typeof p.topP === "number" ? String(p.topP) : "");
    setMaxTokens(typeof p.maxTokens === "number" ? String(p.maxTokens) : "");
    setHistoryRounds(typeof p.historyRounds === "number" ? String(p.historyRounds) : "");
    setThinking(p.enableThinking === true ? "on" : p.enableThinking === false ? "off" : "default");
  }, []);

  const load = useCallback(async () => {
    if (!agentId || !sessionId) return;
    try {
      const resp: ConversationModelPrefResponse = await api.getConversationModelPref(sessionId, agentId);
      setData(resp);
      syncDraftFromResponse(resp);
    } catch {
      // Keep switcher resilient in non-PG or transient offline states
    }
  }, [agentId, sessionId, syncDraftFromResponse]);

  useEffect(() => {
    setOpen(false);
    setFeedback(null);
    void load();
  }, [load]);

  useEffect(() => {
    if (!open) return;
    const onDown = (event: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const draftParams: ModelParams = useMemo(() => {
    const p: ModelParams = {};
    const t = parseOptionalNumber(temp);
    const tp = parseOptionalNumber(topP);
    const mt = parseOptionalInt(maxTokens);
    const hr = parseOptionalInt(historyRounds);
    if (t !== undefined) p.temperature = t;
    if (tp !== undefined) p.topP = tp;
    if (mt !== undefined) p.maxTokens = mt;
    if (hr !== undefined) p.historyRounds = hr;
    if (thinking === "on") p.enableThinking = true;
    if (thinking === "off") p.enableThinking = false;
    return p;
  }, [temp, topP, maxTokens, historyRounds, thinking]);

  const activePreset = detectParamPreset(draftParams);

  function handlePreset(key: "strict" | "balanced" | "creative") {
    const next = applyParamPreset(draftParams, key);
    setTemp(next.temperature !== undefined ? String(next.temperature) : "");
    setTopP(next.topP !== undefined ? String(next.topP) : "");
  }

  async function handleSave() {
    if (!sessionId || !agentId) return;
    setFeedback(null);
    const err = validateModelParams(draftParams);
    if (err) {
      setFeedback({ kind: "err", text: err });
      return;
    }
    let modelSource = "";
    let modelRefId = "";
    if (modelValue.startsWith("platform:")) {
      modelSource = "platform";
      modelRefId = modelValue.slice("platform:".length);
    } else if (modelValue.startsWith("user:")) {
      modelSource = "user";
      modelRefId = modelValue.slice("user:".length);
    }
    setSaving(true);
    try {
      await api.putConversationModelPref(sessionId, {
        agentId,
        modelSource,
        modelRefId,
        params: draftParams,
      });
      await load();
      setFeedback({ kind: "ok", text: "已保存，下一轮对话立即生效" });
    } catch (e) {
      setFeedback({ kind: "err", text: e instanceof Error ? e.message : "保存失败" });
    } finally {
      setSaving(false);
    }
  }

  async function handleReset() {
    if (!sessionId) return;
    setFeedback(null);
    setSaving(true);
    try {
      await api.deleteConversationModelPref(sessionId);
      await load();
      setFeedback({ kind: "ok", text: "已恢复为 Bot 默认模型与参数" });
    } catch (e) {
      setFeedback({ kind: "err", text: e instanceof Error ? e.message : "恢复默认失败" });
    } finally {
      setSaving(false);
    }
  }

  if (!sessionId) return null;

  const isLocked = Boolean(data?.locked);
  const canOverride = data ? Boolean(data.canOverride) : true;
  const effectiveLabel = resolveEffectiveModelLabel(data);

  return (
    <div className="mc-switcher-wrap" ref={wrapRef}>
      <button
        type="button"
        className={`mc-switcher-chip${isLocked ? " mc-switcher-chip--locked" : ""}`}
        onClick={() => {
          setFeedback(null);
          setOpen((v) => !v);
        }}
        title={isLocked ? "该 Bot 已锁定模型与参数" : "切换本对话模型与参数"}
        aria-expanded={open}
      >
        <span>{isLocked ? "🔒" : "⚙"}</span>
        <span className="mc-switcher-chip-label">{effectiveLabel}</span>
      </button>

      {open ? (
        <div className="mc-switcher-popover" role="dialog" aria-label="对话模型与参数设置">
          <div className="mc-switcher-head">
            <span className="mc-switcher-title">当前对话模型与参数</span>
            <button type="button" className="mc-switcher-close" onClick={() => setOpen(false)} aria-label="关闭">
              ×
            </button>
          </div>

          {isLocked && !canOverride ? (
            <>
              <div className="mc-switcher-lock-banner">
                🔒 该 Bot 已由管理员锁定模型与参数，普通员工不可切换模型或修改参数。
              </div>
              <div className="mc-switcher-summary">
                <strong>锁定模型：{effectiveLabel}</strong>
                <span>锁定参数：{summarizeModelParams(data?.botConfig?.params)}</span>
              </div>
            </>
          ) : (
            <>
              {isLocked && canOverride ? (
                <div className="mc-switcher-lock-banner">
                  此 Bot 已对普通员工锁定（您作为超级管理员可临时覆盖）。
                </div>
              ) : null}

              <div className="mc-switcher-section">
                <label className="mc-label">选择模型</label>
                <select
                  className="mc-select"
                  value={modelValue}
                  onChange={(e) => setModelValue(e.target.value)}
                >
                  <option value="">跟随 Bot 默认</option>
                  {(data?.platformModels || []).length > 0 ? (
                    <optgroup label="平台模型">
                      {(data?.platformModels || []).map((m) => (
                        <option key={m.id} value={`platform:${m.id}`}>
                          {m.displayName}（{m.modelId}）
                        </option>
                      ))}
                    </optgroup>
                  ) : null}
                  {(data?.personalModels || []).length > 0 ? (
                    <optgroup label="我的自定义模型">
                      {(data?.personalModels || []).map((m) => (
                        <option key={m.id} value={`user:${m.id}`}>
                          {m.displayName}（{m.modelId}）
                        </option>
                      ))}
                    </optgroup>
                  ) : null}
                </select>
              </div>

              <div className="mc-switcher-section">
                <label className="mc-label">输出风格档位</label>
                <div className="mc-preset-row">
                  {PARAM_PRESETS.map((p) => (
                    <button
                      key={p.key}
                      type="button"
                      className={`mc-preset-btn${activePreset === p.key ? " mc-preset-btn--active" : ""}`}
                      onClick={() => handlePreset(p.key)}
                      title={p.description}
                    >
                      {p.label}
                    </button>
                  ))}
                </div>
              </div>

              <button
                type="button"
                className="mc-advanced-toggle"
                onClick={() => setAdvancedOpen((v) => !v)}
              >
                {advancedOpen ? "收起高级参数 ▴" : "展开高级参数 ▾"}
              </button>

              {advancedOpen ? (
                <div className="mc-advanced-grid">
                  <div className="mc-field">
                    <label className="mc-label">temperature</label>
                    <input
                      className="mc-input"
                      type="number"
                      step="0.05"
                      min="0"
                      max="2"
                      value={temp}
                      onChange={(e) => setTemp(e.target.value)}
                      placeholder="默认"
                    />
                  </div>
                  <div className="mc-field">
                    <label className="mc-label">top_p</label>
                    <input
                      className="mc-input"
                      type="number"
                      step="0.01"
                      min="0"
                      max="1"
                      value={topP}
                      onChange={(e) => setTopP(e.target.value)}
                      placeholder="默认"
                    />
                  </div>
                  <div className="mc-field">
                    <label className="mc-label">max_tokens</label>
                    <input
                      className="mc-input"
                      type="number"
                      min="1"
                      max="262144"
                      value={maxTokens}
                      onChange={(e) => setMaxTokens(e.target.value)}
                      placeholder="默认"
                    />
                  </div>
                  <div className="mc-field">
                    <label className="mc-label">保留轮数</label>
                    <input
                      className="mc-input"
                      type="number"
                      min="1"
                      max="200"
                      value={historyRounds}
                      onChange={(e) => setHistoryRounds(e.target.value)}
                      placeholder="留空不裁剪"
                    />
                  </div>
                  <div className="mc-field mc-field--full">
                    <label className="mc-label">深度思考</label>
                    <select
                      className="mc-select"
                      value={thinking}
                      onChange={(e) => setThinking(e.target.value as "default" | "on" | "off")}
                    >
                      <option value="default">跟随模型默认</option>
                      <option value="on">开启</option>
                      <option value="off">关闭</option>
                    </select>
                  </div>
                </div>
              ) : null}

              {feedback ? (
                <div className={feedback.kind === "err" ? "mc-error" : "mc-success"}>{feedback.text}</div>
              ) : null}

              <div className="mc-switcher-footer">
                <button
                  type="button"
                  className="mc-btn mc-btn--sm"
                  disabled={saving}
                  onClick={() => void handleReset()}
                >
                  恢复 Bot 默认
                </button>
                <button
                  type="button"
                  className="mc-btn mc-btn--sm mc-btn--primary"
                  disabled={saving}
                  onClick={() => void handleSave()}
                >
                  {saving ? "保存中…" : "保存并生效"}
                </button>
              </div>
            </>
          )}
        </div>
      ) : null}
    </div>
  );
}
