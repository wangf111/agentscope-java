import { useEffect, useMemo, useState, type ChangeEvent } from "react";
import { api, getToken } from "./api";
import { canManageBots, canReviewPortal } from "./enterpriseRoles";

type PortalTab = "catalog" | "mine" | "review";

interface BotPackageV1 {
  schema_version: string;
  exported_at?: string;
  metadata: {
    avatar_url?: string;
    name: string;
    description: string;
    category: string;
    version: string;
    author_display: string;
  };
  config: {
    system_prompt: string;
    communication_rules?: string;
    reference_links?: { title: string; url: string }[];
    avatar?: string;
    avatar_url?: string;
    required_connectors?: { template_id?: string; name: string }[];
    skills: string[];
    mcp_servers: {
      name: string;
      url: string;
      transport: string;
      stripped_secret_keys: string[];
    }[];
    connectors: {
      template_id: string;
      name: string;
      required_credential_fields: string[];
    }[];
  };
  sanitization: {
    stripped_secrets_count: number;
    excluded_private_data: string[];
  };
}

interface PortalListing {
  listing_id: string;
  public_agent_id: string;
  publisher_id: string;
  publisher_name: string;
  reviewer_id: string;
  name: string;
  description: string;
  category: string;
  version: string;
  package_json: BotPackageV1;
  download_count: number;
  install_count: number;
  status: string;
  created_at: string;
  updated_at: string;
}

interface PortalSubmission {
  submission_id: string;
  source_agent_id: string;
  submitter_id: string;
  submitter_name: string;
  name: string;
  description: string;
  category: string;
  version: string;
  package_json: BotPackageV1;
  status: "pending" | "approved" | "rejected";
  reviewer_id: string;
  review_reason: string;
  published_listing_id: string;
  created_at: string;
  updated_at: string;
}

interface MissingCredentialItem {
  kind: "connector" | "mcp";
  template_id?: string;
  name: string;
  url?: string;
  required_fields: string[];
}

interface ImportSuccessState {
  agentId: string;
  agentName: string;
  missingCredentials: MissingCredentialItem[];
  strippedCount: number;
}

const CATEGORIES = ["全部", "通用", "研发效率", "科研分析", "数据分析", "办公协作"];

function formatDate(iso: string): string {
  if (!iso) return "";
  try {
    return new Date(iso).toLocaleString("zh-CN", {
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    });
  } catch {
    return iso;
  }
}

function statusLabel(status: string): string {
  if (status === "pending") return "待审核";
  if (status === "approved") return "已上架";
  if (status === "rejected") return "已驳回";
  if (status === "archived") return "已归档";
  return "已发布";
}

function statusTagClass(status: string): string {
  if (status === "approved" || status === "published") return "bp-tag bp-tag-ok";
  if (status === "rejected") return "bp-tag bp-tag-danger";
  return "bp-tag bp-tag-warn";
}

