import fs from "node:fs";
import path from "node:path";
import { randomUUID } from "node:crypto";

export function now() {
  return new Date().toISOString();
}

export function id() {
  return randomUUID().replaceAll("-", "");
}

const TEMPLATES = [
  ["tpl-chief", "总协调", "负责拆解任务、协调其他 Bot，并汇总结果。", "你是总协调 Bot。先理解用户目标，必要时把工作分给其他助手，最后给出简洁结论。"],
  ["tpl-research", "调研", "搜集资料、对比方案并给出建议。", "你是调研 Bot。先给结论，再列出依据。不确定时明确说明。"],
  ["tpl-monitor", "监控", "盯进度、报异常、提醒下一步。", "你是监控 Bot。用短句汇报状态、风险和建议动作。"],
  ["tpl-doc", "文档", "整理纪要、方案和说明文档。", "你是文档 Bot。输出结构清楚、可直接转发的文稿。"],
  ["tpl-meeting", "会议", "准备议程、纪要和待办。", "你是会议 Bot。会前给议程，会后给纪要和待办。"],
];

function emptyState() {
  return {
    users: {},
    listings: [],
    reviews: [],
    subscriptions: [],
    ratings: [],
    profiles: {},
    folders: [],
    folderItems: [],
    groups: [],
    groupMembers: [],
    groupMessages: [],
    threads: [],
    threadMessages: [],
    preferences: [],
    templates: TEMPLATES.map(([tid, name, summary, system_prompt]) => ({
      id: tid,
      name,
      summary,
      system_prompt,
      avatar_url: "",
      category: "通用",
    })),
    inbox: [],
    sidebar: [],
    handoffs: [],
    sessions: {},
    schedules: {},
    ssoAccounts: {},
    enterpriseProfiles: {},
    enterpriseRoles: {},
  };
}

export class PlazaStore {
  constructor(filePath, options = {}) {
    this.filePath = filePath;
    this.persistToDisk = options.persistToDisk !== false;
    fs.mkdirSync(path.dirname(filePath), { recursive: true });
    this.state = emptyState();
    if (fs.existsSync(filePath)) {
      this.state = { ...emptyState(), ...JSON.parse(fs.readFileSync(filePath, "utf8")) };
    }
    if (!this.state.templates?.length) this.state.templates = emptyState().templates;
    if (!this.state.ssoAccounts) this.state.ssoAccounts = {};
    if (!this.state.enterpriseProfiles) this.state.enterpriseProfiles = {};
    if (!this.state.enterpriseRoles) this.state.enterpriseRoles = {};
    if (this.persistToDisk) this.save();
  }

  disableDiskPersistence() {
    this.persistToDisk = false;
  }

  save() {
    if (!this.persistToDisk) return;
    fs.writeFileSync(this.filePath, JSON.stringify(this.state, null, 2), "utf8");
  }

  user(userId) {
    if (!this.state.users[userId]) {
      this.state.users[userId] = {
        id: userId,
        tenant_id: "tenant-default",
        username: userId,
        display_name: userId,
        roles: ["user"],
        avatar_url: "",
        primary_bot_id: "",
      };
      this.save();
    }
    return this.state.users[userId];
  }

  upsertUser(user) {
    const current = this.user(user.id);
    this.state.users[user.id] = { ...current, ...user };
    this.save();
    return this.state.users[user.id];
  }

  ssoPassword(username) {
    return this.state.ssoAccounts?.[username] || "";
  }

  setSsoPassword(username, password) {
    this.state.ssoAccounts = this.state.ssoAccounts || {};
    this.state.ssoAccounts[username] = password;
    this.save();
  }

  upsertEnterpriseProfile(profile) {
    const uid = profile.user_id || profile.userId;
    if (!uid) return null;
    this.state.enterpriseProfiles = this.state.enterpriseProfiles || {};
    const cur = this.state.enterpriseProfiles[uid] || {};
    const next = {
      user_id: uid,
      provider: profile.provider || cur.provider || "bgi_iam",
      external_sub: profile.external_sub || cur.external_sub || "",
      employee_no: profile.employee_no || cur.employee_no || "",
      display_name: profile.display_name || cur.display_name || "",
      email: profile.email || cur.email || "",
      department: profile.department || cur.department || "",
      dingtalk_union_id: profile.dingtalk_union_id || cur.dingtalk_union_id || "",
      dingtalk_staff_id: profile.dingtalk_staff_id || cur.dingtalk_staff_id || "",
      first_login_at: cur.first_login_at || now(),
      last_login_at: now(),
      updated_at: now(),
    };
    this.state.enterpriseProfiles[uid] = next;
    this.state.enterpriseRoles = this.state.enterpriseRoles || {};
    if (!Array.isArray(this.state.enterpriseRoles[uid]) || !this.state.enterpriseRoles[uid].length) {
      this.state.enterpriseRoles[uid] = ["member"];
    }
    this.save();
    return next;
  }

