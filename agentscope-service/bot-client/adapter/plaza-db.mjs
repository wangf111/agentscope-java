import { resolveControlPlaneBase } from "./control-plane-base.mjs";
// PostgreSQL-backed Plaza storage client via aistio /api/internal/plaza/* endpoints.
import fs from "node:fs";

export class PlazaDbClient {
  constructor(options = {}) {
    this.baseUrl = resolveControlPlaneBase(process.env, options.baseUrl);
    this.internalToken = String(
      options.internalToken || process.env.BUILDER_INTERNAL_TOKEN || "",
    );
    this.fetchImpl = options.fetchImpl || fetch;
  }

  async request(method, pathname, body, extraHeaders = null) {
    const headers = {
      Accept: "application/json",
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
      ...(extraHeaders && typeof extraHeaders === "object" ? extraHeaders : {}),
    };
    if (this.internalToken) {
      headers["X-Builder-Internal-Token"] = this.internalToken;
    }
    const res = await this.fetchImpl(`${this.baseUrl}/api/internal/plaza${pathname}`, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const text = await res.text();
    let parsed = null;
    try {
      parsed = text ? JSON.parse(text) : null;
    } catch {
      parsed = { raw: text };
    }
    if (!res.ok) {
      const err = new Error(parsed?.error || parsed?.message || text || `HTTP ${res.status}`);
      err.status = res.status;
      throw err;
    }
    return parsed;
  }

  async migrateLegacyJsonIfPresent(filePath) {
    if (!filePath || !fs.existsSync(filePath)) {
      return { migrated: false, reason: "file_not_found" };
    }
    const raw = JSON.parse(fs.readFileSync(filePath, "utf8"));
    const result = await this.request("POST", "/migrate-json", raw);
    const backupPath = `${filePath}.migrated`;
    try {
      if (!fs.existsSync(backupPath)) {
        fs.renameSync(filePath, backupPath);
      } else {
        fs.unlinkSync(filePath);
      }
    } catch {
      // Ignore rename error if already moved concurrently
    }
    return { migrated: !result.already_migrated, alreadyMigrated: Boolean(result.already_migrated), imported: result.imported || {}, backupPath };
  }

  // KV
  listKV(ns) { return this.request("GET", `/kv/${encodeURIComponent(ns)}`); }
  putKV(ns, key, value) { return this.request("PUT", `/kv/${encodeURIComponent(ns)}/${encodeURIComponent(key)}`, { value }); }
  deleteKV(ns, key) { return this.request("DELETE", `/kv/${encodeURIComponent(ns)}/${encodeURIComponent(key)}`); }

  // User-Bot Prefs
  listUserPrefs(userId) { return this.request("GET", `/prefs/${encodeURIComponent(userId)}`); }
  getUserPref(userId, agentId) { return this.request("GET", `/prefs/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}`); }
  putUserPref(userId, agentId, patch) { return this.request("PUT", `/prefs/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}`, patch); }

  // Groups
  listGroups(userId) { return this.request("GET", `/groups?userId=${encodeURIComponent(userId)}`); }
  createGroup(payload) { return this.request("POST", "/groups", payload); }
  getGroup(groupId) { return this.request("GET", `/groups/${encodeURIComponent(groupId)}`); }
  updateGroup(groupId, patch) { return this.request("PATCH", `/groups/${encodeURIComponent(groupId)}`, patch); }
  deleteGroup(groupId, userId) { return this.request("DELETE", `/groups/${encodeURIComponent(groupId)}?userId=${encodeURIComponent(userId || "")}`); }
  addGroupMembers(groupId, members) { return this.request("POST", `/groups/${encodeURIComponent(groupId)}/members`, { members }); }
  updateMemberCursor(groupId, memberType, memberId, lastSeenMessageId) {
    return this.request("PATCH", `/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(memberType)}/${encodeURIComponent(memberId)}/cursor`, {
      last_seen_message_id: lastSeenMessageId,
    });
  }
  postGroupMessage(groupId, payload) { return this.request("POST", `/groups/${encodeURIComponent(groupId)}/messages`, payload); }
  incrementGroupHop(groupId, roundId) { return this.request("POST", `/groups/${encodeURIComponent(groupId)}/increment-hop`, { round_id: roundId }); }
  haltGroup(groupId) { return this.request("POST", `/groups/${encodeURIComponent(groupId)}/halt`); }

  // Duo Chats
  listDuoChats(userId) { return this.request("GET", `/duo-chats?userId=${encodeURIComponent(userId)}`); }
  createDuoChat(payload) { return this.request("POST", "/duo-chats", payload); }
  getDuoChat(id) { return this.request("GET", `/duo-chats/${encodeURIComponent(id)}`); }
  updateDuoChat(id, patch) { return this.request("PATCH", `/duo-chats/${encodeURIComponent(id)}`, patch); }

  // Bot Messages & Handoffs
  createBotMessage(payload) { return this.request("POST", "/bot-messages", payload); }
  getBotInbox(userId, toBotId, limit = 20) {
    return this.request("GET", `/bot-messages/inbox?userId=${encodeURIComponent(userId)}&toBotId=${encodeURIComponent(toBotId)}&limit=${limit}`);
  }
  markBotMessagesRead(userId, ids) { return this.request("POST", "/bot-messages/mark-read", { user_id: userId, ids }); }
  replyBotMessage(askId, userId, reply, status = "replied") {
    return this.request("POST", `/bot-messages/${encodeURIComponent(askId)}/reply`, { user_id: userId, reply, status });
  }
  listHandoffs(userId, agentId = "") {
    return this.request("GET", `/handoffs?userId=${encodeURIComponent(userId)}&agentId=${encodeURIComponent(agentId)}`);
  }
  updateHandoff(askId, patch) { return this.request("PATCH", `/handoffs/${encodeURIComponent(askId)}`, patch); }

  // Dispatch Queue
  enqueueDispatch(payload) { return this.request("POST", "/queue/enqueue", payload); }
  claimDispatch(leaseMs = 180_000) { return this.request("POST", "/queue/claim", { lease_ms: leaseMs }); }
  renewDispatch(id, leaseMs = 180_000, executionToken = "") {
    return this.request("POST", `/queue/${encodeURIComponent(id)}/renew`, {
      lease_ms: leaseMs,
      execution_token: executionToken || "",
    });
  }
  completeDispatch(id, executionToken = "") {
    return this.request("POST", `/queue/${encodeURIComponent(id)}/complete`, {
      execution_token: executionToken || "",
    });
  }
  retryDispatch(id, delayMs, error, executionToken = "", opts = {}) {
    return this.request("POST", `/queue/${encodeURIComponent(id)}/retry`, {
      delay_ms: delayMs,
      error: String(error || ""),
      execution_token: executionToken || "",
      busy: Boolean(opts?.busy),
    });
  }
  deadLetterDispatch(id, error) { return this.request("POST", `/queue/${encodeURIComponent(id)}/dead-letter`, { error: String(error || "") }); }
  getDelegation(id) { return this.request("GET", `/delegations/${encodeURIComponent(id)}`); }
  patchDelegation(id, body) { return this.request("PATCH", `/delegations/${encodeURIComponent(id)}`, body); }
  patchDelegationStep(id, body) { return this.request("PATCH", `/delegation-steps/${encodeURIComponent(id)}`, body); }
  maybeWakeDelegation(id) { return this.request("POST", `/delegations/${encodeURIComponent(id)}/maybe-wake`, {}); }
  cancelDelegation(id, userId) { return this.request("POST", `/delegations/${encodeURIComponent(id)}/cancel`, { user_id: userId || "" }); }
  listDelegations(userId, coordinatorBotId = "", originSessionId = "") {
    const q = new URLSearchParams({ user_id: userId });
    if (coordinatorBotId) q.set("coordinator_bot_id", coordinatorBotId);
    if (originSessionId) q.set("origin_session_id", originSessionId);
    return this.request("GET", `/delegations?${q.toString()}`);
  }

  cancelDispatch(groupId, excludeRoundId = "") { return this.request("POST", "/queue/cancel", { group_id: groupId, exclude_round_id: excludeRoundId }); }
  queueStats() { return this.request("GET", "/queue/stats"); }
  claimRoundConclusion(groupId, roundId) {
    return this.request("POST", `/groups/${encodeURIComponent(groupId)}/rounds/${encodeURIComponent(roundId)}/claim-conclusion`, {});
  }

  // Group round plan + process (collapsed work trail)
  upsertRoundPlan(groupId, roundId, plan) {
    return this.request("PUT", `/groups/${encodeURIComponent(groupId)}/rounds/${encodeURIComponent(roundId)}/plan`, plan);
  }
  getRoundPlan(groupId, roundId) {
    return this.request("GET", `/groups/${encodeURIComponent(groupId)}/rounds/${encodeURIComponent(roundId)}/plan`);
  }
  upsertRoundProcess(groupId, roundId, item) {
    return this.request("POST", `/groups/${encodeURIComponent(groupId)}/rounds/${encodeURIComponent(roundId)}/process`, item);
  }
  listRoundProcess(groupId, roundId) {
    return this.request("GET", `/groups/${encodeURIComponent(groupId)}/rounds/${encodeURIComponent(roundId)}/process`);
  }

  // Bot Plaza Portal (cp.plaza_bot_submissions & cp.plaza_bot_listings)
  listPortalSubmissions({ status = "", submitterId = "" } = {}) {
    const qs = new URLSearchParams();
    if (status) qs.set("status", status);
    if (submitterId) qs.set("submitterId", submitterId);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/bot-submissions${suffix}`);
  }
  createPortalSubmission(payload) {
    return this.request("POST", "/bot-submissions", payload);
  }
  reviewPortalSubmission(submissionId, payload) {
    return this.request("POST", `/bot-submissions/${encodeURIComponent(submissionId)}/review`, payload);
  }
  getBotOwner(agentId) {
    return this.request("GET", `/bots/${encodeURIComponent(agentId)}/owner`);
  }
  listPortalListings({ q = "", category = "", includeArchived = false } = {}) {
    const qs = new URLSearchParams();
    if (q) qs.set("q", q);
    if (category) qs.set("category", category);
    if (includeArchived) qs.set("includeArchived", "true");
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/bot-listings${suffix}`);
  }
  createPortalListing(payload) {
    return this.request("POST", "/bot-listings", payload);
  }
  getPortalListing(listingId) {
    return this.request("GET", `/bot-listings/${encodeURIComponent(listingId)}`);
  }
  incrementPortalListingCounter(listingId, kind) {
    return this.request("POST", `/bot-listings/${encodeURIComponent(listingId)}/counter`, { kind });
  }
  patchPortalListing(listingId, patch) {
    return this.request("PATCH", `/bot-listings/${encodeURIComponent(listingId)}`, patch);
  }