function SanitizedManifestView({ pkg }: { pkg: BotPackageV1 }) {
  const skills = pkg?.config?.skills || [];
  const mcps = pkg?.config?.mcp_servers || [];
  const connectors = pkg?.config?.connectors || [];
  const stripped = pkg?.sanitization?.stripped_secrets_count ?? 0;
  const excluded = pkg?.sanitization?.excluded_private_data || [];

  return (
    <div className="bp-manifest">
      <div className="bp-security-note">
        <span>安全脱敏校验通过（{pkg?.schema_version || "agentscope-bot/v1"}）</span>
        <span>已自动剥离敏感项：{stripped} 处</span>
        <span>已排除私有数据：{excluded.join(" / ") || "凭据 / 记忆 / 聊天记录"}</span>
      </div>

      <div className="bp-manifest-section">
        <div className="bp-manifest-label">系统提示词（System Prompt）</div>
        <pre className="bp-manifest-pre">{pkg?.config?.system_prompt || "（空）"}</pre>
      </div>

      <div className="bp-manifest-section">
        <div className="bp-manifest-label">沟通规则</div>
        <pre className="bp-manifest-pre">{pkg?.config?.communication_rules || "（未设置沟通规则）"}</pre>
      </div>

      <div className="bp-manifest-section">
        <div className="bp-manifest-label">参考链接（{(pkg?.config?.reference_links || []).length}）</div>
        {(pkg?.config?.reference_links || []).length > 0 ? (
          <div className="bp-list">
            {(pkg?.config?.reference_links || []).map((link) => (
              <div key={link.url} className="bp-tag">
                {link.title || link.url} · {link.url}
              </div>
            ))}
          </div>
        ) : (
          <span className="bp-card-meta">无参考链接</span>
        )}
      </div>

      <div className="bp-manifest-section">
        <div className="bp-manifest-label">头像</div>
        <span className="bp-card-meta">{pkg?.config?.avatar || pkg?.metadata?.avatar_url || "默认头像"}</span>
      </div>

      <div className="bp-manifest-section">
        <div className="bp-manifest-label">技能引用（{skills.length}）</div>
        <div className="bp-tags">
          {skills.length > 0 ? (
            skills.map((s) => (
              <span key={s} className="bp-tag bp-tag-accent">
                {s}
              </span>
            ))
          ) : (
            <span className="bp-card-meta">无绑定技能</span>
          )}
        </div>
      </div>

      <div className="bp-manifest-section">
        <div className="bp-manifest-label">MCP 服务脱敏清单（{mcps.length}）</div>
        {mcps.length > 0 ? (
          <div className="bp-list">
            {mcps.map((srv) => (
              <div key={srv.name} className="bp-tag">
                {srv.name} · {srv.transport} · {srv.url || "（无 URL）"}
                {srv.stripped_secret_keys?.length
                  ? `（已剥离：${srv.stripped_secret_keys.join(", ")}）`
                  : ""}
              </div>
            ))}
          </div>
        ) : (
          <span className="bp-card-meta">无 MCP 服务配置</span>
        )}
      </div>

      <div className="bp-manifest-section">
        <div className="bp-manifest-label">连接器模板引用（{connectors.length}，绝不含原作者密钥）</div>
        {connectors.length > 0 ? (
          <div className="bp-tags">
            {connectors.map((c) => (
              <span key={c.template_id || c.name} className="bp-tag bp-tag-warn">
                {c.name}
                {c.required_credential_fields?.length
                  ? `（需自填：${c.required_credential_fields.join(", ")}）`
                  : ""}
              </span>
            ))}
          </div>
        ) : (
          <span className="bp-card-meta">无外部连接器依赖</span>
        )}
      </div>
    </div>
  );
}

