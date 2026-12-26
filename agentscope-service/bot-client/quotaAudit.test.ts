import assert from "node:assert/strict";
import test from "node:test";
import {
  auditActionLabel,
  auditStatusMeta,
  clampProgressPercent,
  formatAuditSummary,
  formatQuotaPercent,
  formatQuotaTokens,
  progressTone,
  quotaActionLabel,
  quotaPeriodLabel,
  quotaScopeLabel,
  resolveQuotaAuditRole,
} from "./src/quotaAudit.ts";

test("auditActionLabel maps known and prefix actions to Chinese labels", () => {
  assert.equal(auditActionLabel("enterprise.roles.update"), "角色变更");
  assert.equal(auditActionLabel("model.platform.create"), "新增平台模型");
  assert.equal(auditActionLabel("quota.blocked"), "超额拦截");
  assert.equal(auditActionLabel("connector.template.update"), "修改连接器模板");
  assert.equal(auditActionLabel("channel.dingtalk.custom"), "钉钉通道变更");
  assert.equal(auditActionLabel("unknown.event"), "unknown.event");
});

test("quota label, status meta, percentage clamping and formatting helpers", () => {
  assert.equal(quotaScopeLabel("global"), "全局");
  assert.equal(quotaScopeLabel("department"), "部门");
  assert.equal(quotaScopeLabel("user"), "员工");
  assert.equal(quotaScopeLabel("agent"), "Bot");
  assert.equal(quotaPeriodLabel("daily"), "日度");
  assert.equal(quotaPeriodLabel("monthly"), "月度");
  assert.equal(quotaActionLabel("warn"), "预警放行");
  assert.equal(quotaActionLabel("block"), "超额拦截");

  assert.deepEqual(auditStatusMeta("success"), { label: "成功", tone: "success" });
  assert.deepEqual(auditStatusMeta("blocked"), { label: "已拦截", tone: "blocked" });
  assert.deepEqual(auditStatusMeta("denied"), { label: "越权拒绝", tone: "denied" });
  assert.deepEqual(auditStatusMeta("failed"), { label: "失败", tone: "failed" });

  assert.equal(clampProgressPercent(-5), 0);
  assert.equal(clampProgressPercent(83.46), 83.5);
  assert.equal(clampProgressPercent(145.2), 100);
  assert.equal(clampProgressPercent(Number.NaN), 0);

  assert.equal(progressTone({ exceeded: true, warnReached: true }), "danger");
  assert.equal(progressTone({ exceeded: false, warnReached: true }), "warn");
  assert.equal(progressTone({ exceeded: false, warnReached: false }), "ok");

  assert.equal(formatQuotaTokens(12345), "12,345");
  assert.equal(formatQuotaPercent(82.34), "82.3%");
  assert.equal(formatAuditSummary({ scopeType: "user", limitTokens: 5000 }), "scopeType=user · limitTokens=5000");
  assert.equal(formatAuditSummary({}), "-");
});

test("resolveQuotaAuditRole separates admin, bot_admin, and member", () => {
  assert.equal(resolveQuotaAuditRole({ enterprise_roles: ["admin"] }), "admin");
  assert.equal(resolveQuotaAuditRole({ enterprise_roles: ["bot_admin"] }), "bot_admin");
  assert.equal(resolveQuotaAuditRole({ enterprise_roles: ["reviewer"] }), "member");
  assert.equal(resolveQuotaAuditRole({ enterprise_roles: ["member"] }), "member");
  assert.equal(resolveQuotaAuditRole(null), "member");
});