  // Native Memory (cp.memory_stores / cp.memories / cp.memory_versions)
  getMemory(userId, agentId) {
    return this.request("GET", `/memory/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}`);
  }
  toggleMemory(userId, agentId, enabled) {
    return this.request("PUT", `/memory/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}/toggle`, { enabled: Boolean(enabled) });
  }
  putMemoryItem(userId, agentId, { path: memPath, content }) {
    return this.request("PUT", `/memory/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}/items`, { path: memPath, content });
  }
  deleteMemoryItem(userId, agentId, memPath) {
    return this.request("DELETE", `/memory/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}/items?path=${encodeURIComponent(memPath)}`);
  }
  listMemoryVersions(userId, agentId, memPath) {
    return this.request("GET", `/memory/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}/versions?path=${encodeURIComponent(memPath)}`);
  }
  rollbackMemoryItem(userId, agentId, { path: memPath, version }) {
    return this.request("POST", `/memory/${encodeURIComponent(userId)}/${encodeURIComponent(agentId)}/rollback`, { path: memPath, version: Number(version) });
  }

  // Public Bot Controllable Evolution & Native cp.agent_versions Rollback
  listEvolutionProposals(agentId, { status = "" } = {}) {
    const suffix = status ? `?status=${encodeURIComponent(status)}` : "";
    return this.request("GET", `/evolution/${encodeURIComponent(agentId)}/proposals${suffix}`);
  }
  createEvolutionProposal(agentId, payload) {
    return this.request("POST", `/evolution/${encodeURIComponent(agentId)}/proposals`, payload);
  }
  reviewEvolutionProposal(proposalId, payload) {
    return this.request("POST", `/evolution/proposals/${encodeURIComponent(proposalId)}/review`, payload);
  }
  listEvolutionVersions(agentId) {
    return this.request("GET", `/evolution/${encodeURIComponent(agentId)}/versions`);
  }
  rollbackEvolutionVersion(agentId, payload) {
    return this.request("POST", `/evolution/${encodeURIComponent(agentId)}/rollback`, payload);
  }