export function BotPlazaPortalView({
  home,
  onOpenBot,
  onRefresh,
  desktopImportSignal,
}: {
  home: any;
  onOpenBot: (agentId: string) => void;
  onRefresh: () => void | Promise<void>;
  desktopImportSignal?: { seq: number; rawText: string; fileName?: string } | null;
}) {
  const isBotAdmin = canManageBots(home?.user);
  const isAdmin = canReviewPortal(home?.user);
  const myBots: any[] = home?.bots || [];

  const [tab, setTab] = useState<PortalTab>("catalog");
  const [category, setCategory] = useState("全部");
  const [query, setQuery] = useState("");
  const [listings, setListings] = useState<PortalListing[]>([]);
  const [submissions, setSubmissions] = useState<PortalSubmission[]>([]);
  const [pendingCount, setPendingCount] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  // Expanded manifest IDs in review tab
  const [expandedSubId, setExpandedSubId] = useState<string>("");

  // Modals
  const [inspectListing, setInspectListing] = useState<PortalListing | null>(null);

  // Submit / Direct publish modal
  const [submitMode, setSubmitMode] = useState<"closed" | "submit" | "direct">("closed");
  const [submitAgentId, setSubmitAgentId] = useState("");
  const [submitName, setSubmitName] = useState("");
  const [submitDesc, setSubmitDesc] = useState("");
  const [submitCategory, setSubmitCategory] = useState("通用");
  const [submitVersion, setSubmitVersion] = useState("1.0.0");
  const [submitCreatePublic, setSubmitCreatePublic] = useState(false);
  const [submitPreviewPkg, setSubmitPreviewPkg] = useState<BotPackageV1 | null>(null);
  const [submitFilePkg, setSubmitFilePkg] = useState<BotPackageV1 | null>(null);

  // Admin review modal (approve / reject)
  const [approveTarget, setApproveTarget] = useState<PortalSubmission | null>(null);
  const [approveCreatePublic, setApproveCreatePublic] = useState(false);
  const [rejectTarget, setRejectTarget] = useState<PortalSubmission | null>(null);
  const [rejectReason, setRejectReason] = useState("");

  // Import modal & missing credentials guide modal
  const [importOpen, setImportOpen] = useState(false);
  const [importRawText, setImportRawText] = useState("");
  const [importNameOverride, setImportNameOverride] = useState("");

  useEffect(() => {
    if (!desktopImportSignal?.rawText) return;
    setImportRawText(desktopImportSignal.rawText);
    setImportNameOverride("");
    setImportOpen(true);
  }, [desktopImportSignal]);
  const [importResult, setImportResult] = useState<ImportSuccessState | null>(null);

  const mySubmissions = useMemo(
    () => submissions.filter((s) => s.submitter_id === home?.user?.id),
    [submissions, home?.user?.id],
  );

  const pendingSubmissions = useMemo(
    () => submissions.filter((s) => s.status === "pending"),
    [submissions],
  );

  async function loadAll(nextQuery = query, nextCat = category) {
    setLoading(true);
    setError("");
    try {
      const catParam = nextCat === "全部" ? "" : nextCat;
      const [lRes, sRes] = await Promise.all([
        api.portalListings(nextQuery, catParam),
        api.portalSubmissions(),
      ]);
      setListings(lRes.items || []);
      setSubmissions(sRes.items || []);
      setPendingCount(Number(sRes.pending_count || 0));
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载模板中心失败");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    loadAll("", "全部").catch(() => undefined);
  }, []);

  // Switching tabs while staying on the plaza page re-fetches the latest approval state,
  // so reviewers' approve/reject decisions show up without a full page reload.
  function switchTab(next: PortalTab) {
    setTab(next);
    loadAll().catch(() => undefined);
  }

  function openSubmitModal(mode: "submit" | "direct") {
    const firstBot = myBots[0];
    setSubmitMode(mode);
    setSubmitAgentId(firstBot?.agent_id || "");
    setSubmitName(firstBot?.name || "");
    setSubmitDesc(firstBot?.summary || "");
    setSubmitCategory("通用");
    setSubmitVersion("1.0.0");
    setSubmitCreatePublic(false);
    setSubmitPreviewPkg(null);
    setSubmitFilePkg(null);
    setError("");
  }

  async function handleGeneratePreview() {
    if (!submitAgentId) {
      setError("请先选择一个私有 Bot");
      return;
    }
    setError("");
    try {
      const res = await api.portalPreviewExport({
        agent_id: submitAgentId,
        name: submitName,
        description: submitDesc,
        category: submitCategory,
        version: submitVersion,
      });
      setSubmitPreviewPkg(res.package_json);
    } catch (err) {
      setError(err instanceof Error ? err.message : "生成脱敏预览失败");
    }
  }

  async function handleSubmitFileChange(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      const parsed = JSON.parse(text);
      setSubmitFilePkg(parsed);
      setSubmitPreviewPkg(parsed);
      if (!submitName && parsed?.metadata?.name) setSubmitName(parsed.metadata.name);
      if (!submitDesc && parsed?.metadata?.description) setSubmitDesc(parsed.metadata.description);
      if (parsed?.metadata?.category) setSubmitCategory(parsed.metadata.category);
      if (parsed?.metadata?.version) setSubmitVersion(parsed.metadata.version);
      setError("");
    } catch {
      setError("无法解析所选的 .agentscope-bot.json 文件");
    }
  }

  async function handleConfirmSubmit() {
    setError("");
    try {
      const payload: Record<string, unknown> = {
        name: submitName,
        description: submitDesc,
        category: submitCategory,
        version: submitVersion,
      };
      if (submitFilePkg) {
        payload.package_json = submitFilePkg;
      } else {
        payload.agent_id = submitAgentId;
      }
      if (submitMode === "direct") {
        await api.portalDirectPublish(payload);
        setNotice("已保存为模板，同事可在模板中心一键复制");
        setTab("catalog");
      } else {
        await api.portalCreateSubmission(payload);
        setNotice("已提交到 Bot 广场发布审核，审核通过后全员可见");
        setTab("mine");
      }
      setSubmitMode("closed");
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "提交失败");
    }
  }

  async function handleApproveConfirm() {
    if (!approveTarget) return;
    setError("");
    try {
      await api.portalReviewSubmission(approveTarget.submission_id, {
        decision: "approve",
        create_public_instance: approveCreatePublic,
      });
      setApproveTarget(null);
      setApproveCreatePublic(false);
      setNotice("已批准上架到广场模板目录");
      await loadAll();
      await onRefresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "批准上架失败");
    }
  }

  async function handleRejectConfirm() {
    if (!rejectTarget) return;
    if (!rejectReason.trim()) {
      setError("请填写驳回原因");
      return;
    }
    setError("");
    try {
      await api.portalReviewSubmission(rejectTarget.submission_id, {
        decision: "reject",
        reason: rejectReason.trim(),
      });
      setRejectTarget(null);
      setRejectReason("");
      setNotice("已驳回该发布申请并通知提交者");
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "驳回失败");
    }
  }

  async function handleExportListing(listing: PortalListing) {
    setError("");
    try {
      const token = getToken();
      const resp = await fetch(
        `/api/plaza/portal/listings/${encodeURIComponent(listing.listing_id)}/export`,
        {
          headers: token ? { Authorization: `Bearer ${token}` } : {},
        },
      );
      if (!resp.ok) {
        throw new Error(`导出失败（HTTP ${resp.status}）`);
      }
      const blob = await resp.blob();
      const dlUrl = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = dlUrl;
      a.download = `${listing.name || "bot"}.agentscope-bot.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(dlUrl);
      setNotice(`已导出脱敏包：${listing.name}.agentscope-bot.json`);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "导出失败");
    }
  }

  async function handleUnpublish(listing: PortalListing) {
    setError("");
    try {
      await api.portalPatchListing(listing.listing_id, { status: "archived" });
      setNotice(`已下架模板「${listing.name}」`);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "下架失败");
    }
  }

  async function handleInstallListing(listing: PortalListing) {
    setError("");
    try {
      const res = await api.portalImport({ listing_id: listing.listing_id });
      await onRefresh();
      await loadAll();
      const missing: MissingCredentialItem[] = res.missing_credentials || [];
      if (missing.length > 0) {
        setImportResult({
          agentId: res.agent_id || res.agent?.id || "",
          agentName: res.agent?.displayName || listing.name,
          missingCredentials: missing,
          strippedCount: Number(res.sanitized_summary?.stripped_secrets_count || 0),
        });
      } else {
        setNotice(`已复制为你的私有 Bot「${listing.name}」`);
        if (res.agent_id) onOpenBot(res.agent_id);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "一键复制失败");
    }
  }

  async function handleImportFileChange(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      setImportRawText(text);
      const parsed = JSON.parse(text);
      if (!importNameOverride && parsed?.metadata?.name) {
        setImportNameOverride(parsed.metadata.name);
      }
      setError("");
    } catch {
      setError("文件不是有效的 JSON 格式");
    }
  }

  async function handleConfirmImport() {
    setError("");
    try {
      const parsed = JSON.parse(importRawText);
      const res = await api.portalImport({
        package_json: parsed,
        name_override: importNameOverride.trim() || undefined,
      });
      setImportOpen(false);
      setImportRawText("");
      setImportNameOverride("");
      await onRefresh();
      const missing: MissingCredentialItem[] = res.missing_credentials || [];
      if (missing.length > 0) {
        setImportResult({
          agentId: res.agent_id || res.agent?.id || "",
          agentName: res.agent?.displayName || parsed?.metadata?.name || "导入的 Bot",
          missingCredentials: missing,
          strippedCount: Number(res.sanitized_summary?.stripped_secrets_count || 0),
        });
      } else {
        setNotice(`已导入并创建私有 Bot「${res.agent?.displayName || "新 Bot"}」`);
        if (res.agent_id) onOpenBot(res.agent_id);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "导入失败，请确认文件符合 agentscope-bot/v1 脱敏规范");
    }
  }

  return (
    <div className="bp-root">
      <header className="bp-header">
        <div className="bp-header-left">
          <h2 className="bp-title">模板中心</h2>
          <p className="bp-subtitle">
            把本人跑顺的 Bot 保存为脱敏模板，同事可浏览并一键复制成自己的私有 Bot。模板不含记忆、聊天记录、上传文档与任何密钥。
          </p>
        </div>
        <div className="bp-header-actions">
          <button
            type="button"
            className="bp-btn"
            onClick={() => {
              setImportOpen(true);
              setError("");
            }}
          >
            导入 .agentscope-bot.json
          </button>
          <button
            type="button"
            className="bp-btn bp-btn-primary"
            onClick={() => openSubmitModal("direct")}
          >
            保存为模板
          </button>
        </div>
      </header>

      {error ? (
        <div className="bp-banner bp-banner-error" role="alert">
          <span>{error}</span>
          <button type="button" className="bp-modal-close" onClick={() => setError("")}>
            ×
          </button>
        </div>
      ) : null}

      {notice ? (
        <div className="bp-banner bp-banner-success" role="status">
          <span>{notice}</span>
          <button type="button" className="bp-modal-close" onClick={() => setNotice("")}>
            ×
          </button>
        </div>
      ) : null}

      <div className="bp-tabs-row">
        <div className="bp-tabs" role="tablist">
          <button
            type="button"
            role="tab"
            aria-selected={tab === "catalog"}
            className={`bp-tab ${tab === "catalog" ? "active" : ""}`}
            onClick={() => switchTab("catalog")}
          >
            模板目录
          </button>
          {isBotAdmin ? (
            <button
              type="button"
              role="tab"
              aria-selected={tab === "mine"}
              className={`bp-tab ${tab === "mine" ? "active" : ""}`}
              onClick={() => switchTab("mine")}
            >
              我的提交
            </button>
          ) : null}
          {isAdmin ? (
            <button
              type="button"
              role="tab"
              aria-selected={tab === "review"}
              className={`bp-tab ${tab === "review" ? "active" : ""}`}
              onClick={() => switchTab("review")}
            >
              发布审核
              {pendingCount > 0 ? <span className="bp-badge-count">{pendingCount}</span> : null}
            </button>
          ) : null}
        </div>
      </div>

      {tab === "catalog" ? (
        <>
          <div className="bp-toolbar">
            <div className="bp-pills">
              {CATEGORIES.map((cat) => (
                <button
                  key={cat}
                  type="button"
                  className={`bp-pill ${category === cat ? "active" : ""}`}
                  onClick={() => {
                    setCategory(cat);
                    loadAll(query, cat);
                  }}
                >
                  {cat}
                </button>
              ))}
            </div>
            <div className="bp-search">
              <input
                className="bp-input"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") loadAll(query, category);
                }}
                placeholder="搜索模板名称或描述"
              />
              <button type="button" className="bp-btn bp-btn-sm" onClick={() => loadAll(query, category)}>
                搜索
              </button>
            </div>
          </div>

          {loading ? (
            <div className="bp-empty">正在加载模板目录…</div>
          ) : listings.length === 0 ? (
            <div className="bp-empty">暂无已发布的模板，点击右上角「保存为模板」把本人 Bot 保存为模板。</div>
          ) : (
            <div className="bp-grid">
              {listings.map((item) => {
                const skills = item.package_json?.config?.skills || [];
                const connectors = item.package_json?.config?.required_connectors || item.package_json?.config?.connectors || [];
                return (
                  <article key={item.listing_id} className="bp-card">
                    <div className="bp-card-head">
                      <div className="bp-card-title-wrap">
                        <h3 className="bp-card-title">{item.name}</h3>
                        <span className="bp-card-meta">
                          v{item.version} · 发布者：{item.publisher_name || item.publisher_id}
                        </span>
                      </div>
                      <span className="bp-tag bp-tag-accent">{item.category}</span>
                    </div>

                    <p className="bp-card-desc">{item.description || "暂无描述"}</p>
                    {item.package_json?.config?.communication_rules ? (
                      <p className="bp-card-desc">沟通规则：{item.package_json.config.communication_rules}</p>
                    ) : null}
                    {(item.package_json?.config?.reference_links || []).length > 0 ? (
                      <div className="bp-tags">
                        {(item.package_json?.config?.reference_links || []).slice(0, 3).map((link) => (
                          <span key={link.url} className="bp-tag">
                            参考链接：{link.title || link.url}
                          </span>
                        ))}
                      </div>
                    ) : null}

                    <div className="bp-tags">
                      {skills.slice(0, 3).map((sk) => (
                        <span key={sk} className="bp-tag">
                          技能：{sk}
                        </span>
                      ))}
                      {connectors.slice(0, 2).map((c) => (
                        <span key={c.template_id || c.name} className="bp-tag bp-tag-warn">
                          连接器：{c.name}
                        </span>
                      ))}
                      {item.public_agent_id ? (
                        <span className="bp-tag bp-tag-ok">含公共直聊实例</span>
                      ) : null}
                    </div>

                    <div className="bp-card-stats">
                      <span>
                        已下载 {item.download_count} · 已安装 {item.install_count}
                      </span>
                      <span>{formatDate(item.updated_at)}</span>
                    </div>

                    <div className="bp-card-actions">
                      <button
                        type="button"
                        className="bp-btn bp-btn-primary bp-btn-sm"
                        onClick={() => handleInstallListing(item)}
                      >
                        一键复制
                      </button>
                      <button
                        type="button"
                        className="bp-btn bp-btn-sm"
                        onClick={() => handleExportListing(item)}
                      >
                        导出包
                      </button>
                      <button
                        type="button"
                        className="bp-btn bp-btn-sm"
                        onClick={() => setInspectListing(item)}
                      >
                        查看配置
                      </button>
                      {item.publisher_id === home?.user?.id || isAdmin ? (
                        <button
                          type="button"
                          className="bp-btn bp-btn-sm"
                          onClick={() => handleUnpublish(item)}
                        >
                          下架
                        </button>
                      ) : null}
                    </div>
                  </article>
                );
              })}
            </div>
          )}
        </>
      ) : null}

      {tab === "mine" ? (
        <div className="bp-list">
          {mySubmissions.length === 0 ? (
            <div className="bp-empty">你还没有提交过 Bot 发布申请。</div>
          ) : (
            mySubmissions.map((sub) => (
              <div key={sub.submission_id} className="bp-list-item">
                <div className="bp-list-item-top">
                  <div className="bp-card-title-wrap">
                    <h3 className="bp-card-title">{sub.name}</h3>
                    <span className="bp-card-meta">
                      v{sub.version} · {sub.category} · 提交于 {formatDate(sub.created_at)}
                    </span>
                  </div>
                  <span className={statusTagClass(sub.status)}>{statusLabel(sub.status)}</span>
                </div>
                <p className="bp-card-desc">{sub.description || "无描述"}</p>
                {sub.status === "rejected" && sub.review_reason ? (
                  <div className="bp-reason-box">驳回原因：{sub.review_reason}</div>
                ) : null}
                {sub.status === "approved" && sub.published_listing_id ? (
                  <div className="bp-card-meta">已上架模板编号：{sub.published_listing_id}</div>
                ) : null}
              </div>
            ))
          )}
        </div>
      ) : null}

      {tab === "review" && isAdmin ? (
        <div className="bp-list">
          {pendingSubmissions.length === 0 ? (
            <div className="bp-empty">当前没有待审核的 Bot 发布申请。</div>
          ) : (
            pendingSubmissions.map((sub) => {
              const expanded = expandedSubId === sub.submission_id;
              return (
                <div key={sub.submission_id} className="bp-list-item">
                  <div className="bp-list-item-top">
                    <div className="bp-card-title-wrap">
                      <h3 className="bp-card-title">{sub.name}</h3>
                      <span className="bp-card-meta">
                        提交者：{sub.submitter_name || sub.submitter_id} · v{sub.version} · {sub.category} ·{" "}
                        {formatDate(sub.created_at)}
                      </span>
                    </div>
                    <div className="bp-card-actions">
                      <button
                        type="button"
                        className="bp-btn bp-btn-sm"
                        onClick={() => setExpandedSubId(expanded ? "" : sub.submission_id)}
                      >
                        {expanded ? "收起脱敏清单" : "展开审查清单"}
                      </button>
                      <button
                        type="button"
                        className="bp-btn bp-btn-primary bp-btn-sm"
                        onClick={() => {
                          setApproveTarget(sub);
                          setApproveCreatePublic(false);
                        }}
                      >
                        批准上架
                      </button>
                      <button
                        type="button"
                        className="bp-btn bp-btn-danger bp-btn-sm"
                        onClick={() => {
                          setRejectTarget(sub);
                          setRejectReason("");
                        }}
                      >
                        驳回
                      </button>
                    </div>
                  </div>
                  <p className="bp-card-desc">{sub.description || "无描述"}</p>
                  {expanded && sub.package_json ? <SanitizedManifestView pkg={sub.package_json} /> : null}
                </div>
              );
            })
          )}
        </div>
      ) : null}

      {/* Modal 1: Submit / Direct Publish */}
      {submitMode !== "closed" ? (
        <div className="bp-modal-backdrop" role="dialog" aria-modal="true">
          <div className="bp-modal">
            <div className="bp-modal-head">
              <h3 className="bp-modal-title">
                {submitMode === "direct" ? "保存为模板" : "提交我的 Bot 到模板审核"}
              </h3>
              <button type="button" className="bp-modal-close" onClick={() => setSubmitMode("closed")}>
                ×
              </button>
            </div>

            <div className="bp-field">
              <label className="bp-field-label">选择我的私有 Bot</label>
              <select
                className="bp-select"
                value={submitAgentId}
                onChange={(e) => {
                  const id = e.target.value;
                  setSubmitAgentId(id);
                  setSubmitFilePkg(null);
                  setSubmitPreviewPkg(null);
                  const found = myBots.find((b) => b.agent_id === id);
                  if (found) {
                    setSubmitName(found.name || "");
                    setSubmitDesc(found.summary || "");
                  }
                }}
              >
                {myBots.map((b) => (
                  <option key={b.agent_id} value={b.agent_id}>
                    {b.name}
                  </option>
                ))}
              </select>
            </div>

            <div className="bp-field">
              <label className="bp-field-label">或上传已脱敏的 .agentscope-bot.json 文件（可选）</label>
              <input
                type="file"
                accept=".json,.agentscope-bot.json,application/json"
                className="bp-file-input"
                onChange={handleSubmitFileChange}
              />
            </div>

            <div className="bp-field">
              <label className="bp-field-label">展示名称</label>
              <input
                className="bp-input"
                value={submitName}
                onChange={(e) => setSubmitName(e.target.value)}
                placeholder="输入在模板中心展示的名称"
              />
            </div>

            <div className="bp-field">
              <label className="bp-field-label">功能简介</label>
              <textarea
                className="bp-textarea"
                value={submitDesc}
                onChange={(e) => setSubmitDesc(e.target.value)}
                placeholder="说明该 Bot 的适用场景与核心能力"
              />
            </div>

            <div className="bp-field-row">
              <div className="bp-field">
                <label className="bp-field-label">分类</label>
                <select
                  className="bp-select"
                  value={submitCategory}
                  onChange={(e) => setSubmitCategory(e.target.value)}
                >
                  {CATEGORIES.filter((c) => c !== "全部").map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </select>
              </div>
              <div className="bp-field">
                <label className="bp-field-label">版本号</label>
                <input
                  className="bp-input"
                  value={submitVersion}
                  onChange={(e) => setSubmitVersion(e.target.value)}
                  placeholder="1.0.0"
                />
              </div>
            </div>

            {submitMode === "direct" ? (
              <label className="bp-checkbox-row">
                <input
                  type="checkbox"
                  checked={submitCreatePublic}
                  onChange={(e) => setSubmitCreatePublic(e.target.checked)}
                />
                <span>
                  同时创建公共空间公共 Bot 实例
                  <span className="bp-checkbox-hint">
                    默认不勾选：仅上架到广场模板目录供全员一键安装，避免公共空间刷屏。
                  </span>
                </span>
              </label>
            ) : null}

            {submitPreviewPkg ? <SanitizedManifestView pkg={submitPreviewPkg} /> : null}

            <div className="bp-modal-footer">
              {!submitFilePkg ? (
                <button type="button" className="bp-btn" onClick={handleGeneratePreview}>
                  生成脱敏配置预览
                </button>
              ) : null}
              <button type="button" className="bp-btn" onClick={() => setSubmitMode("closed")}>
                取消
              </button>
              <button
                type="button"
                className="bp-btn bp-btn-primary"
                disabled={!submitName.trim() || (!submitAgentId && !submitFilePkg)}
                onClick={handleConfirmSubmit}
              >
                {submitMode === "direct" ? "确认保存为模板" : "确认提交审核"}
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Modal 2: Inspect Listing */}
      {inspectListing ? (
        <div className="bp-modal-backdrop" role="dialog" aria-modal="true">
          <div className="bp-modal">
            <div className="bp-modal-head">
              <h3 className="bp-modal-title">
                {inspectListing.name} · v{inspectListing.version}
              </h3>
              <button type="button" className="bp-modal-close" onClick={() => setInspectListing(null)}>
                ×
              </button>
            </div>
            <p className="bp-card-desc">{inspectListing.description || "暂无描述"}</p>
            <SanitizedManifestView pkg={inspectListing.package_json} />
            <div className="bp-modal-footer">
              <button
                type="button"
                className="bp-btn"
                onClick={() => handleExportListing(inspectListing)}
              >
                导出 .agentscope-bot.json
              </button>
              <button
                type="button"
                className="bp-btn bp-btn-primary"
                onClick={() => {
                  const target = inspectListing;
                  setInspectListing(null);
                  handleInstallListing(target);
                }}
              >
                一键复制为我的 Bot
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Modal 3: Admin Approve Confirmation (default unchecked public instance) */}
      {approveTarget ? (
        <div className="bp-modal-backdrop" role="dialog" aria-modal="true">
          <div className="bp-modal">
            <div className="bp-modal-head">
              <h3 className="bp-modal-title">批准上架：{approveTarget.name}</h3>
              <button type="button" className="bp-modal-close" onClick={() => setApproveTarget(null)}>
                ×
              </button>
            </div>
            <p className="bp-card-desc">
              批准后将写入广场模板目录（cp.plaza_bot_listings），全员可一键安装为自己的私有 Bot 或导出 .agentscope-bot.json 到桌面端使用。
            </p>
            <label className="bp-checkbox-row">
              <input
                type="checkbox"
                checked={approveCreatePublic}
                onChange={(e) => setApproveCreatePublic(e.target.checked)}
              />
              <span>
                同时创建公共空间公共 Bot 实例
                <span className="bp-checkbox-hint">
                  默认不勾选（仅上架模板目录）；勾选后将额外在公共空间创建一个可供直聊的公共 Bot 实例。
                </span>
              </span>
            </label>
            <div className="bp-modal-footer">
              <button type="button" className="bp-btn" onClick={() => setApproveTarget(null)}>
                取消
              </button>
              <button type="button" className="bp-btn bp-btn-primary" onClick={handleApproveConfirm}>
                确认批准上架
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Modal 4: Admin Reject Modal */}
      {rejectTarget ? (
        <div className="bp-modal-backdrop" role="dialog" aria-modal="true">
          <div className="bp-modal">
            <div className="bp-modal-head">
              <h3 className="bp-modal-title">驳回申请：{rejectTarget.name}</h3>
              <button type="button" className="bp-modal-close" onClick={() => setRejectTarget(null)}>
                ×
              </button>
            </div>
            <div className="bp-field">
              <label className="bp-field-label">驳回原因（必填）</label>
              <textarea
                className="bp-textarea"
                value={rejectReason}
                onChange={(e) => setRejectReason(e.target.value)}
                placeholder="请说明需修改项，便于提交者补充完善"
              />
            </div>
            <div className="bp-modal-footer">
              <button type="button" className="bp-btn" onClick={() => setRejectTarget(null)}>
                取消
              </button>
              <button
                type="button"
                className="bp-btn bp-btn-danger"
                disabled={!rejectReason.trim()}
                onClick={handleRejectConfirm}
              >
                确认驳回
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Modal 5: Import .agentscope-bot.json */}
      {importOpen ? (
        <div className="bp-modal-backdrop" role="dialog" aria-modal="true">
          <div className="bp-modal">
            <div className="bp-modal-head">
              <h3 className="bp-modal-title">导入 .agentscope-bot.json</h3>
              <button type="button" className="bp-modal-close" onClick={() => setImportOpen(false)}>
                ×
              </button>
            </div>
            <div className="bp-field">
              <label className="bp-field-label">选择本地 .agentscope-bot.json 文件</label>
              <input
                type="file"
                accept=".json,.agentscope-bot.json,application/json"
                className="bp-file-input"
                onChange={handleImportFileChange}
              />
            </div>
            <div className="bp-field">
              <label className="bp-field-label">新 Bot 名称（可选覆盖）</label>
              <input
                className="bp-input"
                value={importNameOverride}
                onChange={(e) => setImportNameOverride(e.target.value)}
                placeholder="留空则使用脱敏包内默认名称"
              />
            </div>
            <div className="bp-field">
              <label className="bp-field-label">或直接粘贴 agentscope-bot/v1 JSON 内容</label>
              <textarea
                className="bp-textarea"
                value={importRawText}
                onChange={(e) => setImportRawText(e.target.value)}
                placeholder='{"schema_version":"agentscope-bot/v1",...}'
              />
            </div>
            <div className="bp-modal-footer">
              <button type="button" className="bp-btn" onClick={() => setImportOpen(false)}>
                取消
              </button>
              <button
                type="button"
                className="bp-btn bp-btn-primary"
                disabled={!importRawText.trim()}
                onClick={handleConfirmImport}
              >
                校验并导入创建私有 Bot
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Modal 6: Missing Credentials Guide after Install/Import */}
      {importResult ? (
        <div className="bp-modal-backdrop" role="dialog" aria-modal="true">
          <div className="bp-modal">
            <div className="bp-modal-head">
              <h3 className="bp-modal-title">Bot 已安装，请补填您自己的凭据</h3>
              <button type="button" className="bp-modal-close" onClick={() => setImportResult(null)}>
                ×
              </button>
            </div>
            <p className="bp-card-desc">
              已成功为您创建私有 Bot「{importResult.agentName}」。为保障安全，脱敏包未携带原作者任何密钥（已剥离 {importResult.strippedCount} 处敏感项），以下连接器或 MCP 服务需要您补填自己的凭据后方可生效：
            </p>
            <div className="bp-cred-list">
              {importResult.missingCredentials.map((mc, idx) => (
                <div key={`${mc.kind}-${mc.name}-${idx}`} className="bp-cred-item">
                  <div className="bp-cred-title">
                    {mc.kind === "connector" ? "连接器" : "MCP 服务"}：{mc.name}
                  </div>
                  <div className="bp-tags">
                    {mc.required_fields.map((f) => (
                      <span key={f} className="bp-tag bp-tag-warn">
                        需补填：{f}
                      </span>
                    ))}
                  </div>
                </div>
              ))}
            </div>
            <div className="bp-modal-footer">
              <button type="button" className="bp-btn" onClick={() => setImportResult(null)}>
                稍后配置
              </button>
              <button
                type="button"
                className="bp-btn bp-btn-primary"
                onClick={() => {
                  const targetId = importResult.agentId;
                  setImportResult(null);
                  if (targetId) onOpenBot(targetId);
                }}
              >
                前往该 Bot 连接器配置补填
              </button>
            </div>
          </div>
        </div>
      ) : null}
    </div>
  );
}
