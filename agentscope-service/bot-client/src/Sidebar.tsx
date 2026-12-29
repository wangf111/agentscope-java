import { useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type MouseEvent } from "react";
import { api } from "./api";
import { stripInjectedMemoryContext } from "./memory-text";
import { stripMarkdownForPreview } from "./markdownBlocks";
import { groupAvatarLayout, groupFaces } from "./groupAvatar";
import { placeContextMenu } from "./menuPosition";
import { listedSidebarBots } from "./sidebarList";
import {
  canManageBots,
  canManageRoles,
  primaryEnterpriseRole,
  primaryRoleLabel,
} from "./enterpriseRoles";

export type View =
  | { kind: "plaza" }
  | { kind: "connectors" }
  | { kind: "admin-roles" }
  | { kind: "usage" }
  | { kind: "model-config" }
  | { kind: "quota-audit" }
  | { kind: "desktop-releases" }
  | { kind: "user-memory" }
  | { kind: "channel-center"; initialTab?: "channels" | "targets" }
  | { kind: "template-center" }
  | { kind: "shared-kb" }
  | { kind: "bot"; agentId: string }
  | { kind: "group"; groupId: string }
  | { kind: "thread"; threadId: string };

const AVATAR_COLORS = ["#111827", "#b45309", "#dc2626", "#ea580c", "#ca8a04", "#16a34a", "#0d9488", "#2563eb", "#7c3aed", "#db2777", "#6b7280"];

type MenuItem = {
  label: string;
  danger?: boolean;
  disabled?: boolean;
  submenu?: MenuItem[];
  onClick?: () => void;
};

type MenuState = {
  x: number;
  y: number;
  items: MenuItem[];
};

type ConvRef = {
  itemType: "bot" | "group" | "thread";
  itemId: string;
  name: string;
};

function initials(name: string): string {
  return (name || "?").slice(0, 1);
}

