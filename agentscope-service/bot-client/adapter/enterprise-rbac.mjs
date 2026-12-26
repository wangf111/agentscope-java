// Enterprise 4-tier RBAC helpers shared by server.mjs, bot-portal-routes.mjs, and unit tests.

export const ENTERPRISE_ROLES = ["member", "bot_admin", "reviewer", "admin"];
const VALID_ROLE_SET = new Set(ENTERPRISE_ROLES);

export function isValidEnterpriseRole(role) {
  return VALID_ROLE_SET.has(String(role || "").trim());
}

export function normalizeEnterpriseRoles(roles = [], { isPlatformAdmin = false } = {}) {
  const seen = new Set(["member"]);
  for (const raw of Array.isArray(roles) ? roles : []) {
    const r = String(raw || "").trim();
    if (!r) continue;
    if (!VALID_ROLE_SET.has(r)) {
      const err = new Error(`无效的企业角色：${r}`);
      err.status = 400;
      throw err;
    }
    seen.add(r);
  }
  if (isPlatformAdmin) {
    seen.add("admin");
  }
  return ENTERPRISE_ROLES.filter((r) => seen.has(r));
}

export function parseAdminEmployeeNos(envVal = process.env.ENTERPRISE_ADMIN_EMPLOYEE_NOS) {
  return new Set(
    String(envVal || "")
      .split(",")
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean),
  );
}

export function matchesAdminBootstrap(profile, envVal = process.env.ENTERPRISE_ADMIN_EMPLOYEE_NOS) {
  const set = parseAdminEmployeeNos(envVal);
  if (!set.size || !profile) return false;
  const candidates = [profile.employeeNo, profile.employee_no, profile.username, profile.externalSub, profile.external_sub]
    .map((v) => String(v || "").trim().toLowerCase())
    .filter(Boolean);
  return candidates.some((c) => set.has(c));
}

export function isLocalRegisterAllowed(envVal = process.env.ALLOW_LOCAL_REGISTER) {
  if (envVal === undefined || envVal === null || String(envVal).trim() === "") return true;
  const v = String(envVal).trim().toLowerCase();
  return !["false", "0", "no", "off"].includes(v);
}

export function toLegacyPlazaRoles(enterpriseRoles = [], javaRoles = []) {
  const ent = new Set(Array.isArray(enterpriseRoles) ? enterpriseRoles : []);
  const java = new Set(Array.isArray(javaRoles) ? javaRoles : []);
  const out = new Set(["user"]);
  if (java.has("admin") || ent.has("admin")) {
    out.add("admin");
    out.add("owner");
    out.add("publisher");
    out.add("reviewer");
  }
  if (ent.has("bot_admin")) {
    out.add("publisher");
  }
  if (ent.has("reviewer")) {
    out.add("reviewer");
  }
  return [...out];
}

export function userEnterpriseRoles(user) {
  if (Array.isArray(user?.enterprise_roles) && user.enterprise_roles.length) {
    return user.enterprise_roles;
  }
  const legacy = Array.isArray(user?.roles) ? user.roles : [];
  const derived = ["member"];
  if (legacy.includes("publisher") || legacy.includes("owner") || legacy.includes("admin")) {
    derived.push("bot_admin");
  }
  if (legacy.includes("reviewer") || legacy.includes("owner") || legacy.includes("admin")) {
    derived.push("reviewer");
  }
  if (legacy.includes("admin") || legacy.includes("owner")) {
    derived.push("admin");
  }
  return normalizeEnterpriseRoles(derived);
}

export function hasEnterpriseRole(user, ...allowed) {
  const roles = userEnterpriseRoles(user);
  return allowed.some((r) => roles.includes(r));
}

export function requireEnterpriseRole(user, ...allowed) {
  if (!hasEnterpriseRole(user, ...allowed)) {
    const err = new Error("没有权限执行此操作");
    err.status = 403;
    throw err;
  }
}

export function canManageBots(user) {
  return hasEnterpriseRole(user, "bot_admin", "admin");
}

export function canReviewPortal(user) {
  return hasEnterpriseRole(user, "reviewer", "admin");
}

export function canManageEnterpriseRoles(user) {
  return hasEnterpriseRole(user, "admin");
}

export function updateStoreEnterpriseRoles(store, userId, requestedRoles, grantedBy = "", platformAdminIds = new Set()) {
  const normalized = normalizeEnterpriseRoles(requestedRoles, { isPlatformAdmin: false });
  const wantsAdmin = normalized.includes("admin");

  const effectiveAdmins = new Set(platformAdminIds);
  const allUsers = Object.values(store.state.users || {});
  for (const u of allUsers) {
    if (Array.isArray(u?.roles) && u.roles.includes("admin")) {
      effectiveAdmins.add(u.id);
    }
  }
  for (const [uid, roles] of Object.entries(store.state.enterpriseRoles || {})) {
    if (Array.isArray(roles) && roles.includes("admin")) {
      effectiveAdmins.add(uid);
    }
  }

  if (!wantsAdmin && effectiveAdmins.has(userId) && effectiveAdmins.size <= 1) {
    const err = new Error("不能撤销系统中最后一名超级管理员角色");
    err.status = 409;
    throw err;
  }

  const isPlatformAdmin = platformAdminIds.has(userId);
  const finalRoles = normalizeEnterpriseRoles(normalized, { isPlatformAdmin });
  store.setEnterpriseRoles(userId, finalRoles, grantedBy);
  return {
    user_id: userId,
    enterprise_roles: finalRoles,
    is_platform_admin: isPlatformAdmin,
  };
}