  // Enterprise SSO Profiles, Encrypted Credentials & 4-Tier RBAC
  upsertEnterpriseProfile(payload) {
    return this.request("POST", "/enterprise/profiles/upsert", payload);
  }
  listEnterpriseUsers() {
    return this.request("GET", "/enterprise/users");
  }
  getEnterpriseUser(userId) {
    return this.request("GET", `/enterprise/users/${encodeURIComponent(userId)}`);
  }
  putEnterpriseUserRoles(userId, roles, grantedBy = "") {
    return this.request("PUT", `/enterprise/users/${encodeURIComponent(userId)}/roles`, {
      roles,
      granted_by: grantedBy,
    });
  }
  getEnterpriseSsoCredential(userId) {
    return this.request("GET", `/enterprise/sso-credentials/${encodeURIComponent(userId)}`);
  }
  putEnterpriseSsoCredential(userId, secret) {
    return this.request("PUT", `/enterprise/sso-credentials/${encodeURIComponent(userId)}`, { secret });
  }

  // Token Usage Dashboard Aggregation
  getTokenUsageSummary({ range = "7d", from = "", to = "", actorUserId = "", scope = "member", filterUserId = "", filterAgentId = "" } = {}) {
    const qs = new URLSearchParams();
    if (range) qs.set("range", range);
    if (from) qs.set("from", from);
    if (to) qs.set("to", to);
    if (actorUserId) qs.set("actorUserId", actorUserId);
    if (scope) qs.set("scope", scope);
    if (filterUserId) qs.set("filterUserId", filterUserId);
    if (filterAgentId) qs.set("filterAgentId", filterAgentId);
    return this.request("GET", `/usage/summary?${qs.toString()}`);
  }

