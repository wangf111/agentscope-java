import {
  canReviewPortal,
  requireEnterpriseRole,
} from "./enterprise-rbac.mjs";
import {
  buildSanitizedBotPackage,
  extractMissingCredentialRequirements,
  safePackageFilename,
  validateBotPackage,
} from "./bot-package.mjs";
import {
  createAgent,
  getAgent,
  getAgentDefinition,
  listBotConnectors,
  listConnectorTemplates,
  patchAgentDefinition,
} from "./java.mjs";

function isPortalAdmin(user) {
  return canReviewPortal(user);
}

async function buildPackageFromAgent(user, agentId, overrides = {}) {
  const agent = await getAgent(user.token, agentId);
  let connectorBindings = [];
  let connectorTemplates = [];
  try {
    const res = await listBotConnectors(user.token, agentId);
    // java.mjs listBotConnectors returns { items, canManage }; tolerate a bare array too.
    connectorBindings = Array.isArray(res) ? res : (Array.isArray(res?.items) ? res.items : []);
  } catch {
    connectorBindings = [];
  }
  try {
    const tplRes = await listConnectorTemplates(user.token);
    connectorTemplates = Array.isArray(tplRes) ? tplRes : (Array.isArray(tplRes?.items) ? tplRes.items : []);
  } catch {
    connectorTemplates = [];
  }
  return buildSanitizedBotPackage({
    agent,
    connectorBindings,
    connectorTemplates,
    authorDisplay: user.display_name || user.username || user.id,
    category: overrides.category || "通用",
    version: overrides.version || "1.0.0",
    nameOverride: overrides.name || "",
    descriptionOverride: overrides.description || "",
  });
}

async function createAgentFromPackage(user, pkg, nameOverride = "") {
  const name = String(nameOverride || pkg.metadata.name || "导入的 Bot").trim();
  const description = String(pkg.metadata.description || "").trim();
  const system = String(pkg.config.system_prompt || `你是${name}。`).trim();

  const created = await createAgent(user.token, {
    name,
    description,
    system,
  });

  // Apply non-secret skills & sanitized MCP servers (zero headers/secrets carried over)
  const sanitizedMcp = (pkg.config.mcp_servers || [])
    .filter((srv) => srv && srv.url)
    .map((srv) => ({
      name: srv.name,
      url: srv.url,
      transport: srv.transport || "streamable_http",
    }));
  const skills = Array.isArray(pkg.config.skills) ? pkg.config.skills : [];

  if (sanitizedMcp.length > 0 || skills.length > 0) {
    try {
      const defBody = await getAgentDefinition(user.token, created.id);
      const def = defBody?.definition || defBody || {};
      await patchAgentDefinition(user.token, created.id, {
        ...def,
        name,
        description,
        system,
        mcpServers: sanitizedMcp,
        skills,
      });
    } catch {
      // Non-fatal: agent is already created with base prompt
    }
  }
  return created;
}

function sendAttachmentJson(res, filename, obj) {
  const payload = JSON.stringify(obj, null, 2);
  const encoded = encodeURIComponent(filename);
  res.writeHead(200, {
    "Content-Type": "application/json; charset=utf-8",
    "Content-Disposition": `attachment; filename="bot.agentscope-bot.json"; filename*=UTF-8''${encoded}`,
    "Cache-Control": "no-store",
  });
  res.end(payload);
}

/**
 * Handles all /bot-plaza/portal/* HTTP routes.
 * Returns true if the request was handled, false otherwise.
 */
