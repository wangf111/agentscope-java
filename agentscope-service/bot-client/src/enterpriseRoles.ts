export type EnterpriseRole = "member" | "bot_admin" | "reviewer" | "admin";

export const ALL_ENTERPRISE_ROLES: EnterpriseRole[] = ["member", "bot_admin", "reviewer", "admin"];

export const ENTERPRISE_ROLE_LABELS: Record<EnterpriseRole, string> = {
  member: "普通员工",
  bot_admin: "Bot 管理员",
  reviewer: "审核员",
  admin: "超级管理员",
};

export interface EnterpriseUserLike {
  id?: string;
  user_id?: string;
  username?: string;
  display_name?: string;
  employee_no?: string;
  email?: string;
  department?: string;
  roles?: string[];
  enterprise_roles?: string[];
  is_platform_admin?: boolean;
}

export function getEnterpriseRoles(user?: EnterpriseUserLike | null): EnterpriseRole[] {
  if (!user) return ["member"];
  const raw = Array.isArray(user.enterprise_roles) && user.enterprise_roles.length > 0
    ? user.enterprise_roles
    : deriveFromLegacyRoles(user.roles || []);
  const set = new Set<EnterpriseRole>(["member"]);
  for (const r of raw) {
    if (r === "member" || r === "bot_admin" || r === "reviewer" || r === "admin") {
      set.add(r);
    }
  }
  if (user.is_platform_admin) {
    set.add("admin");
  }
  return ALL_ENTERPRISE_ROLES.filter((r) => set.has(r));
}

function deriveFromLegacyRoles(roles: string[]): EnterpriseRole[] {
  const out: EnterpriseRole[] = ["member"];
  if (roles.includes("publisher") || roles.includes("owner") || roles.includes("admin")) {
    out.push("bot_admin");
  }
  if (roles.includes("reviewer") || roles.includes("owner") || roles.includes("admin")) {
    out.push("reviewer");
  }
  if (roles.includes("admin") || roles.includes("owner")) {
    out.push("admin");
  }
  return out;
}

export function primaryEnterpriseRole(user?: EnterpriseUserLike | null): EnterpriseRole {
  const roles = getEnterpriseRoles(user);
  if (roles.includes("admin")) return "admin";
  if (roles.includes("reviewer")) return "reviewer";
  if (roles.includes("bot_admin")) return "bot_admin";
  return "member";
}

export function primaryRoleLabel(user?: EnterpriseUserLike | null): string {
  return ENTERPRISE_ROLE_LABELS[primaryEnterpriseRole(user)];
}

export function canManageBots(user?: EnterpriseUserLike | null): boolean {
  const roles = getEnterpriseRoles(user);
  return roles.includes("bot_admin") || roles.includes("admin");
}

export function canReviewPortal(user?: EnterpriseUserLike | null): boolean {
  const roles = getEnterpriseRoles(user);
  return roles.includes("reviewer") || roles.includes("admin");
}

export function canManageRoles(user?: EnterpriseUserLike | null): boolean {
  return getEnterpriseRoles(user).includes("admin");
}