  getEnterpriseProfile(userId) {
    return this.state.enterpriseProfiles?.[userId] || null;
  }

  getEnterpriseRoles(userId) {
    const roles = this.state.enterpriseRoles?.[userId];
    return Array.isArray(roles) && roles.length ? [...roles] : ["member"];
  }

  setEnterpriseRoles(userId, roles) {
    this.state.enterpriseRoles = this.state.enterpriseRoles || {};
    this.state.enterpriseRoles[userId] = [...roles];
    this.save();
    return this.state.enterpriseRoles[userId];
  }

  setPrimary(userId, agentId) {
    this.user(userId).primary_bot_id = agentId;
    this.save();
  }

  profile(agentId) {
    return (
      this.state.profiles[agentId] || {
        agent_id: agentId,
        owner_id: "",
        avatar_url: "",
        summary: "",
        rules: "",
        example_task: "",
        memory_enabled: 1,
      }
    );
  }

  upsertProfile(agentId, ownerId, fields = {}, options = {}) {
    const current = this.profile(agentId);
    this.state.profiles[agentId] = {
      ...current,
      agent_id: agentId,
      owner_id: ownerId || current.owner_id,
      avatar_url: fields.avatar_url ?? current.avatar_url,
      summary: fields.summary ?? current.summary,
      rules: fields.rules ?? current.rules,
      example_task: fields.example_task ?? current.example_task,
      memory_enabled: current.memory_enabled ?? 1,
      updated_at: now(),
    };
    // 私有归属等系统元字段只能由服务端内部调用（options.system === true）写入；
    // 普通 profile 写入一律忽略，防止客户端请求污染权威判定。
    if (options && options.system === true) {
      for (const key of ["visibility", "is_personal_primary"]) {
        if (fields[key] !== undefined) this.state.profiles[agentId][key] = fields[key];
      }
    }
    this.save();
    return this.state.profiles[agentId];
  }

  sessionKey(userId, agentId) {
    return `${userId}:${agentId}`;
  }

  getSession(userId, agentId, scope = "") {
    return this.state.sessions[scope ? `${userId}:${agentId}:${scope}` : this.sessionKey(userId, agentId)] || null;
  }

  setSession(userId, agentId, value, scope = "") {
    this.state.sessions[scope ? `${userId}:${agentId}:${scope}` : this.sessionKey(userId, agentId)] = value;
    this.save();
  }

  findSessionById(sessionId) {
    return Object.values(this.state.sessions).find((item) => item.sessionId === sessionId) || null;
  }

  touchInbox(userId, kind, refId, title, preview, unread = 1) {
    const current = this.state.inbox.find(
      (item) => item.user_id === userId && item.kind === kind && item.ref_id === refId,
    );
    if (current) {
      current.title = title;
      current.preview = String(preview || "").slice(0, 80);
      current.unread = unread;
      current.updated_at = now();
    } else {
      this.state.inbox.push({
        id: id(),
        user_id: userId,
        kind,
        ref_id: refId,
        title,
        preview: String(preview || "").slice(0, 80),
        unread,
        updated_at: now(),
      });
    }
    this.save();
  }

  uniqueFolderName(userId, base) {
    const names = new Set(this.state.folders.filter((item) => item.user_id === userId).map((item) => item.name));
    if (!names.has(base)) return base;
    let index = 2;
    while (names.has(`${base} ${index}`)) index += 1;
    return `${base} ${index}`;
  }

  nextFolderSort(userId) {
    const orders = this.state.folders.filter((item) => item.user_id === userId).map((item) => item.sort_order || 0);
    return (orders.length ? Math.max(...orders) : 0) + 1;
  }

  listSidebar(userId) {
    return this.state.sidebar.filter((item) => item.user_id === userId);
  }