function colorAvatar(name: string, color: string): string {
  const letter = (name || "B").slice(0, 1);
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="128" height="128"><rect width="128" height="128" rx="64" fill="${color}"/><text x="64" y="78" text-anchor="middle" fill="#fff" font-size="52" font-family="sans-serif">${letter}</text></svg>`;
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}

function Avatar({ name, url, large }: { name: string; url?: string; large?: boolean }) {
  return (
    <div className={`avatar${large ? " lg" : ""}`}>
      {url ? <img src={url} alt={name} width={36} height={36} /> : initials(name)}
    </div>
  );
}

export function GroupAvatar({
  faces,
  large,
}: {
  faces: { name: string; url?: string }[];
  large?: boolean;
}) {
  const shown = faces.slice(0, 4);
  const layout = groupAvatarLayout(shown.length);
  return (
    <div className={`group-avatar layout-${layout}${large ? " lg" : ""}`} title="群聊">
      {(shown.length ? shown : [{ name: "群" }]).map((face, index) => (
        <div className="group-avatar-face" key={`${face.name}-${index}`}>
          {face.url ? <img src={face.url} alt={face.name} width={20} height={20} /> : initials(face.name)}
        </div>
      ))}
    </div>
  );
}

function inboxPreview(home: any, kind: string, refId: string): string {
  const item = (home?.inbox || []).find((entry: any) => entry.kind === kind && entry.ref_id === refId);
  if (!item) return "";
  const cleanPreview = stripInjectedMemoryContext(item.preview || "");
  return item.unread ? `未读 · ${cleanPreview || item.title}` : cleanPreview;
}

function sidebarOf(home: any, itemType: string, itemId: string) {
  return (home?.sidebar || []).find((entry: any) => entry.item_type === itemType && entry.item_id === itemId) || {};
}

function isHidden(home: any, itemType: string, itemId: string) {
  return Boolean(sidebarOf(home, itemType, itemId).hidden);
}

function isPinned(home: any, itemType: string, itemId: string) {
  return Boolean(sidebarOf(home, itemType, itemId).pinned);
}

function isUnread(home: any, kind: string, refId: string) {
  return Boolean((home?.inbox || []).find((entry: any) => entry.kind === kind && entry.ref_id === refId)?.unread);
}

export function Sidebar({
  home,
  view,
  onPlaza,
  onConnectors,
  onAdminRoles,
  onUsage,
  onModelConfig,
  onQuotaAudit,
  onDesktopReleases,
  onUserMemory,
  onChannelCenter,
  onTemplateCenter,
  onSharedKb,
  onOpen,
  onRefresh,
  onLogout,
  onDesktopSettings,
}: {
  home: any;
  view: View;
  onPlaza: () => void;
  onConnectors: () => void;
  onAdminRoles?: () => void;
  onUsage?: () => void;
  onModelConfig?: () => void;
  onQuotaAudit?: () => void;
  onDesktopReleases?: () => void;
  onUserMemory?: () => void;
  onChannelCenter?: () => void;
  onTemplateCenter?: () => void;
  onSharedKb?: () => void;
  onOpen: (view: View) => void;
  onRefresh: () => Promise<void>;
  onLogout: () => void;
  onDesktopSettings?: () => void;
}) {
  const primary = home?.bots?.find((bot: any) => bot.agent_id === home.primary_bot_id);
  const allowManageBots = canManageBots(home?.user);
  const allowManageRoles = canManageRoles(home?.user);
  const userPrimaryRole = primaryEnterpriseRole(home?.user);
  const userPrimaryRoleLabel = primaryRoleLabel(home?.user);
  const [query, setQuery] = useState("");
  const [searching, setSearching] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [groupOpen, setGroupOpen] = useState(false);
  const [uiDialog, setUiDialog] = useState<
    | null
    | { kind: "confirm"; title: string; message: string; danger?: boolean; onConfirm: () => Promise<void> }
    | { kind: "prompt"; title: string; initialValue: string; onConfirm: (val: string) => Promise<void> }
  >(null);
  const [uiDialogInput, setUiDialogInput] = useState("");
  const [templates, setTemplates] = useState<any[]>([]);
  const [templateId, setTemplateId] = useState("");
  const [botName, setBotName] = useState("");
  const [avatarColor, setAvatarColor] = useState(AVATAR_COLORS[7]);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");
  const [userMenu, setUserMenu] = useState(false);
  const [menu, setMenu] = useState<MenuState | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const [renamingId, setRenamingId] = useState("");
  const [renameValue, setRenameValue] = useState("");
  const [renamingBotId, setRenamingBotId] = useState("");
  const [botRenameValue, setBotRenameValue] = useState("");
  const [groupName, setGroupName] = useState("工作群");
  const [groupBots, setGroupBots] = useState<string[]>([]);
  const [dropTarget, setDropTarget] = useState("");

  const foldered = useMemo(
    () =>
      new Set(
        (home?.folders || []).flatMap((folder: any) =>
          (folder.items || []).map((item: any) => `${item.item_type}:${item.item_id}`),
        ),
      ),
    [home],
  );

  useEffect(() => {
    if (!menu) return;
    const close = () => setMenu(null);
    window.addEventListener("click", close);
    window.addEventListener("scroll", close, true);
    return () => {
      window.removeEventListener("click", close);
      window.removeEventListener("scroll", close, true);
    };
  }, [menu]);

  async function openCreate() {
    setCreateError("");
    setBotName("");
    setCreateOpen(true);
    try {
      const items = (await api.templates()).items || [];
      setTemplates(items);
      if (items[0]) setTemplateId(items[0].id);
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : "模板加载失败");
    }
  }


  useEffect(() => {
    if (!createOpen && !groupOpen && !searching) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setCreateOpen(false);
        setGroupOpen(false);
        setSearching(false);
        setQuery("");
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [createOpen, groupOpen, searching]);

  async function createBot() {
    if (!templateId || !botName.trim()) return;
    setCreating(true);
    setCreateError("");
    try {
      const created = await api.createBot(templateId, botName.trim());
      await api.updateBot(created.agent_id, { avatar_url: colorAvatar(botName.trim(), avatarColor) });
      await onRefresh();
      setCreateOpen(false);
      onOpen({ kind: "bot", agentId: created.agent_id });
    } catch (err) {
      setCreateError(err instanceof Error ? err.message : "创建失败");
    } finally {
      setCreating(false);
    }
  }

  async function createFolder(andMove?: ConvRef) {
    const folder = await api.createFolder("新建分组");
    if (andMove) await api.moveFolderItem(andMove.itemType, andMove.itemId, folder.id);
    await onRefresh();
    setRenamingId(folder.id);
    setRenameValue(folder.name || "新建分组");
  }

  async function saveRename(folderId: string, value = renameValue) {
    const name = value.trim();
    setRenamingId("");
    if (!name) return;
    await api.renameFolder(folderId, name);
    await onRefresh();
  }

  function startBotRename(bot: any) {
    if (!bot || bot.subscribed) return;
    setRenamingBotId(bot.agent_id);
    setBotRenameValue(bot.name || "");
  }

  async function saveBotRename(agentId: string, value = botRenameValue) {
    const name = value.trim();
    setRenamingBotId("");
    if (!name) return;
    await api.updateBot(agentId, { name });
    await onRefresh();
  }

  function openMenu(event: MouseEvent, items: MenuItem[]) {
    event.preventDefault();
    event.stopPropagation();
    setMenu({ x: event.clientX, y: event.clientY, items });
  }

  useLayoutEffect(() => {
    if (!menu || !menuRef.current) return;
    const rect = menuRef.current.getBoundingClientRect();
    const next = placeContextMenu(
      menu.x,
      menu.y,
      rect.width,
      rect.height,
      window.innerWidth,
      window.innerHeight,
    );
    if (next.x !== menu.x || next.y !== menu.y) {
      setMenu({ ...menu, ...next });
    }
  }, [menu]);

  function moveMenu(conv: ConvRef): MenuItem[] {
    return [
      ...(home?.folders || []).map((folder: any) => ({
        label: folder.name,
        onClick: async () => {
          await api.moveFolderItem(conv.itemType, conv.itemId, folder.id);
          await onRefresh();
        },
      })),
      {
        label: "未分组",
        onClick: async () => {
          await api.moveFolderItem(conv.itemType, conv.itemId, null);
          await onRefresh();
        },
      },
      {
        label: "创建分组",
        onClick: async () => {
          await createFolder(conv);
        },
      },
    ];
  }

  function convMenu(conv: ConvRef, extra: MenuItem[] = [], danger: MenuItem[] = []): MenuItem[] {
    const pinned = isPinned(home, conv.itemType, conv.itemId);
    return [
      {
        label: pinned ? "取消置顶" : "置顶",
        onClick: async () => {
          await api.updateSidebar({ item_type: conv.itemType, item_id: conv.itemId, pinned: !pinned });
          await onRefresh();
        },
      },
      { label: "移至", submenu: moveMenu(conv) },
      {
        label: "标为未读",
        onClick: async () => {
          await api.unreadInbox(conv.itemType, conv.itemId);
          await onRefresh();
        },
      },
      {
        label: "复制对话 ID",
        onClick: async () => {
          await navigator.clipboard.writeText(conv.itemId);
        },
      },
      ...extra,
      {
        label: "从侧边栏隐藏",
        onClick: async () => {
          await api.updateSidebar({ item_type: conv.itemType, item_id: conv.itemId, hidden: true });
          await onRefresh();
        },
      },
      ...danger,
    ];
  }

  function onConvDragStart(event: DragEvent, conv: ConvRef) {
    event.dataTransfer.setData("text/plain", `${conv.itemType}:${conv.itemId}`);
    event.dataTransfer.effectAllowed = "move";
  }

  async function dropOnFolder(event: DragEvent, folderId: string | null) {
    event.preventDefault();
    setDropTarget("");
    const raw = event.dataTransfer.getData("text/plain");
    const [itemType, itemId] = raw.split(":");
    if (!itemType || !itemId) return;
    await api.moveFolderItem(itemType, itemId, folderId);
    await onRefresh();
  }

  const bots = listedSidebarBots(
    (home?.bots || []).filter((bot: any) => {
      if (isHidden(home, "bot", bot.agent_id)) return false;
      if (query && !bot.name.includes(query)) return false;
      return true;
    }),
    home?.primary_bot_id || "",
  );
  const visibleGroups = (home?.groups || []).filter((group: any) => {
    if (isHidden(home, "group", group.id)) return false;
    return !query || String(group.name || "").includes(query);
  });
  const visibleThreads = (home?.threads || []).filter((thread: any) => {
    if (isHidden(home, "thread", thread.id)) return false;
    if (!query) return true;
    const left = home.bots.find((bot: any) => bot.agent_id === thread.bot_a)?.name || "";
    const right = home.bots.find((bot: any) => bot.agent_id === thread.bot_b)?.name || "";
    return `${left}${right}互聊`.includes(query);
  });

  const pinnedItems = [
    ...bots.filter((bot: any) => isPinned(home, "bot", bot.agent_id)).map((bot: any) => ({ kind: "bot" as const, bot })),
    ...visibleGroups.filter((group: any) => isPinned(home, "group", group.id)).map((group: any) => ({ kind: "group" as const, group })),
  ];

  function renderBot(bot: any) {
    const conv: ConvRef = { itemType: "bot", itemId: bot.agent_id, name: bot.name };
    return (
      <ConvButton
        key={bot.agent_id}
        active={view.kind === "bot" && view.agentId === bot.agent_id}
        name={bot.name}
        preview={inboxPreview(home, "bot", bot.agent_id) || (bot.subscribed ? `已订阅 · ${bot.preview || bot.summary || "打开对话"}` : (bot.preview || bot.summary))}
        url={bot.avatar_url}
        unread={isUnread(home, "bot", bot.agent_id)}
        pinned={isPinned(home, "bot", bot.agent_id)}
        renaming={renamingBotId === bot.agent_id}
        renameValue={botRenameValue}
        onRenameChange={setBotRenameValue}
        onRenameStart={() => startBotRename(bot)}
        onRenameSave={(value) => saveBotRename(bot.agent_id, value)}
        onRenameCancel={() => setRenamingBotId("")}
        onClick={() => onOpen({ kind: "bot", agentId: bot.agent_id })}
        onContextMenu={(event) =>
          openMenu(
            event,
            convMenu(
              conv,
              [
                bot.subscribed
                  ? null
                  : {
                      label: "重命名",
                      onClick: () => startBotRename(bot),
                    },
                home?.primary_bot_id !== bot.agent_id
                  ? {
                      label: "设为主 Bot",
                      onClick: async () => {
                        await api.setPrimary(bot.agent_id);
                        await onRefresh();
                      },
                    }
                  : null,
                {
                  label: "发起群聊",
                  onClick: () => {
                    setGroupBots([bot.agent_id]);
                    setGroupName(`${bot.name}工作群`);
                    setGroupOpen(true);
                  },
                },
              ].filter(Boolean) as MenuItem[],
              bot.subscribed || home?.primary_bot_id === bot.agent_id
                ? []
                : [
                    {
                      label: "删除",
                      danger: true,
                      onClick: () => {
                        setUiDialog({
                          kind: "confirm",
                          title: "删除 Bot",
                          message: `删除“${bot.name}”？删除后无法恢复。`,
                          danger: true,
                          onConfirm: async () => {
                            await api.deleteBot(bot.agent_id);
                            await onRefresh();
                          },
                        });
                      },
                    },
                  ],
            ),
          )
        }
        onDragStart={(event) => onConvDragStart(event, conv)}
      />
    );
  }

  function renderGroup(group: any) {
    const conv: ConvRef = { itemType: "group", itemId: group.id, name: group.name };
    return (
      <ConvButton
        key={group.id}
        active={view.kind === "group" && view.groupId === group.id}
        name={group.name}
        preview={inboxPreview(home, "group", group.id) || "群聊"}
        faces={groupFaces(group, home?.bots || [])}
        unread={isUnread(home, "group", group.id)}
        pinned={isPinned(home, "group", group.id)}
        onClick={() => onOpen({ kind: "group", groupId: group.id })}
        onContextMenu={(event) =>
          openMenu(
            event,
            convMenu(
              conv,
              [
                {
                  label: "重命名",
                  onClick: () => {
                    setUiDialogInput(group.name || "");
                    setUiDialog({
                      kind: "prompt",
                      title: "重命名群聊",
                      initialValue: group.name || "",
                      onConfirm: async (nextName: string) => {
                        if (!nextName.trim()) return;
                        await api.renameGroup(group.id, nextName.trim());
                        await onRefresh();
                      },
                    });
                  },
                },
              ],
              [
                {
                  label: "删除",
                  danger: true,
                  onClick: () => {
                    setUiDialog({
                      kind: "confirm",
                      title: "删除群聊",
                      message: `删除群聊“${group.name}”？`,
                      danger: true,
                      onConfirm: async () => {
                        await api.deleteGroup(group.id);
                        await onRefresh();
                      },
                    });
                  },
                },
              ],
            ),
          )
        }
        onDragStart={(event) => onConvDragStart(event, conv)}
      />
    );
  }

  return (
    <aside
      className="sidebar"
      onContextMenu={(event) =>
        openMenu(event, [
          { label: "创建分组", onClick: () => createFolder() },
          {
            label: "创建群聊",
            onClick: () => {
              setGroupBots((home?.bots || []).slice(0, 2).map((bot: any) => bot.agent_id));
              setGroupName("工作群");
              setGroupOpen(true);
            },
          },
          { label: "创建新 Bot", onClick: openCreate },
        ])
      }
    >
      <div className="side-top">
        <button className="icon-btn" onClick={() => setSearching(true)} title="搜索" aria-label="搜索会话">⌕</button>
        <button className="icon-btn" onClick={openCreate} title="创建新 Bot" aria-label="创建新 Bot">＋</button>
      </div>
      <nav className="side-nav-groups" aria-label="主导航">
        <div className="side-nav-section">
          <div className="side-nav-label">工作台</div>
          <button
            type="button"
            className={`side-nav-item${view.kind === "plaza" ? " active" : ""}`}
            onClick={onPlaza}
          >
            <span className="side-nav-dot" aria-hidden="true">❖</span>
            <span>Bot 广场</span>
          </button>
          <button
            type="button"
            className={`side-nav-item${view.kind === "connectors" ? " active" : ""}`}
            onClick={onConnectors}
          >
            <span className="side-nav-dot" aria-hidden="true">⌘</span>
            <span>连接器中心</span>
          </button>
          {onChannelCenter ? (
            <button
              type="button"
              className={`side-nav-item${view.kind === "channel-center" ? " active" : ""}`}
              onClick={onChannelCenter}
            >
              <span className="side-nav-dot" aria-hidden="true">◎</span>
              <span>通道中心</span>
            </button>
          ) : null}
        </div>
        <div className="side-nav-section">
          <div className="side-nav-label">知识与效率</div>
          {onUserMemory ? (
            <button
              type="button"
              className={`side-nav-item${view.kind === "user-memory" ? " active" : ""}`}
              onClick={onUserMemory}
            >
              <span className="side-nav-dot" aria-hidden="true">◈</span>
              <span>我的记忆</span>
            </button>
          ) : null}
          {onTemplateCenter ? (
            <button
              type="button"
              className={`side-nav-item${view.kind === "template-center" ? " active" : ""}`}
              onClick={onTemplateCenter}
            >
              <span className="side-nav-dot" aria-hidden="true">▤</span>
              <span>模板中心</span>
            </button>
          ) : null}
          {onSharedKb ? (
            <button
              type="button"
              className={`side-nav-item${view.kind === "shared-kb" ? " active" : ""}`}
              onClick={onSharedKb}
            >
              <span className="side-nav-dot" aria-hidden="true">▣</span>
              <span>共享资料库</span>
            </button>
          ) : null}
        </div>
      </nav>
      {createOpen ? (
        <div className="sheet-mask" onClick={() => setCreateOpen(false)}>
          <div className="sheet create-bot" role="dialog" aria-modal="true" aria-label="创建新 Bot" onClick={(event) => event.stopPropagation()}>
            <div className="sheet-head">
              <strong>创建新 Bot</strong>
              <button type="button" className="ghost" aria-label="关闭弹窗" onClick={() => setCreateOpen(false)}>×</button>
            </div>
            {!allowManageBots ? (
              <div className="private-bot-hint">个人私有 Bot：仅本人可见与使用，不会进入企业公共广场。</div>
            ) : null}
            {createError ? <div className="error">{createError}</div> : null}
            <div className={`create-preview avatar-swatch-${Math.max(0, AVATAR_COLORS.indexOf(avatarColor))}`}>{(botName || "B").slice(0, 1)}</div>
            <label className="muted">名称</label>
            <input className="field" value={botName} onChange={(e) => setBotName(e.target.value)} placeholder="给你的 Bot 起个名字" />
            <label className="muted">头像</label>
            <div className="color-row">
              {AVATAR_COLORS.map((color, idx) => (
                <button
                  type="button"
                  key={color}
                  aria-label={`选择头像颜色 ${idx + 1}`}
                  className={`color-dot avatar-swatch-${idx}${avatarColor === color ? " active" : ""}`}
                  onClick={() => setAvatarColor(color)}
                />
              ))}
            </div>
            {templates.length ? (
              <select className="field" value={templateId} onChange={(e) => setTemplateId(e.target.value)}>
                {templates.map((tpl) => (
                  <option key={tpl.id} value={tpl.id}>{tpl.name} · {tpl.summary}</option>
                ))}
              </select>
            ) : null}
            <div className="sheet-foot">
              <button className="ghost-btn" onClick={() => setCreateOpen(false)}>取消</button>
              <button className="primary" disabled={creating || !botName.trim()} onClick={createBot}>{creating ? "创建中…" : "创建"}</button>
            </div>
          </div>
        </div>
      ) : null}
      {groupOpen ? (
        <div className="sheet-mask" onClick={() => setGroupOpen(false)}>
          <div className="sheet create-bot" role="dialog" aria-modal="true" aria-label="创建群聊" onClick={(event) => event.stopPropagation()}>
            <div className="sheet-head">
              <strong>创建群聊</strong>
              <button type="button" className="ghost" aria-label="关闭弹窗" onClick={() => setGroupOpen(false)}>×</button>
            </div>
            <label className="muted">群名称</label>
            <input className="field" value={groupName} onChange={(e) => setGroupName(e.target.value)} />
            <label className="muted">选择 Bot</label>
            <div className="pick-list">
              {(home?.bots || []).map((bot: any) => (
                <label key={bot.agent_id} className="pick-item">
                  <input
                    type="checkbox"
                    checked={groupBots.includes(bot.agent_id)}
                    onChange={(e) => {
                      setGroupBots((current) =>
                        e.target.checked ? [...current, bot.agent_id] : current.filter((id) => id !== bot.agent_id),
                      );
                    }}
                  />
                  <Avatar name={bot.name} url={bot.avatar_url} />
                  <span>{bot.name}</span>
                </label>
              ))}
            </div>
            <div className="sheet-foot">
              <button className="ghost-btn" onClick={() => setGroupOpen(false)}>取消</button>
              <button
                className="primary"
                disabled={!groupName.trim() || groupBots.length < 1}
                onClick={async () => {
                  const created = await api.createGroup({
                    name: groupName.trim(),
                    member_bot_ids: groupBots,
                    default_bot_id: groupBots[0] || "",
                  });
                  setGroupOpen(false);
                  await onRefresh();
                  onOpen({ kind: "group", groupId: created.group.id });
                }}
              >
                创建
              </button>
            </div>
          </div>
        </div>
      ) : null}
      {searching ? (
        <div className="sheet-mask" onClick={() => { setSearching(false); setQuery(""); }}>
          <div className="sheet search-sheet" role="dialog" aria-modal="true" aria-label="搜索会话" onClick={(event) => event.stopPropagation()}>
            <input
              className="field"
              autoFocus
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索 Bot、聊天、设置..."
            />
            <div className="search-list">
              {listedSidebarBots(home?.bots || [], home?.primary_bot_id || "")
                .filter((bot: any) => !query || bot.name.includes(query))
                .map((bot: any) => (
                  <button
                    key={bot.agent_id}
                    className="search-item"
                    onClick={() => {
                      setSearching(false);
                      setQuery("");
                      onOpen({ kind: "bot", agentId: bot.agent_id });
                    }}
                  >
                    <Avatar name={bot.name} url={bot.avatar_url} />
                    <span>{bot.name}</span>
                  </button>
                ))}
            </div>
          </div>
        </div>
      ) : null}
      <button className="primary-bot ghost" onClick={() => primary && onOpen({ kind: "bot", agentId: primary.agent_id })}>
        <div className="primary-avatar">
          <Avatar name={primary?.name || home?.user?.display_name || "主"} url={primary?.avatar_url} large />
          <span className="primary-star">★</span>
        </div>
        {primary && renamingBotId === primary.agent_id ? (
          <input
            className="bot-rename"
            autoFocus
            value={botRenameValue}
            onClick={(event) => event.stopPropagation()}
            onChange={(e) => setBotRenameValue(e.target.value)}
            onBlur={(e) => saveBotRename(primary.agent_id, e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") saveBotRename(primary.agent_id, (e.target as HTMLInputElement).value);
              if (e.key === "Escape") setRenamingBotId("");
            }}
          />
        ) : (
          <strong
            onDoubleClick={(event) => {
              event.preventDefault();
              event.stopPropagation();
              if (primary) startBotRename(primary);
            }}
          >
            {primary?.name || "主 Bot"}
          </strong>
        )}
      </button>
      <div
        className="conv-list"
        onDragOver={(event) => {
          event.preventDefault();
          setDropTarget("ungrouped");
        }}
        onDrop={(event) => dropOnFolder(event, null)}
      >
        {pinnedItems.length ? <div className="folder-name">置顶</div> : null}
        {pinnedItems.map((item) => (item.kind === "bot" ? renderBot(item.bot) : renderGroup(item.group)))}
        {(home?.folders || []).map((folder: any) => (
          <div
            key={folder.id}
            className={`folder-block${dropTarget === folder.id ? " drop" : ""}`}
            onDragOver={(event) => {
              event.preventDefault();
              event.stopPropagation();
              setDropTarget(folder.id);
            }}
            onDrop={(event) => {
              event.stopPropagation();
              dropOnFolder(event, folder.id);
            }}
            onContextMenu={(event) =>
              openMenu(event, [
                {
                  label: "重命名",
                  onClick: () => {
                    setRenamingId(folder.id);
                    setRenameValue(folder.name);
                  },
                },
                {
                  label: "上移",
                  disabled: home.folders[0]?.id === folder.id,
                  onClick: async () => {
                    await api.reorderFolder(folder.id, "up");
                    await onRefresh();
                  },
                },
                {
                  label: "下移",
                  disabled: home.folders[home.folders.length - 1]?.id === folder.id,
                  onClick: async () => {
                    await api.reorderFolder(folder.id, "down");
                    await onRefresh();
                  },
                },
                {
                  label: "删除",
                  danger: true,
                  onClick: () => {
                    setUiDialog({
                      kind: "confirm",
                      title: "删除分组",
                      message: `删除“${folder.name}”？其中的 Bot 会移至未分组，不会删除任何 Bot。`,
                      danger: true,
                      onConfirm: async () => {
                        await api.deleteFolder(folder.id);
                        await onRefresh();
                      },
                    });
                  },
                },
                { label: "创建分组", onClick: () => createFolder() },
              ])
            }
          >
            {renamingId === folder.id ? (
              <input
                className="folder-rename"
                autoFocus
                value={renameValue}
                onChange={(e) => setRenameValue(e.target.value)}
                onBlur={(e) => saveRename(folder.id, e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") saveRename(folder.id, (e.target as HTMLInputElement).value);
                  if (e.key === "Escape") setRenamingId("");
                }}
              />
            ) : (
              <div className="folder-name">{folder.name}</div>
            )}
            {(folder.items || []).length ? (
              (folder.items || []).map((item: any) => {
                if (item.item_type === "bot") {
                  const bot = bots.find((entry: any) => entry.agent_id === item.item_id);
                  if (!bot || isPinned(home, "bot", bot.agent_id)) return null;
                  return renderBot(bot);
                }
                if (item.item_type === "group") {
                  const group = visibleGroups.find((entry: any) => entry.id === item.item_id);
                  if (!group || isPinned(home, "group", group.id)) return null;
                  return renderGroup(group);
                }
                return null;
              })
            ) : (
              <div className="folder-empty">将 Bot 拖到这里</div>
            )}
          </div>
        ))}
        <div className="folder-name">未分组</div>
        {bots
          .filter((bot: any) => !foldered.has(`bot:${bot.agent_id}`) && !isPinned(home, "bot", bot.agent_id))
          .map((bot: any) => renderBot(bot))}
        {visibleGroups
          .filter((group: any) => !foldered.has(`group:${group.id}`) && !isPinned(home, "group", group.id))
          .map((group: any) => renderGroup(group))}
        {visibleThreads.map((thread: any) => {
          const leftBot = home.bots.find((bot: any) => bot.agent_id === thread.bot_a);
          const rightBot = home.bots.find((bot: any) => bot.agent_id === thread.bot_b);
          const left = leftBot?.name || "Bot";
          const right = rightBot?.name || "Bot";
          const conv: ConvRef = { itemType: "thread", itemId: thread.id, name: "Bot 互聊" };
          return (
            <ConvButton
              key={thread.id}
              active={view.kind === "thread" && view.threadId === thread.id}
              name="Bot 互聊"
              preview={inboxPreview(home, "thread", thread.id) || `${left} · ${right}`}
              faces={[
                { name: left, url: leftBot?.avatar_url },
                { name: right, url: rightBot?.avatar_url },
              ]}
              unread={isUnread(home, "thread", thread.id)}
              pinned={isPinned(home, "thread", thread.id)}
              onClick={() => onOpen({ kind: "thread", threadId: thread.id })}
              onContextMenu={(event) =>
                openMenu(
                  event,
                  convMenu(conv, [], [
                    {
                      label: "删除",
                      danger: true,
                      onClick: () => {
                        setUiDialog({
                          kind: "confirm",
                          title: "删除互聊记录",
                          message: "删除这条 Bot 互聊记录？删除后无法恢复。",
                          danger: true,
                          onConfirm: async () => {
                            await api.deleteThread(thread.id);
                            await onRefresh();
                            if (view.kind === "thread" && view.threadId === thread.id) {
                              if (home?.primary_bot_id) onOpen({ kind: "bot", agentId: home.primary_bot_id });
                              else onPlaza();
                            }
                          },
                        });
                      },
                    },
                  ]),
                )
              }
              onDragStart={(event) => onConvDragStart(event, conv)}
            />
          );
        })}
      </div>
      <div className="side-bottom">
        {onDesktopSettings ? (
          <button type="button" className="desktop-entry-btn" onClick={onDesktopSettings}>
            <span className="desktop-entry-dot" />
            <span className="desktop-entry-label">桌面设置与更新</span>
            <span className="desktop-entry-tag">桌面端</span>
          </button>
        ) : null}
        {userMenu ? (
          <div className="user-menu" role="menu" aria-label="账号与系统设置">
            <div className="user-menu-group-label">个人设置</div>
            {onModelConfig ? (
              <button type="button" className="sheet-item" onClick={() => { setUserMenu(false); onModelConfig(); }}>模型配置</button>
            ) : null}
            {onUsage ? (
              <button type="button" className="sheet-item" onClick={() => { setUserMenu(false); onUsage(); }}>用量统计</button>
            ) : null}
            <button
              type="button"
              className="sheet-item"
              onClick={async () => {
                const hidden = (home?.sidebar || []).filter((item: any) => item.hidden);
                for (const item of hidden) {
                  await api.updateSidebar({ item_type: item.item_type, item_id: item.item_id, hidden: false });
                }
                setUserMenu(false);
                await onRefresh();
              }}
            >
              显示已隐藏会话
            </button>
            {(allowManageRoles && (onQuotaAudit || onAdminRoles || onDesktopReleases)) ? (
              <>
                <div className="user-menu-divider" />
                <div className="user-menu-group-label">管理后台</div>
                {onQuotaAudit ? (
                  <button type="button" className="sheet-item" onClick={() => { setUserMenu(false); onQuotaAudit(); }}>配额与审计</button>
                ) : null}
                {onAdminRoles ? (
                  <button type="button" className="sheet-item" onClick={() => { setUserMenu(false); onAdminRoles(); }}>成员与角色管理</button>
                ) : null}
                {onDesktopReleases ? (
                  <button type="button" className="sheet-item" onClick={() => { setUserMenu(false); onDesktopReleases(); }}>客户端发版</button>
                ) : null}
              </>
            ) : null}
            <div className="user-menu-divider" />
            <button type="button" className="sheet-item danger" onClick={onLogout}>退出登录</button>
          </div>
        ) : null}
        <button className="user-chip user-btn" onClick={() => setUserMenu((value) => !value)}>
          <Avatar name={home?.user?.display_name || "我"} />
          <span className="user-card-meta">
            <span className="user-card-name-row">
              <span className="user-card-name">{home?.user?.display_name || home?.user?.username || "我"}</span>
              <span className={`role-badge role-badge--${userPrimaryRole}`}>{userPrimaryRoleLabel}</span>
            </span>
            {home?.user?.employee_no ? (
              <span className="user-card-empno">工号 {home.user.employee_no}</span>
            ) : null}
          </span>
        </button>
      </div>
      {menu ? (
        <div
          ref={menuRef}
          className="ctx"
          style={{ left: menu.x, top: menu.y }}
          onClick={(event) => event.stopPropagation()}
        >
          {menu.items.map((item) => (
            <ContextRow key={item.label} item={item} onClose={() => setMenu(null)} />
          ))}
        </div>
      ) : null}
          {uiDialog && (
        <div
          className="ui-dialog-backdrop"
          role="dialog"
          aria-modal="true"
          onClick={(e) => {
            if (e.target === e.currentTarget) setUiDialog(null);
          }}
        >
          <div className="ui-dialog">
            <h4>{uiDialog.title}</h4>
            {uiDialog.kind === "confirm" ? (
              <p>{uiDialog.message}</p>
            ) : (
              <input
                className="cm-input"
                autoFocus
                value={uiDialogInput}
                onChange={(e) => setUiDialogInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Escape") setUiDialog(null);
                  if (e.key === "Enter") {
                    const fn = uiDialog.onConfirm;
                    const val = uiDialogInput;
                    setUiDialog(null);
                    void fn(val);
                  }
                }}
              />
            )}
            <div className="ui-dialog-actions">
              <button type="button" className="cm-btn cm-btn-sm" onClick={() => setUiDialog(null)}>
                取消
              </button>
              <button
                type="button"
                className={`cm-btn cm-btn-sm ${uiDialog.kind === "confirm" && uiDialog.danger ? "cm-btn-danger" : "cm-btn-primary"}`}
                onClick={() => {
                  const d = uiDialog;
                  setUiDialog(null);
                  if (d.kind === "confirm") void d.onConfirm();
                  else void d.onConfirm(uiDialogInput);
                }}
              >
                确认
              </button>
            </div>
          </div>
        </div>
      )}
    </aside>
  );
}

function ContextRow({ item, onClose }: { item: MenuItem; onClose: () => void }) {
  const [open, setOpen] = useState(false);
  return (
    <div
      className={`ctx-row${item.danger ? " danger" : ""}${item.disabled ? " disabled" : ""}`}
      onMouseEnter={() => setOpen(true)}
      onMouseLeave={() => setOpen(false)}
      onClick={async () => {
        if (item.disabled) return;
        if (item.submenu) {
          setOpen((value) => !value);
          return;
        }
        onClose();
        await item.onClick?.();
      }}
    >
      <span>{item.label}</span>
      {item.submenu ? <span>›</span> : null}
      {item.submenu && open ? (
        <div className="ctx submenu">
          {item.submenu.map((child) => (
            <ContextRow key={child.label} item={child} onClose={onClose} />
          ))}
        </div>
      ) : null}
    </div>
  );
}

function ConvButton({
  active,
  name,
  preview,
  url,
  faces,
  unread,
  pinned,
  renaming,
  renameValue,
  onRenameChange,
  onRenameStart,
  onRenameSave,
  onRenameCancel,
  onClick,
  onContextMenu,
  onDragStart,
}: {
  active: boolean;
  name: string;
  preview: string;
  url?: string;
  faces?: { name: string; url?: string }[];
  unread?: boolean;
  pinned?: boolean;
  renaming?: boolean;
  renameValue?: string;
  onRenameChange?: (value: string) => void;
  onRenameStart?: () => void;
  onRenameSave?: (value: string) => void;
  onRenameCancel?: () => void;
  onClick: () => void;
  onContextMenu: (event: MouseEvent) => void;
  onDragStart: (event: DragEvent) => void;
}) {
  return (
    <button
      className={`conv${active ? " active" : ""}${unread ? " unread" : ""}`}
      draggable={!renaming}
      onClick={onClick}
      onContextMenu={onContextMenu}
      onDragStart={onDragStart}
    >
      {faces?.length ? <GroupAvatar faces={faces} /> : <Avatar name={name} url={url} />}
      <div className="meta">
        {renaming ? (
          <input
            className="bot-rename"
            autoFocus
            value={renameValue || ""}
            onClick={(event) => event.stopPropagation()}
            onChange={(e) => onRenameChange?.(e.target.value)}
            onBlur={(e) => onRenameSave?.(e.target.value)}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.key === "Enter") onRenameSave?.((e.target as HTMLInputElement).value);
              if (e.key === "Escape") onRenameCancel?.();
            }}
          />
        ) : (
          <div
            className="name"
            title={onRenameStart ? "双击修改名称" : undefined}
            onDoubleClick={(event) => {
              if (!onRenameStart) return;
              event.preventDefault();
              event.stopPropagation();
              onRenameStart();
            }}
          >
            {pinned ? `📌 ${name}` : name}
          </div>
        )}
        <div className="preview">{stripMarkdownForPreview(stripInjectedMemoryContext(preview)) || "开始对话"}</div>
      </div>
      {unread ? <span className="unread-dot" /> : null}
    </button>
  );
}
