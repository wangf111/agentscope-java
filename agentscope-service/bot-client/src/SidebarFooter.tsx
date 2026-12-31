import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { api } from "./api";
import { AccountSettingsModal } from "./AccountSettingsModal";
import { canManageRoles, type EnterpriseUserLike } from "./enterpriseRoles";

export type SidebarAppId =
  | "plaza"
  | "connectors"
  | "channel-center"
  | "user-memory"
  | "shared-kb"
  | "model-config"
  | "usage"
  | "tool-approval"
  | "quota-audit"
  | "admin-roles"
  | "desktop-releases";

export type SidebarAppActions = Partial<Record<SidebarAppId, () => void>>;

export type SidebarApp = {
  id: SidebarAppId;
  label: string;
  group: "common" | "admin";
  onClick: () => void;
};

const MODULES: Array<{ id: SidebarAppId; label: string; group: SidebarApp["group"] }> = [
  { id: "plaza", label: "Bot 广场", group: "common" },
  { id: "connectors", label: "连接器中心", group: "common" },
  { id: "channel-center", label: "通道中心", group: "common" },
  { id: "user-memory", label: "我的记忆", group: "common" },
  { id: "shared-kb", label: "共享资料库", group: "common" },
  // Model configuration and usage include each user's own models and usage.
  { id: "model-config", label: "模型配置", group: "common" },
  { id: "usage", label: "用量统计", group: "common" },
  { id: "tool-approval", label: "权限与审批", group: "common" },
  { id: "quota-audit", label: "配额与审计", group: "admin" },
  { id: "desktop-releases", label: "客户端发版", group: "admin" },
  { id: "admin-roles", label: "成员与角色管理", group: "admin" },
];

export function visibleSidebarApps(user: EnterpriseUserLike | null | undefined, actions: SidebarAppActions): SidebarApp[] {
  const admin = canManageRoles(user);
  return MODULES.flatMap((module) => {
    const onClick = actions[module.id];
    if (!onClick || (module.group === "admin" && !admin)) return [];
    return [{ ...module, onClick }];
  });
}

function LineIcon({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <svg
      className={className || "side-apps-icon"}
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      {children}
    </svg>
  );
}

function ModuleIcon({ id }: { id: SidebarAppId }) {
  switch (id) {
    case "plaza":
      return <LineIcon><rect x="4" y="7" width="16" height="12" rx="3" /><path d="M12 3v4M9 12h.01M15 12h.01M9 16h6" /></LineIcon>;
    case "connectors":
      return <LineIcon><path d="M9 3v5M15 3v5M6 8h12v3a6 6 0 0 1-12 0V8ZM12 17v4" /></LineIcon>;
    case "channel-center":
      return <LineIcon><path d="M20 11.5a7.5 7.5 0 0 1-7.5 7.5H8l-4 2v-5.5A7.5 7.5 0 1 1 20 11.5Z" /></LineIcon>;
    case "user-memory":
      return <LineIcon><path d="M9 4a3 3 0 0 0-3 3 3 3 0 0 0-2 5 3 3 0 0 0 2 5 3 3 0 0 0 6 1V6a2.5 2.5 0 0 0-3-2ZM15 4a3 3 0 0 1 3 3 3 3 0 0 1 2 5 3 3 0 0 1-2 5 3 3 0 0 1-6 1" /></LineIcon>;
    case "shared-kb":
      return <LineIcon><path d="M4 5.5A2.5 2.5 0 0 1 6.5 3H20v15H6.5A2.5 2.5 0 0 0 4 20.5v-15ZM4 20.5A2.5 2.5 0 0 0 6.5 23H20v-5M8 7h8M8 11h6" /></LineIcon>;
    case "model-config":
      return <LineIcon><path d="M4 7h10M18 7h2M4 17h2M10 17h10" /><circle cx="16" cy="7" r="2" /><circle cx="8" cy="17" r="2" /></LineIcon>;
    case "usage":
      return <LineIcon><path d="M4 20h16M7 16v-4M12 16V6M17 16V9" /></LineIcon>;
    case "tool-approval":
      return <LineIcon><path d="M12 3 20 6v5c0 5-3.4 8.3-8 10-4.6-1.7-8-5-8-10V6l8-3Z" /><path d="M9 12h6M12 9v6" /></LineIcon>;
    case "quota-audit":
      return <LineIcon><path d="M12 3 20 6v5c0 5-3.4 8.3-8 10-4.6-1.7-8-5-8-10V6l8-3Z" /><path d="m9 12 2 2 4-4" /></LineIcon>;
    case "admin-roles":
      return <LineIcon><circle cx="9" cy="8" r="3" /><path d="M3.5 19a5.5 5.5 0 0 1 11 0M16 5.5a3 3 0 0 1 0 5.5M17.5 13.5A5 5 0 0 1 21 19" /></LineIcon>;
    case "desktop-releases":
      return <LineIcon><rect x="3" y="4" width="18" height="13" rx="2" /><path d="M8 21h8M12 17v4M12 7v6M9.5 10.5 12 13l2.5-2.5" /></LineIcon>;
  }
}