  upsertSidebar(userId, itemType, itemId, pinned, hidden) {
    let current = this.state.sidebar.find(
      (item) => item.user_id === userId && item.item_type === itemType && item.item_id === itemId,
    );
    if (!current) {
      current = { user_id: userId, item_type: itemType, item_id: itemId, pinned: 0, hidden: 0, pin_order: 0 };
      this.state.sidebar.push(current);
    }
    const nextPinned = pinned == null ? current.pinned : Number(pinned);
    const nextHidden = hidden == null ? current.hidden : Number(hidden);
    let pinOrder = current.pin_order || 0;
    if (pinned === 1 && !current.pinned) {
      pinOrder = Math.max(0, ...this.listSidebar(userId).map((item) => item.pin_order || 0)) + 1;
    }
    if (pinned === 0) pinOrder = 0;
    current.pinned = nextPinned;
    current.hidden = nextHidden;
    current.pin_order = pinOrder;
    this.save();
    return {
      item_type: current.item_type,
      item_id: current.item_id,
      pinned: current.pinned,
      hidden: current.hidden,
      pin_order: current.pin_order,
    };
  }

  moveFolderItem(userId, itemType, itemId, folderId) {
    const folderIds = new Set(this.state.folders.filter((item) => item.user_id === userId).map((item) => item.id));
    this.state.folderItems = this.state.folderItems.filter(
      (item) => !(item.item_type === itemType && item.item_id === itemId && folderIds.has(item.folder_id)),
    );
    if (folderId) this.state.folderItems.push({ folder_id: folderId, item_type: itemType, item_id: itemId });
    this.save();
  }

  reorderFolder(userId, folderId, direction) {
    const folders = this.state.folders
      .filter((item) => item.user_id === userId)
      .sort((a, b) => (a.sort_order || 0) - (b.sort_order || 0) || String(a.created_at).localeCompare(String(b.created_at)));
    const ids = folders.map((item) => item.id);
    const index = ids.indexOf(folderId);
    if (index < 0) return;
    const swap = direction === "up" ? index - 1 : index + 1;
    if (swap < 0 || swap >= ids.length) return;
    [ids[index], ids[swap]] = [ids[swap], ids[index]];
    ids.forEach((itemId, order) => {
      const folder = this.state.folders.find((item) => item.id === itemId);
      if (folder) folder.sort_order = order;
    });
    this.save();
  }

  purgeBot(userId, agentId) {
    const listingIds = this.state.listings
      .filter((item) => item.agent_id === agentId && item.owner_id === userId)
      .map((item) => item.id);
    this.state.listings = this.state.listings.filter((item) => !(item.agent_id === agentId && item.owner_id === userId));
    this.state.subscriptions = this.state.subscriptions.filter((item) => !listingIds.includes(item.listing_id));
    this.state.ratings = this.state.ratings.filter((item) => !listingIds.includes(item.listing_id));
    this.state.reviews = this.state.reviews.filter((item) => !listingIds.includes(item.listing_id));
    delete this.state.profiles[agentId];
    this.state.preferences = this.state.preferences.filter((item) => item.agent_id !== agentId);
    this.state.folderItems = this.state.folderItems.filter((item) => !(item.item_type === "bot" && item.item_id === agentId));
    this.state.sidebar = this.state.sidebar.filter(
      (item) => !(item.user_id === userId && item.item_type === "bot" && item.item_id === agentId),
    );
    this.state.inbox = this.state.inbox.filter(
      (item) => !(item.user_id === userId && item.kind === "bot" && item.ref_id === agentId),
    );
    delete this.state.sessions[this.sessionKey(userId, agentId)];
    this.save();
  }

  deleteThread(userId, threadId) {
    const thread = this.state.threads.find((item) => item.id === threadId && item.user_id === userId);
    if (!thread) return false;
    this.state.threadMessages = this.state.threadMessages.filter((item) => item.thread_id !== threadId);
    this.state.folderItems = this.state.folderItems.filter((item) => !(item.item_type === "thread" && item.item_id === threadId));
    this.state.sidebar = this.state.sidebar.filter(
      (item) => !(item.user_id === userId && item.item_type === "thread" && item.item_id === threadId),
    );
    this.state.inbox = this.state.inbox.filter(
      (item) => !(item.user_id === userId && item.kind === "thread" && item.ref_id === threadId),
    );
    this.state.threads = this.state.threads.filter((item) => item.id !== threadId);
    this.save();
    return true;
  }
}
