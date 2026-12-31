import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { api } from "./api";
import type { SidebarAppActions } from "./SidebarFooter";

type SettingsSection = "general" | "account" | "usage" | "bot" | "permission" | "preference";

const SECTIONS: Array<{ id: SettingsSection; label: string }> = [
  { id: "general", label: "通用" },
  { id: "account", label: "账户" },
  { id: "usage", label: "用量" },
  { id: "bot", label: "Bot" },
  { id: "permission", label: "权限" },
  { id: "preference", label: "偏好" },
];

export function AccountSettingsModal({
  open,
  user,
  roleLabel,
  actions,
  onShowHidden,
  onDesktopSettings,
  onClose,
}: {
  open: boolean;
  user?: { display_name?: string; username?: string; employee_no?: string; department?: string } | null;
  roleLabel: string;
  actions: SidebarAppActions;
  onShowHidden: () => Promise<void>;
  onDesktopSettings?: () => void;
  onClose: () => void;
}) {
  const [section, setSection] = useState<SettingsSection>("general");
  const [usageText, setUsageText] = useState("正在读取用量…");

  useEffect(() => {
    if (open) setSection("general");
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (!open || section !== "usage") return;
    api
      .getQuotaStatus()
      .then((data) => {
        const rule = data?.myStatus?.matchedRules?.[0];
        if (rule?.limitTokens) {
          const pct = Math.min(100, Math.round((Number(rule.usedTokens || 0) / Number(rule.limitTokens)) * 100));
          setUsageText(`已用 ${pct}%`);
          return;
        }
        setUsageText(data?.myStatus?.message || "当前没有配额上限");
      })
      .catch(() => setUsageText("暂时读不到用量"));
  }, [open, section]);

  if (!open) return null;

  function openPage(run?: () => void) {
    onClose();
    run?.();
  }

  return createPortal(
    <div className="account-settings-backdrop" onClick={onClose}>
      <div
        className="account-settings-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="account-settings-title"
        onClick={(event) => event.stopPropagation()}
      >
        <aside className="account-settings-nav">
          {SECTIONS.map((item) => (
            <button
              key={item.id}
              type="button"
              className={section === item.id ? "active" : ""}
              onClick={() => setSection(item.id)}
            >
              {item.label}
            </button>
          ))}
        </aside>
        <section className="account-settings-body">
          <header>
            <h2 id="account-settings-title">{SECTIONS.find((item) => item.id === section)?.label}</h2>
            <button type="button" className="account-settings-close" onClick={onClose} aria-label="关闭设置">
              ×
            </button>
          </header>
          {section === "general" ? (
            <div className="account-settings-rows">
              <div className="account-settings-row">
                <div>
                  <strong>显示已隐藏会话</strong>
                  <p>把侧栏里隐藏的 Bot 和群重新显示出来。</p>
                </div>
                <button type="button" onClick={() => void onShowHidden()}>
                  显示
                </button>
              </div>
              {onDesktopSettings ? (
                <div className="account-settings-row">
                  <div>
                    <strong>桌面设置与更新</strong>
                    <p>检查客户端版本、连接方式和更新。</p>
                  </div>
                  <button type="button" onClick={() => openPage(onDesktopSettings)}>
                    打开
                  </button>
                </div>
              ) : null}
            </div>
          ) : null}
          {section === "account" ? (
            <div className="account-settings-rows">
              <div className="account-settings-row">
                <div>
                  <strong>{user?.display_name || user?.username || "当前账户"}</strong>
                  <p>
                    {[user?.username ? `账号 ${user.username}` : "", roleLabel, user?.employee_no ? `工号 ${user.employee_no}` : "", user?.department || ""]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                </div>
              </div>
            </div>
          ) : null}
          {section === "usage" ? (
            <div className="account-settings-rows">
              <div className="account-settings-row">
                <div>
                  <strong>用量</strong>
                  <p>{usageText}</p>
                </div>
                <button type="button" onClick={() => openPage(actions.usage)}>
                  查看统计
                </button>
              </div>
            </div>
          ) : null}
          {section === "bot" ? (
            <div className="account-settings-rows">
              <div className="account-settings-row">
                <div>
                  <strong>模型配置</strong>
                  <p>管理可用模型和 Bot 默认模型。</p>
                </div>
                <button type="button" onClick={() => openPage(actions["model-config"])}>
                  打开
                </button>
              </div>
            </div>
          ) : null}
          {section === "permission" ? (
            <div className="account-settings-rows">
              <div className="account-settings-row">
                <div>
                  <strong>权限与审批</strong>
                  <p>设置工具调用时询问、放行和审批规则。</p>
                </div>
                <button type="button" onClick={() => openPage(actions["tool-approval"])}>
                  打开
                </button>
              </div>
            </div>
          ) : null}
          {section === "preference" ? (
            <div className="account-settings-rows">
              <div className="account-settings-row">
                <div>
                  <strong>我的记忆</strong>
                  <p>查看和修改个人偏好、项目背景和记忆条目。</p>
                </div>
                <button type="button" onClick={() => openPage(actions["user-memory"])}>
                  打开
                </button>
              </div>
            </div>
          ) : null}
        </section>
      </div>
    </div>,
    document.body,
  );
}
