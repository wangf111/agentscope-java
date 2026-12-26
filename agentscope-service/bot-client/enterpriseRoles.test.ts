import test from "node:test";
import assert from "node:assert/strict";
import {
  canManageBots,
  canManageRoles,
  canReviewPortal,
  getEnterpriseRoles,
  primaryEnterpriseRole,
  primaryRoleLabel,
} from "./src/enterpriseRoles.ts";

test("computes primary role badge and permissions for all 4 tiers", () => {
  const member = { enterprise_roles: ["member"] };
  assert.equal(primaryEnterpriseRole(member), "member");
  assert.equal(primaryRoleLabel(member), "普通员工");
  assert.equal(canManageBots(member), false);
  assert.equal(canReviewPortal(member), false);
  assert.equal(canManageRoles(member), false);

  const botAdmin = { enterprise_roles: ["member", "bot_admin"] };
  assert.equal(primaryEnterpriseRole(botAdmin), "bot_admin");
  assert.equal(primaryRoleLabel(botAdmin), "Bot 管理员");
  assert.equal(canManageBots(botAdmin), true);
  assert.equal(canReviewPortal(botAdmin), false);
  assert.equal(canManageRoles(botAdmin), false);

  const reviewer = { enterprise_roles: ["member", "reviewer"] };
  assert.equal(primaryEnterpriseRole(reviewer), "reviewer");
  assert.equal(primaryRoleLabel(reviewer), "审核员");
  assert.equal(canManageBots(reviewer), false);
  assert.equal(canReviewPortal(reviewer), true);
  assert.equal(canManageRoles(reviewer), false);

  const admin = { enterprise_roles: ["member", "admin"] };
  assert.equal(primaryEnterpriseRole(admin), "admin");
  assert.equal(primaryRoleLabel(admin), "超级管理员");
  assert.equal(canManageBots(admin), true);
  assert.equal(canReviewPortal(admin), true);
  assert.equal(canManageRoles(admin), true);
});

test("derives enterprise roles gracefully from legacy roles when enterprise_roles is absent", () => {
  assert.deepEqual(getEnterpriseRoles({ roles: ["user"] }), ["member"]);
  assert.deepEqual(getEnterpriseRoles({ roles: ["user", "publisher"] }), ["member", "bot_admin"]);
  assert.deepEqual(getEnterpriseRoles({ roles: ["user", "reviewer"] }), ["member", "reviewer"]);
  assert.deepEqual(getEnterpriseRoles({ roles: ["user", "admin"] }), ["member", "bot_admin", "reviewer", "admin"]);
});
