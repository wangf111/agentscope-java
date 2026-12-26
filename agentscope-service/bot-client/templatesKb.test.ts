import test from "node:test";
import assert from "node:assert/strict";
import {
  allowedSharedKbCreateScopes,
  allowedTemplateCreateScopes,
  canEditTemplate,
  canManageSharedKb,
  evaluateTemplateSoftDegradation,
  formatFileSize,
  sanitizeBotConfigForTemplate,
  sanitizeParamsForTemplate,
  sharedKbScopeLabel,
  templateScopeLabel,
  validateKbFileClientSide,
  type BotTemplate,
  type SharedKnowledgeBase,
} from "./src/templatesKb.ts";

test("template RBAC helpers enforce 4-tier scope matrix", () => {
  assert.deepEqual(allowedTemplateCreateScopes("admin"), ["public", "department", "personal"]);
  assert.deepEqual(allowedTemplateCreateScopes("bot_admin"), ["department", "personal"]);
  assert.deepEqual(allowedTemplateCreateScopes("member"), ["personal"]);
  assert.deepEqual(allowedTemplateCreateScopes("viewer"), []);

  const pubTpl = { id: "t1", scopeType: "public", department: "", createdBy: "u-admin" } as BotTemplate;
  const deptTpl = { id: "t2", scopeType: "department", department: "生信部", createdBy: "u-ba" } as BotTemplate;
  const personalTpl = { id: "t3", scopeType: "personal", department: "", createdBy: "u-mem" } as BotTemplate;

  assert.equal(canEditTemplate(pubTpl, "u-admin", "admin", "生信部"), true);
  assert.equal(canEditTemplate(pubTpl, "u-ba", "bot_admin", "生信部"), false);
  assert.equal(canEditTemplate(deptTpl, "u-ba", "bot_admin", "生信部"), true);
  assert.equal(canEditTemplate(deptTpl, "u-ba2", "bot_admin", "财务部"), false);
  assert.equal(canEditTemplate(personalTpl, "u-mem", "member", "生信部"), true);
  assert.equal(canEditTemplate(personalTpl, "u-view", "viewer", "生信部"), false);
});

test("shared KB RBAC helpers enforce admin/bot_admin/member/viewer matrix", () => {
  assert.deepEqual(allowedSharedKbCreateScopes("admin"), ["public", "department"]);
  assert.deepEqual(allowedSharedKbCreateScopes("bot_admin"), ["department"]);
  assert.deepEqual(allowedSharedKbCreateScopes("member"), []);
  assert.deepEqual(allowedSharedKbCreateScopes("viewer"), []);

  const pubKb = { id: "k1", scopeType: "public", department: "" } as SharedKnowledgeBase;
  const deptKb = { id: "k2", scopeType: "department", department: "生信部" } as SharedKnowledgeBase;

  assert.equal(canManageSharedKb(pubKb, "admin", ""), true);
  assert.equal(canManageSharedKb(pubKb, "bot_admin", "生信部"), false);
  assert.equal(canManageSharedKb(deptKb, "bot_admin", "生信部"), true);
  assert.equal(canManageSharedKb(deptKb, "bot_admin", "财务部"), false);
  assert.equal(canManageSharedKb(deptKb, "member", "生信部"), false);
  assert.equal(canManageSharedKb(deptKb, "viewer", "生信部"), false);
});

test("evaluateTemplateSoftDegradation reports clear non-blocking warnings when model or connectors are missing/disabled", () => {
  const res = evaluateTemplateSoftDegradation(
    {
      recommendedModelId: "qwen3-deprecated",
      recommendedConnectorIds: ["conn_docs", "conn_legacy_erp"],
    },
    [{ id: "qwen3-max", enabled: true }, { id: "qwen3-deprecated", enabled: false }],
    [{ id: "conn_docs", enabled: true }, { id: "conn_legacy_erp", enabled: false }],
  );
  assert.equal(res.modelAvailable, false);
  assert.deepEqual(res.missingConnectorIds, ["conn_legacy_erp"]);
  assert.equal(res.warnings.length, 2);
  assert.ok(res.warnings[0].includes("软降级"));
  assert.ok(res.warnings[1].includes("conn_legacy_erp"));

  const okRes = evaluateTemplateSoftDegradation(
    { recommendedModelId: "qwen3-max", recommendedConnectorIds: ["conn_docs"] },
    [{ id: "qwen3-max", enabled: true }],
    [{ id: "conn_docs", enabled: true }],
  );
  assert.equal(okRes.modelAvailable, true);
  assert.deepEqual(okRes.warnings, []);
});

test("sanitizeBotConfigForTemplate strips secrets while preserving safe model params and config", () => {
  const cleanParams = sanitizeParamsForTemplate({
    temperature: 0.4,
    maxTokens: 4096,
    apiKey: "sk-1234567890abcdef",
    authorization: "Bearer secret-tok",
    note: "sk-abcdef1234567890",
  });
  assert.deepEqual(cleanParams, { temperature: 0.4, maxTokens: 4096 });

  const prefill = sanitizeBotConfigForTemplate({
    agent_id: "bot_1",
    name: "文献助手",
    system_prompt: "帮助速读生信文献",
    profile: { summary: "文献总结", rules: "先结论后细节", example_task: "每周一汇总 Nature 新论文" },
    model_config: { modelRefId: "qwen3-max", params: { temperature: 0.3, api_key: "secret" } },
    connectors: [{ templateId: "conn_pubmed" }, { templateId: "conn_pubmed" }],
  });
  assert.equal(prefill.name, "文献助手 模板");
  assert.equal(prefill.recommendedModelId, "qwen3-max");
  assert.deepEqual(prefill.recommendedModelParams, { temperature: 0.3 });
  assert.deepEqual(prefill.recommendedConnectorIds, ["conn_pubmed"]);
  assert.deepEqual(prefill.suggestedRoutines, ["每周一汇总 Nature 新论文"]);
});

test("validateKbFileClientSide & formatters enforce whitelist, 5MB limit, and path traversal check", () => {
  assert.equal(validateKbFileClientSide("sop.md", 1024).ok, true);
  assert.equal(validateKbFileClientSide("config.yml", 2048).ok, true);
  assert.equal(validateKbFileClientSide("bad.exe", 100).ok, false);
  assert.equal(validateKbFileClientSide("huge.txt", 6 * 1024 * 1024).ok, false);
  assert.equal(validateKbFileClientSide("../escape.md", 100).ok, false);
  assert.equal(templateScopeLabel("public"), "全企业公共");
  assert.equal(sharedKbScopeLabel("department"), "部门共享");
  assert.equal(formatFileSize(1536), "1.5 KB");
});
