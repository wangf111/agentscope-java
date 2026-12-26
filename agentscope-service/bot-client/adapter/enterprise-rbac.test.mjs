import test from "node:test";
import assert from "node:assert/strict";
import os from "node:os";
import path from "node:path";
import { PlazaStore } from "./store.mjs";
import {
  canManageBots,
  canManageEnterpriseRoles,
  canReviewPortal,
  isLocalRegisterAllowed,
  matchesAdminBootstrap,
  normalizeEnterpriseRoles,
  requireEnterpriseRole,
  toLegacyPlazaRoles,
  updateStoreEnterpriseRoles,
} from "./enterprise-rbac.mjs";

test("normalizes enterprise roles and rejects unknown role with 400", () => {
  assert.deepEqual(normalizeEnterpriseRoles(["reviewer", "bot_admin"]), ["member", "bot_admin", "reviewer"]);
  assert.deepEqual(normalizeEnterpriseRoles([], { isPlatformAdmin: true }), ["member", "admin"]);
  assert.throws(
    () => normalizeEnterpriseRoles(["member", "invalid_role"]),
    (err) => err.status === 400,
  );
});

test("maps enterprise roles to backwards-compatible legacy plaza roles", () => {
  assert.deepEqual(toLegacyPlazaRoles(["member"]).sort(), ["user"]);
  assert.deepEqual(toLegacyPlazaRoles(["member", "bot_admin"]).sort(), ["publisher", "user"]);
  assert.deepEqual(toLegacyPlazaRoles(["member", "reviewer"]).sort(), ["reviewer", "user"]);
  assert.deepEqual(toLegacyPlazaRoles(["member", "admin"]).sort(), ["admin", "owner", "publisher", "reviewer", "user"]);
});

test("matches ENTERPRISE_ADMIN_EMPLOYEE_NOS bootstrap list case-insensitively", () => {
  assert.equal(matchesAdminBootstrap({ employeeNo: "BGI001", username: "zhang" }, "bgi001, BGI002"), true);
  assert.equal(matchesAdminBootstrap({ employeeNo: "BGI999", username: "li" }, "bgi001, BGI002"), false);
  assert.equal(matchesAdminBootstrap({ employeeNo: "BGI001" }, ""), false);
});

test("ALLOW_LOCAL_REGISTER defaults to true and disables cleanly on false/0", () => {
  assert.equal(isLocalRegisterAllowed(undefined), true);
  assert.equal(isLocalRegisterAllowed(""), true);
  assert.equal(isLocalRegisterAllowed("true"), true);
  assert.equal(isLocalRegisterAllowed("false"), false);
  assert.equal(isLocalRegisterAllowed("0"), false);
  assert.equal(isLocalRegisterAllowed("off"), false);
});

test("enforces 4-tier RBAC permissions and throws 403 on unauthorized role", () => {
  const member = { id: "u1", enterprise_roles: ["member"] };
  const botAdmin = { id: "u2", enterprise_roles: ["member", "bot_admin"] };
  const reviewer = { id: "u3", enterprise_roles: ["member", "reviewer"] };
  const admin = { id: "u4", enterprise_roles: ["member", "admin"] };

  assert.equal(canManageBots(member), false);
  assert.equal(canReviewPortal(member), false);
  assert.equal(canManageEnterpriseRoles(member), false);

  assert.equal(canManageBots(botAdmin), true);
  assert.equal(canReviewPortal(botAdmin), false);
  assert.equal(canManageEnterpriseRoles(botAdmin), false);

  assert.equal(canManageBots(reviewer), false);
  assert.equal(canReviewPortal(reviewer), true);
  assert.equal(canManageEnterpriseRoles(reviewer), false);

  assert.equal(canManageBots(admin), true);
  assert.equal(canReviewPortal(admin), true);
  assert.equal(canManageEnterpriseRoles(admin), true);

  assert.throws(() => requireEnterpriseRole(member, "bot_admin", "admin"), (err) => err.status === 403);
  assert.throws(() => requireEnterpriseRole(botAdmin, "reviewer", "admin"), (err) => err.status === 403);
  assert.throws(() => requireEnterpriseRole(reviewer, "admin"), (err) => err.status === 403);
  assert.doesNotThrow(() => requireEnterpriseRole(admin, "admin"));
});

test("store-mode last-admin guard returns 409 when revoking sole admin", () => {
  const tmpFile = path.join(os.tmpdir(), `plaza-rbac-test-${Date.now()}.json`);
  const store = new PlazaStore(tmpFile, { persistToDisk: false });
  store.upsertUser({ id: "u-admin", username: "admin", roles: ["user", "admin"] });
  store.setEnterpriseRoles("u-admin", ["member", "admin"]);
  store.upsertUser({ id: "u-bob", username: "bob", roles: ["user"] });
  store.setEnterpriseRoles("u-bob", ["member"]);

  // Revoking sole admin must throw 409
  assert.throws(
    () => updateStoreEnterpriseRoles(store, "u-admin", ["member", "bot_admin"], "u-admin"),
    (err) => err.status === 409 && /最后一名超级管理员/.test(err.message),
  );

  // Grant second admin, then revoking first succeeds
  const g2 = updateStoreEnterpriseRoles(store, "u-bob", ["member", "admin"], "u-admin");
  assert.deepEqual(g2.enterprise_roles, ["member", "admin"]);

  const r1 = updateStoreEnterpriseRoles(store, "u-admin", ["member", "reviewer"], "u-bob");
  assert.deepEqual(r1.enterprise_roles, ["member", "reviewer"]);
});