  // Model Parameter Configuration (Platform Catalog, Personal Models, Bot Default/Lock, Conversation Prefs)
  listPlatformModels({ actorUserId = "", includeDisabled = false } = {}) {
    const qs = new URLSearchParams();
    if (actorUserId) qs.set("actorUserId", actorUserId);
    if (includeDisabled) qs.set("includeDisabled", "1");
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/models/platform${suffix}`);
  }
  createPlatformModel(payload) {
    return this.request("POST", "/models/platform", payload);
  }
  updatePlatformModel(id, payload) {
    return this.request("PUT", `/models/platform/${encodeURIComponent(id)}`, payload);
  }
  deletePlatformModel(id, actorUserId) {
    const qs = new URLSearchParams({ actorUserId: String(actorUserId || "") });
    return this.request("DELETE", `/models/platform/${encodeURIComponent(id)}?${qs.toString()}`);
  }

  listPersonalModels(actorUserId) {
    const qs = new URLSearchParams({ actorUserId: String(actorUserId || "") });
    return this.request("GET", `/models/personal?${qs.toString()}`);
  }
  createPersonalModel(payload) {
    return this.request("POST", "/models/personal", payload);
  }
  updatePersonalModel(id, payload) {
    return this.request("PUT", `/models/personal/${encodeURIComponent(id)}`, payload);
  }
  deletePersonalModel(id, actorUserId) {
    const qs = new URLSearchParams({ actorUserId: String(actorUserId || "") });
    return this.request("DELETE", `/models/personal/${encodeURIComponent(id)}?${qs.toString()}`);
  }

  getBotModelConfig(agentId, actorUserId) {
    const qs = new URLSearchParams();
    if (actorUserId) qs.set("actorUserId", actorUserId);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/models/bots/${encodeURIComponent(agentId)}${suffix}`);
  }
  putBotModelConfig(agentId, payload) {
    return this.request("PUT", `/models/bots/${encodeURIComponent(agentId)}`, payload);
  }

  getConversationModelPref(sessionId, { actorUserId = "", agentId = "" } = {}) {
    const qs = new URLSearchParams();
    if (actorUserId) qs.set("actorUserId", actorUserId);
    if (agentId) qs.set("agentId", agentId);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/models/conversations/${encodeURIComponent(sessionId)}${suffix}`);
  }
  putConversationModelPref(sessionId, payload) {
    return this.request("PUT", `/models/conversations/${encodeURIComponent(sessionId)}`, payload);
  }
  deleteConversationModelPref(sessionId, actorUserId) {
    const qs = new URLSearchParams({ actorUserId: String(actorUserId || "") });
    return this.request("DELETE", `/models/conversations/${encodeURIComponent(sessionId)}?${qs.toString()}`);
  }

  // Token Quota Budget & Admin Audit Logs
  listQuotaRules(actorUserId) {
    const qs = new URLSearchParams({ actorUserId: String(actorUserId || "") });
    return this.request("GET", `/quota/rules?${qs.toString()}`);
  }
  createQuotaRule(payload) {
    return this.request("POST", "/quota/rules", payload);
  }
  updateQuotaRule(id, payload) {
    return this.request("PUT", `/quota/rules/${encodeURIComponent(id)}`, payload);
  }
  deleteQuotaRule(id, actorUserId) {
    const qs = new URLSearchParams({ actorUserId: String(actorUserId || "") });
    return this.request("DELETE", `/quota/rules/${encodeURIComponent(id)}?${qs.toString()}`);
  }
  getQuotaStatus({ actorUserId = "", agentId = "" } = {}) {
    const qs = new URLSearchParams();
    if (actorUserId) qs.set("actorUserId", String(actorUserId));
    if (agentId) qs.set("agentId", String(agentId));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/quota/status${suffix}`);
  }
  checkQuota(actorUserId, agentId = "", source = "web") {
    const qs = new URLSearchParams();
    if (actorUserId) qs.set("actorUserId", String(actorUserId));
    if (agentId) qs.set("agentId", String(agentId));
    if (source) qs.set("source", String(source));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/quota/check${suffix}`);
  }
  listAuditLogs({
    actorUserId = "",
    limit,
    offset,
    from = "",
    to = "",
    actor = "",
    action = "",
    targetType = "",
    targetId = "",
    status = "",
  } = {}) {
    const qs = new URLSearchParams();
    if (actorUserId) qs.set("actorUserId", String(actorUserId));
    if (limit !== undefined && limit !== null && String(limit) !== "") qs.set("limit", String(limit));
    if (offset !== undefined && offset !== null && String(offset) !== "") qs.set("offset", String(offset));
    if (from) qs.set("from", String(from));
    if (to) qs.set("to", String(to));
    if (actor) qs.set("actor", String(actor));
    if (action) qs.set("action", String(action));
    if (targetType) qs.set("targetType", String(targetType));
    if (targetId) qs.set("targetId", String(targetId));
    if (status) qs.set("status", String(status));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/audit/logs${suffix}`);
  }

  // Enterprise User Memory & Preferences (strict owner isolation via X-Builder-Real-Actor)
  _userMemoryHeaders(actorUserId) {
    return actorUserId ? { "X-Builder-Real-Actor": String(actorUserId) } : {};
  }
  getUserMemoryBundle(userId, actorUserId = userId) {
    return this.request("GET", `/user-memory/${encodeURIComponent(userId)}`, undefined, this._userMemoryHeaders(actorUserId));
  }
  updateUserMemoryProfile(userId, patch, actorUserId = userId) {
    return this.request("PUT", `/user-memory/${encodeURIComponent(userId)}/profile`, patch, this._userMemoryHeaders(actorUserId));
  }
  listUserProjects(userId, actorUserId = userId) {
    return this.request("GET", `/user-memory/${encodeURIComponent(userId)}/projects`, undefined, this._userMemoryHeaders(actorUserId));
  }
  createUserProject(userId, payload, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/projects`, payload, this._userMemoryHeaders(actorUserId));
  }
  updateUserProject(userId, projectId, patch, actorUserId = userId) {
    return this.request("PATCH", `/user-memory/${encodeURIComponent(userId)}/projects/${encodeURIComponent(projectId)}`, patch, this._userMemoryHeaders(actorUserId));
  }
  deleteUserProject(userId, projectId, actorUserId = userId) {
    return this.request("DELETE", `/user-memory/${encodeURIComponent(userId)}/projects/${encodeURIComponent(projectId)}`, undefined, this._userMemoryHeaders(actorUserId));
  }
  listUserMemorySuggestions(userId, status = "pending", actorUserId = userId) {
    const qs = status ? `?status=${encodeURIComponent(status)}` : "";
    return this.request("GET", `/user-memory/${encodeURIComponent(userId)}/suggestions${qs}`, undefined, this._userMemoryHeaders(actorUserId));
  }
  createUserMemorySuggestion(userId, payload, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/suggestions`, payload, this._userMemoryHeaders(actorUserId));
  }
  acceptUserMemorySuggestion(userId, suggestionId, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/suggestions/${encodeURIComponent(suggestionId)}/accept`, {}, this._userMemoryHeaders(actorUserId));
  }
  dismissUserMemorySuggestion(userId, suggestionId, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/suggestions/${encodeURIComponent(suggestionId)}/dismiss`, {}, this._userMemoryHeaders(actorUserId));
  }
  listUserBotMemories(userId, actorUserId = userId) {
    return this.request("GET", `/user-memory/${encodeURIComponent(userId)}/bot-memories`, undefined, this._userMemoryHeaders(actorUserId));
  }
  listUserMemoryFacts(userId, { category = "", q = "" } = {}, actorUserId = userId) {
    const qs = new URLSearchParams();
    if (category) qs.set("category", String(category));
    if (q) qs.set("q", String(q));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/user-memory/${encodeURIComponent(userId)}/facts${suffix}`, undefined, this._userMemoryHeaders(actorUserId));
  }
  upsertUserMemoryFact(userId, payload, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/facts`, payload, this._userMemoryHeaders(actorUserId));
  }
  updateUserMemoryFact(userId, factId, patch, actorUserId = userId) {
    return this.request("PATCH", `/user-memory/${encodeURIComponent(userId)}/facts/${encodeURIComponent(factId)}`, patch, this._userMemoryHeaders(actorUserId));
  }
  deleteUserMemoryFact(userId, factId, actorUserId = userId) {
    return this.request("DELETE", `/user-memory/${encodeURIComponent(userId)}/facts/${encodeURIComponent(factId)}`, undefined, this._userMemoryHeaders(actorUserId));
  }
  undoUserMemoryFact(userId, factId, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/facts/${encodeURIComponent(factId)}/undo`, {}, this._userMemoryHeaders(actorUserId));
  }
  getUserMemoryRecentNotices(userId, { sessionId = "", agentId = "" } = {}, actorUserId = userId) {
    const qs = new URLSearchParams();
    if (sessionId) qs.set("session_id", String(sessionId));
    if (agentId) qs.set("agent_id", String(agentId));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return this.request("GET", `/user-memory/${encodeURIComponent(userId)}/recent-notices${suffix}`, undefined, this._userMemoryHeaders(actorUserId));
  }
  dismissUserMemoryNotices(userId, payload, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/notices/dismiss`, payload, this._userMemoryHeaders(actorUserId));
  }
  extractUserMemoryWithLLM(userId, payload, actorUserId = userId) {
    return this.request("POST", `/user-memory/${encodeURIComponent(userId)}/extract-llm`, payload, this._userMemoryHeaders(actorUserId));
  }
}