export async function handleBotPortalRoute({
  req,
  res,
  url,
  pathname,
  method,
  user,
  plazaDb,
  json,
  fail,
  readJson,
  requireRole,
  assertVisibleBot,
}) {
  if (!pathname.startsWith("/bot-plaza/portal")) {
    return false;
  }
  if (!plazaDb) {
    fail(res, 503, "Bot 广场门户需要启用 PostgreSQL 控制面持久化");
    return true;
  }

  // 1. GET /bot-plaza/portal/listings
  if (method === "GET" && pathname === "/bot-plaza/portal/listings") {
    const q = url.searchParams.get("q") || "";
    const category = url.searchParams.get("category") || "";
    const includeArchived = isPortalAdmin(user) && url.searchParams.get("includeArchived") === "true";
    const data = await plazaDb.listPortalListings({ q, category, includeArchived });
    json(res, 200, { items: data.items || [] });
    return true;
  }

  // 2. GET /bot-plaza/portal/submissions
  if (method === "GET" && pathname === "/bot-plaza/portal/submissions") {
    const status = url.searchParams.get("status") || "";
    const admin = isPortalAdmin(user);
    const data = await plazaDb.listPortalSubmissions({
      status,
      submitterId: admin ? "" : user.id,
    });
    const items = data.items || [];
    let pendingCount = 0;
    if (admin) {
      if (!status) {
        pendingCount = items.filter((item) => item.status === "pending").length;
      } else {
        const pendingData = await plazaDb.listPortalSubmissions({ status: "pending" });
        pendingCount = (pendingData.items || []).length;
      }
    }
    json(res, 200, { items, pending_count: pendingCount, is_admin: admin });
    return true;
  }

  // 3. POST /bot-plaza/portal/preview-export
  if (method === "POST" && pathname === "/bot-plaza/portal/preview-export") {
    requireEnterpriseRole(user, "bot_admin", "admin");
    const body = await readJson(req);
    const agentId = String(body.agent_id || "").trim();
    if (!agentId) {
      fail(res, 400, "缺少 agent_id");
      return true;
    }
    await assertVisibleBot(user, agentId);
    const pkg = await buildPackageFromAgent(user, agentId, {
      category: body.category,
      version: body.version,
      name: body.name,
      description: body.description,
    });
    const validated = validateBotPackage(pkg);
    json(res, 200, {
      package_json: validated,
      missing_credentials: extractMissingCredentialRequirements(validated),
    });
    return true;
  }

  // 4. POST /bot-plaza/portal/submissions
  if (method === "POST" && pathname === "/bot-plaza/portal/submissions") {
    requireEnterpriseRole(user, "bot_admin", "admin");
    const body = await readJson(req);
    let pkg;
    const sourceAgentId = String(body.agent_id || body.source_agent_id || "").trim();
    if (sourceAgentId) {
      await assertVisibleBot(user, sourceAgentId);
      pkg = await buildPackageFromAgent(user, sourceAgentId, {
        category: body.category,
        version: body.version,
        name: body.name,
        description: body.description,
      });
    } else if (body.package_json) {
      pkg = validateBotPackage(body.package_json);
    } else {
      fail(res, 400, "请选择要提交的私有 Bot 或上传 .agentscope-bot.json 文件");
      return true;
    }

    const validated = validateBotPackage(pkg);
    const created = await plazaDb.createPortalSubmission({
      source_agent_id: sourceAgentId,
      submitter_id: user.id,
      submitter_name: user.display_name || user.username || user.id,
      name: String(body.name || validated.metadata.name).trim(),
      description: String(body.description ?? validated.metadata.description ?? "").trim(),
      category: String(body.category || validated.metadata.category || "通用").trim(),
      version: String(body.version || validated.metadata.version || "1.0.0").trim(),
      package_json: validated,
    });
    json(res, 201, created);
    return true;
  }

  // 5. POST /bot-plaza/portal/listings/direct (Admin direct publish)
  if (method === "POST" && pathname === "/bot-plaza/portal/listings/direct") {
    requireEnterpriseRole(user, "reviewer", "admin");
    const body = await readJson(req);
    let pkg;
    const sourceAgentId = String(body.agent_id || body.source_agent_id || "").trim();
    if (sourceAgentId) {
      await assertVisibleBot(user, sourceAgentId);
      pkg = await buildPackageFromAgent(user, sourceAgentId, {
        category: body.category,
        version: body.version,
        name: body.name,
        description: body.description,
      });
    } else if (body.package_json) {
      pkg = validateBotPackage(body.package_json);
    } else {
      fail(res, 400, "请选择 Bot 或提供合法的 .agentscope-bot.json");
      return true;
    }

    const validated = validateBotPackage(pkg);
    let publicAgentId = "";
    if (body.create_public_instance === true) {
      const pubAgent = await createAgentFromPackage(user, validated, body.name || validated.metadata.name);
      publicAgentId = pubAgent?.id || "";
    }

    const created = await plazaDb.createPortalListing({
      public_agent_id: publicAgentId,
      publisher_id: user.id,
      publisher_name: user.display_name || user.username || user.id,
      reviewer_id: user.id,
      name: String(body.name || validated.metadata.name).trim(),
      description: String(body.description ?? validated.metadata.description ?? "").trim(),
      category: String(body.category || validated.metadata.category || "通用").trim(),
      version: String(body.version || validated.metadata.version || "1.0.0").trim(),
      package_json: validated,
    });
    json(res, 201, created);
    return true;
  }

  // 6. POST /bot-plaza/portal/submissions/:id/review
  const reviewMatch = pathname.match(/^\/bot-plaza\/portal\/submissions\/([^/]+)\/review$/);
  if (method === "POST" && reviewMatch) {
    requireEnterpriseRole(user, "reviewer", "admin");
    const submissionId = decodeURIComponent(reviewMatch[1]);
    const body = await readJson(req);
    const decision = String(body.decision || "").trim().toLowerCase();
    const reason = String(body.reason || "").trim();
    const createPublicInstance = body.create_public_instance === true;

    if (decision !== "approve" && decision !== "reject") {
      fail(res, 400, "decision 必须为 approve 或 reject");
      return true;
    }
    if (decision === "reject" && !reason) {
      fail(res, 400, "驳回发布申请必须填写原因");
      return true;
    }

    let publicAgentId = "";
    if (decision === "approve" && createPublicInstance) {
      // Load submission package to create optional public Bot instance
      const listRes = await plazaDb.listPortalSubmissions({ status: "pending" });
      const target = (listRes.items || []).find((s) => s.submission_id === submissionId);
      if (target && target.package_json) {
        const validated = validateBotPackage(target.package_json);
        const pubAgent = await createAgentFromPackage(user, validated, target.name);
        publicAgentId = pubAgent?.id || "";
      }
    }

    const result = await plazaDb.reviewPortalSubmission(submissionId, {
      decision,
      reason,
      reviewer_id: user.id,
      public_agent_id: publicAgentId,
    });
    json(res, 200, result);
    return true;
  }

  // 7. GET /bot-plaza/portal/listings/:id/export
  const listingExportMatch = pathname.match(/^\/bot-plaza\/portal\/listings\/([^/]+)\/export$/);
  if (method === "GET" && listingExportMatch) {
    const listingId = decodeURIComponent(listingExportMatch[1]);
    const listing = await plazaDb.getPortalListing(listingId);
    const validated = validateBotPackage(listing.package_json);
    await plazaDb.incrementPortalListingCounter(listingId, "download").catch(() => undefined);
    sendAttachmentJson(res, safePackageFilename(listing.name || validated.metadata.name), validated);
    return true;
  }

  // 8. GET /bot-plaza/portal/bots/:agentId/export
  const botExportMatch = pathname.match(/^\/bot-plaza\/portal\/bots\/([^/]+)\/export$/);
  if (method === "GET" && botExportMatch) {
    const agentId = decodeURIComponent(botExportMatch[1]);
    await assertVisibleBot(user, agentId);
    const pkg = await buildPackageFromAgent(user, agentId);
    const validated = validateBotPackage(pkg);
    sendAttachmentJson(res, safePackageFilename(validated.metadata.name), validated);
    return true;
  }

  // 9. PATCH /bot-plaza/portal/listings/:id (Admin archive/update)
  const listingPatchMatch = pathname.match(/^\/bot-plaza\/portal\/listings\/([^/]+)$/);
  if (method === "PATCH" && listingPatchMatch) {
    requireEnterpriseRole(user, "reviewer", "admin");
    const listingId = decodeURIComponent(listingPatchMatch[1]);
    const body = await readJson(req);
    const updated = await plazaDb.patchPortalListing(listingId, body);
    json(res, 200, updated);
    return true;
  }

  // 10. POST /bot-plaza/portal/import
  if (method === "POST" && pathname === "/bot-plaza/portal/import") {
    const body = await readJson(req);
    const listingId = String(body.listing_id || "").trim();
    let rawPkg = body.package_json;
    if (listingId) {
      const listing = await plazaDb.getPortalListing(listingId);
      rawPkg = listing.package_json;
    }
    if (!rawPkg) {
      fail(res, 400, "请提供 listing_id 或 .agentscope-bot.json 内容");
      return true;
    }
    const validated = validateBotPackage(rawPkg);
    const created = await createAgentFromPackage(user, validated, body.name_override || "");
    if (listingId) {
      await plazaDb.incrementPortalListingCounter(listingId, "install").catch(() => undefined);
    }
    const missingCredentials = extractMissingCredentialRequirements(validated);
    json(res, 201, {
      agent: created,
      agent_id: created?.id || "",
      missing_credentials: missingCredentials,
      sanitized_summary: validated.sanitization,
      package_metadata: validated.metadata,
    });
    return true;
  }

  fail(res, 404, "未找到对应的 Bot 广场门户接口");
  return true;
}