export function subscribeSidebarMenuDismissal(
  doc: Document,
  panel: Pick<Node, "contains"> | null,
  trigger: (Pick<Node, "contains"> & Pick<HTMLElement, "focus">) | null,
  dismiss: () => void,
): () => void {
  const closeAndRestore = () => {
    dismiss();
    trigger?.focus();
  };
  // Use click so the pointer's default focus change happens before focus returns to the trigger.
  const onOutside = (event: Event) => {
    const target = event.target as Node | null;
    if (!target || panel?.contains(target) || trigger?.contains(target)) return;
    closeAndRestore();
  };
  const onKey = (event: globalThis.KeyboardEvent) => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    event.stopPropagation();
    closeAndRestore();
  };
  doc.addEventListener("click", onOutside);
  doc.addEventListener("keydown", onKey, { capture: true });
  return () => {
    doc.removeEventListener("click", onOutside);
    doc.removeEventListener("keydown", onKey, { capture: true });
  };
}

type MenuKind = "apps" | "user" | null;

export function SidebarFooter({
  user,
  currentView,
  actions,
  avatar,
  role,
  roleLabel,
  onShowHidden,
  onLogout,
  onDesktopSettings,
  initialOpen = null,
}: {
  user?: (EnterpriseUserLike & { display_name?: string; username?: string; employee_no?: string }) | null;
  currentView: string;
  actions: SidebarAppActions;
  avatar: ReactNode;
  role: string;
  roleLabel: string;
  onShowHidden: () => Promise<void>;
  onLogout: () => void;
  onDesktopSettings?: () => void;
  initialOpen?: MenuKind;
}) {
  const [open, setOpen] = useState<MenuKind>(initialOpen);
  const [moreOpen, setMoreOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [usageLabel, setUsageLabel] = useState("查看");
  const [aboutOpen, setAboutOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const appsButtonRef = useRef<HTMLButtonElement>(null);
  const userButtonRef = useRef<HTMLButtonElement>(null);
  const appsPanelRef = useRef<HTMLDivElement>(null);
  const userPanelRef = useRef<HTMLDivElement>(null);
  const appsId = useId();
  const userId = useId();
  const apps = visibleSidebarApps(user, actions);
  const common = apps.filter((app) => app.group === "common");
  const admin = apps.filter((app) => app.group === "admin");
  const currentApp = apps.some((app) => app.id === currentView);
  const displayName = user?.display_name || user?.username || "我";

  function close(kind: MenuKind = open, restoreFocus = true) {
    setOpen(null);
    if (restoreFocus) {
      (kind === "apps" ? appsButtonRef : userButtonRef).current?.focus();
    }
  }

  useEffect(() => {
    if (open !== "user") {
      setMoreOpen(false);
      setAboutOpen(false);
      return;
    }
    api
      .getQuotaStatus()
      .then((data) => {
        const rule = data?.myStatus?.matchedRules?.[0];
        if (rule?.limitTokens) {
          const pct = Math.min(100, Math.round((Number(rule.usedTokens || 0) / Number(rule.limitTokens)) * 100));
          setUsageLabel(`${pct}% 已用`);
          return;
        }
        setUsageLabel("查看");
      })
      .catch(() => setUsageLabel("查看"));
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const panel = open === "apps" ? appsPanelRef.current : userPanelRef.current;
    const trigger = open === "apps" ? appsButtonRef.current : userButtonRef.current;
    const initial =
      panel?.querySelector<HTMLButtonElement>('button[aria-current="page"]') ||
      panel?.querySelector<HTMLButtonElement>("button:not(:disabled)");
    initial?.focus();

    return subscribeSidebarMenuDismissal(document, panel, trigger, () => setOpen(null));
  }, [open]);

  function navigateMenu(event: KeyboardEvent<HTMLDivElement>) {
    const items = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>("button:not(:disabled)"));
    if (!items.length) return;
    const index = items.indexOf(document.activeElement as HTMLButtonElement);
    let next = -1;
    switch (event.key) {
      case "ArrowDown":
      case "ArrowRight":
        next = (index + 1) % items.length;
        break;
      case "ArrowUp":
      case "ArrowLeft":
        next = index <= 0 ? items.length - 1 : index - 1;
        break;
      case "Home":
        next = 0;
        break;
      case "End":
        next = items.length - 1;
        break;
      case "Tab":
        next = event.shiftKey
          ? (index <= 0 ? items.length - 1 : index - 1)
          : (index + 1) % items.length;
        break;
      default:
        return;
    }
    event.preventDefault();
    items[next]?.focus();
  }

  function renderApps(items: SidebarApp[]) {
    return (
      <div className="side-apps-grid">
        {items.map((app) => {
          const active = currentView === app.id;
          return (
            <button
              key={app.id}
              type="button"
              role="menuitem"
              className={"side-apps-item" + (active ? " active" : "") + (app.id === "admin-roles" ? " side-apps-item--wide" : "")}
              aria-current={active ? "page" : undefined}
              onClick={() => {
                close("apps");
                app.onClick();
              }}
            >
              <ModuleIcon id={app.id} />
              <span>{app.label}</span>
            </button>
          );
        })}
      </div>
    );
  }

  return (
    <div className="side-bottom" ref={rootRef}>
      {onDesktopSettings ? (
        <button type="button" className="desktop-entry-btn" onClick={onDesktopSettings}>
          <span className="desktop-entry-dot" />
          <span className="desktop-entry-label">桌面设置与更新</span>
          <span className="desktop-entry-tag">桌面端</span>
        </button>
      ) : null}

      {open === "apps" ? (
        <div
          id={appsId}
          ref={appsPanelRef}
          className="side-apps-panel"
          role="menu"
          aria-label="应用"
          onKeyDown={navigateMenu}
        >
          <div className="side-apps-heading" aria-hidden="true">应用</div>
          <div role="group" aria-label="应用模块">{renderApps(common)}</div>
          {admin.length ? (
            <div role="group" aria-label="管理后台" className="side-apps-admin">
              <div className="side-apps-heading" aria-hidden="true">管理后台</div>
              {renderApps(admin)}
            </div>
          ) : null}
        </div>
      ) : null}

      {open === "user" ? (
        <div
          id={userId}
          ref={userPanelRef}
          className="side-account-panel grok-account-panel"
          role="menu"
          aria-label="账号与个人设置"
          onKeyDown={navigateMenu}
        >
          <div className="side-account-info">
            <div className="side-account-name">{displayName}</div>
          </div>
          <button
            type="button"
            role="menuitem"
            className="side-account-item grok-account-row"
            onClick={() => {
              close("user");
              actions.usage?.();
            }}
          >
            <span>用量</span>
            <span className="grok-account-meta">{usageLabel}</span>
          </button>
          <button
            type="button"
            role="menuitem"
            className="side-account-item grok-account-row"
            onClick={() => {
              close("user", false);
              setSettingsOpen(true);
            }}
          >
            设置
          </button>
          <div className="grok-account-more">
            <button
              type="button"
              role="menuitem"
              className={"side-account-item grok-account-row" + (moreOpen ? " active" : "")}
              aria-expanded={moreOpen}
              onClick={() => setMoreOpen((value) => !value)}
            >
              <span>更多</span>
              <span aria-hidden="true">›</span>
            </button>
            {moreOpen ? (
              <div className="grok-account-flyout" role="menu" aria-label="更多">
                <button
                  type="button"
                  role="menuitem"
                  className="side-account-item"
                  onClick={async () => {
                    await onShowHidden();
                    close("user");
                  }}
                >
                  显示已隐藏会话
                </button>
                {onDesktopSettings ? (
                  <button
                    type="button"
                    role="menuitem"
                    className="side-account-item"
                    onClick={() => {
                      close("user");
                      onDesktopSettings();
                    }}
                  >
                    桌面设置与更新
                  </button>
                ) : null}
                <button
                  type="button"
                  role="menuitem"
                  className="side-account-item"
                  onClick={() => setAboutOpen((value) => !value)}
                >
                  关于
                </button>
                {aboutOpen ? <div className="grok-account-about">华大智能体工作台 · Bot Client</div> : null}
              </div>
            ) : null}
          </div>
          <div className="side-account-divider" role="separator" />
          <button type="button" role="menuitem" className="side-account-item side-account-logout" onClick={onLogout}>
            退出登录
          </button>
        </div>
      ) : null}
      <AccountSettingsModal
        open={settingsOpen}
        user={user}
        roleLabel={roleLabel}
        actions={actions}
        onShowHidden={onShowHidden}
        onDesktopSettings={onDesktopSettings}
        onClose={() => setSettingsOpen(false)}
      />

      <div className="side-user-row">
        <button
          ref={userButtonRef}
          type="button"
          className="user-chip user-btn side-user-trigger"
          aria-haspopup="menu"
          aria-expanded={open === "user"}
          aria-controls={open === "user" ? userId : undefined}
          onClick={() => {
            if (open === "user") close("user");
            else setOpen("user");
          }}
        >
          {avatar}
          <span className="user-card-meta">
            <span className="user-card-name-row">
              <span className="user-card-name">{displayName}</span>
              <span className={"role-badge role-badge--" + role}>{roleLabel}</span>
            </span>
            {user?.employee_no ? (
              <span className="user-card-empno">工号 {user.employee_no}</span>
            ) : null}
          </span>
        </button>
        <button
          ref={appsButtonRef}
          type="button"
          className={"side-apps-trigger" + (open === "apps" || currentApp ? " active" : "")}
          aria-label="应用"
          title="应用"
          aria-haspopup="menu"
          aria-expanded={open === "apps"}
          aria-controls={open === "apps" ? appsId : undefined}
          onClick={() => {
            if (open === "apps") close("apps");
            else setOpen("apps");
          }}
          onKeyDown={(event) => {
            if (open !== "apps" && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
              event.preventDefault();
              setOpen("apps");
            }
          }}
        >
          <LineIcon className="side-apps-grid-icon">
            <rect x="4" y="4" width="6.5" height="6.5" rx="1.5" />
            <rect x="13.5" y="4" width="6.5" height="6.5" rx="1.5" />
            <rect x="4" y="13.5" width="6.5" height="6.5" rx="1.5" />
            <rect x="13.5" y="13.5" width="6.5" height="6.5" rx="1.5" />
          </LineIcon>
        </button>
      </div>
    </div>
  );
}
