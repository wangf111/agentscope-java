import { useEffect, useMemo, useState } from "react";
import { api } from "./api";
import {
  ALL_ENTERPRISE_ROLES,
  ENTERPRISE_ROLE_LABELS,
  type EnterpriseRole,
} from "./enterpriseRoles";

export interface EnterpriseMemberRecord {
  user_id: string;
  username: string;
  display_name: string;
  employee_no: string;
  email: string;
  department: string;
  enterprise_roles: EnterpriseRole[];
  is_platform_admin?: boolean;
}

function sameRoles(a: string[], b: string[]): boolean {
  const sa = [...new Set(a)].sort();
  const sb = [...new Set(b)].sort();
  return sa.length === sb.length && sa.every((v, i) => v === sb[i]);
}

export function EnterpriseRolesView({
  currentUserId,
  onBack,
  onRolesUpdated,
}: {
  currentUserId: string;
  onBack: () => void;
  onRolesUpdated: () => Promise<void>;
}) {
  const [items, setItems] = useState<EnterpriseMemberRecord[]>([]);
  const [drafts, setDrafts] = useState<Record<string, EnterpriseRole[]>>({});
  const [loading, setLoading] = useState(true);
  const [savingId, setSavingId] = useState("");
  const [query, setQuery] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  async function load() {
    setLoading(true);
    setError("");
    try {
      const res = await api.listEnterpriseUsers();
      const list: EnterpriseMemberRecord[] = Array.isArray(res?.items) ? res.items : [];
      setItems(list);
      const nextDrafts: Record<string, EnterpriseRole[]> = {};
      for (const u of list) {
        nextDrafts[u.user_id] = Array.isArray(u.enterprise_roles) && u.enterprise_roles.length
          ? (u.enterprise_roles as EnterpriseRole[])
          : ["member"];
      }
      setDrafts(nextDrafts);
    } catch (e: any) {
      setError(e?.message || "加载成员与角色列表失败");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
  }, []);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter((u) =>
      [u.display_name, u.employee_no, u.username, u.department, u.email]
        .some((v) => String(v || "").toLowerCase().includes(q)),
    );
  }, [items, query]);

  function toggleRole(userId: string, role: EnterpriseRole) {
    if (role === "member") return;
    setError("");
    setNotice("");
    setDrafts((prev) => {
      const cur = new Set<EnterpriseRole>(prev[userId] || ["member"]);
      if (cur.has(role)) cur.delete(role);
      else cur.add(role);
      cur.add("member");
      return {
        ...prev,
        [userId]: ALL_ENTERPRISE_ROLES.filter((r) => cur.has(r)),
      };
    });
  }

  async function saveUser(u: EnterpriseMemberRecord) {
    const nextRoles = drafts[u.user_id] || ["member"];
    setSavingId(u.user_id);
    setError("");
    setNotice("");
    try {
      const updated = await api.updateEnterpriseUserRoles(u.user_id, nextRoles);
      const effective = (updated?.enterprise_roles || nextRoles) as EnterpriseRole[];
      setItems((prev) =>
        prev.map((row) =>
          row.user_id === u.user_id ? { ...row, enterprise_roles: effective } : row,
        ),
      );
      setDrafts((prev) => ({ ...prev, [u.user_id]: effective }));
      setNotice(`已更新 ${u.display_name || u.username} 的企业角色`);
      if (u.user_id === currentUserId) {
        await onRolesUpdated();
      }
    } catch (e: any) {
      setError(e?.message || "更新角色失败");
      // Restore draft to persisted roles on conflict/failure so UI reflects true state
      setDrafts((prev) => ({ ...prev, [u.user_id]: u.enterprise_roles }));
    } finally {
      setSavingId("");
    }
  }

  return (
    <section className="er-page" aria-label="成员与角色管理">
      <header className="er-header">
        <div>
          <h2 className="er-title">成员与角色管理</h2>
          <p className="er-subtitle">
            基于 BGI IAM 员工档案分配四档企业角色，修改后立即生效；系统禁止撤销最后一名超级管理员。
          </p>
        </div>
        <div className="er-header-actions">
          <button type="button" className="er-btn" onClick={() => void load()} disabled={loading}>
            刷新列表
          </button>
          <button type="button" className="er-btn" onClick={onBack}>
            返回广场
          </button>
        </div>
      </header>

      {error ? (
        <div className="er-banner er-banner--error" role="alert">
          <span>{error}</span>
          <button type="button" className="er-banner-close" onClick={() => setError("")} aria-label="关闭提示">
            ×
          </button>
        </div>
      ) : null}

      {notice ? (
        <div className="er-banner er-banner--success" role="status">
          <span>{notice}</span>
          <button type="button" className="er-banner-close" onClick={() => setNotice("")} aria-label="关闭提示">
            ×
          </button>
        </div>
      ) : null}

      <div className="er-toolbar">
        <input
          className="er-search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索姓名、工号、部门或邮箱..."
        />
        <div className="er-legend">
          <span className="role-badge role-badge--member">普通员工</span>
          <span className="role-badge role-badge--bot_admin">Bot 管理员</span>
          <span className="role-badge role-badge--reviewer">审核员</span>
          <span className="role-badge role-badge--admin">超级管理员</span>
        </div>
      </div>

      <div className="er-table-wrap">
        <div className="er-list">
          <div className="er-row er-row--head">
            <span>员工 / 工号</span>
            <span>部门与邮箱</span>
            <span>企业角色</span>
            <span>操作</span>
          </div>
          {loading ? (
            <div className="er-empty">正在加载企业成员列表…</div>
          ) : filtered.length === 0 ? (
            <div className="er-empty">暂无匹配的成员记录</div>
          ) : (
            filtered.map((u) => {
              const draft = drafts[u.user_id] || u.enterprise_roles || ["member"];
              const dirty = !sameRoles(draft, u.enterprise_roles || ["member"]);
              const isSaving = savingId === u.user_id;
              return (
                <div className="er-row" key={u.user_id} data-user-id={u.user_id}>
                  <div className="er-user-cell">
                    <span className="er-user-name">
                      {u.display_name || u.username}
                      {u.user_id === currentUserId ? "（当前）" : ""}
                    </span>
                    <span className="er-user-sub">
                      {u.employee_no ? `工号 ${u.employee_no}` : u.username}
                    </span>
                  </div>
                  <div className="er-user-cell">
                    <span className="er-user-sub">{u.department || "未填写部门"}</span>
                    <span className="er-user-sub">{u.email || "未填写邮箱"}</span>
                  </div>
                  <div className="er-role-checks">
                    {ALL_ENTERPRISE_ROLES.map((role) => {
                      const checked = draft.includes(role);
                      const locked = role === "member";
                      return (
                        <label
                          key={role}
                          className={`er-role-pill${checked ? " er-role-pill--active" : ""}${locked ? " er-role-pill--locked" : ""}`}
                        >
                          <input
                            type="checkbox"
                            checked={checked}
                            disabled={locked || isSaving}
                            onChange={() => toggleRole(u.user_id, role)}
                          />
                          <span>{ENTERPRISE_ROLE_LABELS[role]}</span>
                        </label>
                      );
                    })}
                  </div>
                  <div className="er-actions">
                    <button
                      type="button"
                      className={`er-btn${dirty ? " er-btn--primary" : ""}`}
                      disabled={!dirty || isSaving}
                      onClick={() => void saveUser(u)}
                    >
                      {isSaving ? "保存中…" : "保存"}
                    </button>
                  </div>
                </div>
              );
            })
          )}
        </div>
      </div>
    </section>
  );
}
