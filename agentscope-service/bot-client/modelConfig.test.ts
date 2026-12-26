import test from "node:test";
import assert from "node:assert/strict";
import {
  PARAM_PRESETS,
  applyParamPreset,
  detectParamPreset,
  formatApiKeyStatus,
  resolveEffectiveModelLabel,
  summarizeModelParams,
  validateBaseUrl,
  validateModelParams,
} from "./src/modelConfig.ts";

test("PARAM_PRESETS matches strict/balanced/creative specification", () => {
  assert.equal(PARAM_PRESETS.length, 3);
  const strict = applyParamPreset({ maxTokens: 4096 }, "strict");
  assert.deepEqual(strict, { maxTokens: 4096, temperature: 0.2, topP: 0.85 });
  assert.equal(detectParamPreset(strict), "strict");

  const balanced = applyParamPreset({}, "balanced");
  assert.deepEqual(balanced, { temperature: 0.7, topP: 0.95 });
  assert.equal(detectParamPreset(balanced), "balanced");

  const creative = applyParamPreset({}, "creative");
  assert.deepEqual(creative, { temperature: 1.0, topP: 0.98 });
  assert.equal(detectParamPreset(creative), "creative");

  assert.equal(detectParamPreset({ temperature: 0.5, topP: 0.9 }), "custom");
});

test("validateModelParams enforces numeric boundaries", () => {
  assert.equal(validateModelParams({ temperature: 0.7, topP: 0.95, maxTokens: 4096, historyRounds: 10 }), null);
  assert.notEqual(validateModelParams({ temperature: 2.5 }), null);
  assert.notEqual(validateModelParams({ topP: 1.2 }), null);
  assert.notEqual(validateModelParams({ maxTokens: 0 }), null);
  assert.notEqual(validateModelParams({ historyRounds: 201 }), null);
});

test("validateBaseUrl accepts http/https and rejects non-http protocols", () => {
  assert.equal(validateBaseUrl(""), null);
  assert.equal(validateBaseUrl("https://api.openai.com/v1"), null);
  assert.equal(validateBaseUrl("http://10.20.30.40:8000/v1"), null);
  assert.notEqual(validateBaseUrl("ftp://example.com"), null);
  assert.notEqual(validateBaseUrl("not-a-url"), null);
});

test("formatApiKeyStatus never exposes plaintext and formats mask cleanly", () => {
  assert.equal(formatApiKeyStatus(false, ""), "未配置");
  assert.equal(formatApiKeyStatus(true, "sk-****89ab"), "已配置（sk-****89ab）");
  assert.equal(formatApiKeyStatus(true, ""), "已配置");
});

test("resolveEffectiveModelLabel respects locked bot precedence over stale personal pref", () => {
  const baseData = {
    pref: {
      userId: "u1",
      sessionId: "s1",
      agentId: "bot1",
      modelSource: "user" as const,
      modelRefId: "um1",
      params: { temperature: 1.0, topP: 0.98 },
      updatedAt: "",
    },
    botConfig: {
      agentId: "bot1",
      modelSource: "platform" as const,
      modelRefId: "pm1",
      params: { temperature: 0.2, topP: 0.85 },
      locked: false,
      updatedBy: "admin",
      updatedAt: "",
    },
    locked: false,
    canOverride: true,
    platformModels: [
      {
        id: "pm1",
        displayName: "Qwen-Max",
        protocol: "openai",
        modelId: "qwen-max",
        baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1",
        apiKeyConfigured: true,
        apiKeyMask: "sk-****1234",
        enabled: true,
        isDefault: true,
        maxTokensLimit: 8192,
        createdBy: "admin",
        updatedBy: "admin",
        createdAt: "",
        updatedAt: "",
      },
    ],
    personalModels: [
      {
        id: "um1",
        userId: "u1",
        displayName: "DeepSeek-R1",
        protocol: "openai",
        modelId: "deepseek-reasoner",
        baseUrl: "https://api.deepseek.com/v1",
        apiKeyConfigured: true,
        apiKeyMask: "sk-****9999",
        enabled: true,
        createdAt: "",
        updatedAt: "",
      },
    ],
    platformDefault: null,
  };

  assert.equal(resolveEffectiveModelLabel(baseData), "DeepSeek-R1（个人）");
  assert.equal(resolveEffectiveModelLabel({ ...baseData, locked: true }), "Qwen-Max");
  assert.match(summarizeModelParams({ temperature: 0.2, topP: 0.85, historyRounds: 8, enableThinking: true }), /严谨.*保留 8 轮.*深度思考开/);
});
