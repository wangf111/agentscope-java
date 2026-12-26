import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "./api";
import {
  allowedSharedKbCreateScopes,
  canManageSharedKb,
  formatFileSize,
  sharedKbScopeLabel,
  validateKbFileClientSide,
  type ActorTier,
  type SharedKbScope,
  type SharedKnowledgeBase,
  type SharedKnowledgeDocument,
} from "./templatesKb";

export function SharedKnowledgeView({
  onBack,
}: {
  onBack: () => void;
}) {
  const [items, setItems] = useState<SharedKnowledgeBase[]>([]);
  const [actorTier, setActorTier] = useState<ActorTier>("member");
  const [actorDept, setActorDept] = useState("");
  const [scopeFilter, setScopeFilter] = useState<"all" | SharedKbScope>("all");
  const [selectedId, setSelectedId] = useState("");
  const [docs, setDocs] = useState<SharedKnowledgeDocument[]>([]);
  const [preview, setPreview] = useState<{ name: string; content: string; truncated?: boolean } | null>(null);
  const [loading, setLoading] = useState(true);
  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  // Create / Edit KB modal
  const [kbModalOpen, setKbModalOpen] = useState(false);
  const [editingKb, setEditingKb] = useState<SharedKnowledgeBase | null>(null);
  const [kbName, setKbName] = useState("");
  const [kbDesc, setKbDesc] = useState("");
  const [kbScope, setKbScope] = useState<SharedKbScope>("department");
  const [kbDept, setKbDept] = useState("");
  const [savingKb, setSavingKb] = useState(false);

  // Confirm delete KB or Doc modal
  const [confirmDelete, setConfirmDelete] = useState<
    { kind: "kb"; kb: SharedKnowledgeBase } | { kind: "doc"; kbId: string; doc: SharedKnowledgeDocument } | null
  >(null);

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const createScopes = useMemo(() => allowedSharedKbCreateScopes(actorTier), [actorTier]);

  const loadKbs = async (keepSelected?: string) => {
    setLoading(true);
    setError("");
    try {
      const resp = await api.listSharedKbs();
      const list: SharedKnowledgeBase[] = Array.isArray(resp?.items) ? resp.items : [];
      setItems(list);
      if (resp?.actorTier) setActorTier(resp.actorTier);
      if (typeof resp?.actorDepartment === "string") setActorDept(resp.actorDepartment);
      const nextId = keepSelected && list.some((k) => k.id === keepSelected)
        ? keepSelected
        : list[0]?.id || "";
      setSelectedId(nextId);
    } catch (err: any) {
      setError(err?.message || "加载共享资料库失败");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadKbs();
  }, []);

  useEffect(() => {
    setPreview(null);
    if (!selectedId) {
      setDocs([]);
      return;
    }
    api.listSharedKbDocuments(selectedId)
      .then((resp) => setDocs(Array.isArray(resp?.items) ? resp.items : []))
      .catch((err: any) => setError(err?.message || "加载文档列表失败"));
  }, [selectedId]);

  const filtered = useMemo(() => {
    return items.filter((k) => scopeFilter === "all" || k.scopeType === scopeFilter);
  }, [items, scopeFilter]);

  const selectedKb = useMemo(() => items.find((k) => k.id === selectedId) || null, [items, selectedId]);
  const canManageSelected = selectedKb ? canManageSharedKb(selectedKb, actorTier, actorDept) : false;

  const openCreateKb = () => {
    setEditingKb(null);
    setKbName("");
    setKbDesc("");
    setKbScope(createScopes[0] || "department");
    setKbDept(actorDept);
    setError("");
    setKbModalOpen(true);
  };

  const openEditKb = (kb: SharedKnowledgeBase) => {
    setEditingKb(kb);
    setKbName(kb.name);
    setKbDesc(kb.description || "");
    setKbScope(kb.scopeType);
    setKbDept(kb.department || actorDept);
    setError("");
    setKbModalOpen(true);
  };

  const handleSaveKb = async () => {
    if (!kbName.trim()) {
      setError("请输入资料库名称");
      return;
    }
    setSavingKb(true);
    setError("");
    try {
      if (editingKb) {
        await api.updateSharedKb(editingKb.id, { name: kbName.trim(), description: kbDesc.trim() });
        setNotice(`已更新资料库「${kbName.trim()}」`);
        setKbModalOpen(false);
        await loadKbs(editingKb.id);
      } else {
        const created = await api.createSharedKb({
          name: kbName.trim(),
          description: kbDesc.trim(),
          scopeType: kbScope,
          department: kbScope === "department" ? kbDept.trim() : "",
        });
        setNotice(`已创建共享资料库「${kbName.trim()}」`);
        setKbModalOpen(false);
        await loadKbs(created?.id);
      }
    } catch (err: any) {
      setError(err?.message || "保存资料库失败");
    } finally {
      setSavingKb(false);
    }
  };

  const handleFileChosen = async (file: File | null) => {
    if (!file || !selectedKb) return;
    setError("");
    setNotice("");
    const check = validateKbFileClientSide(file.name, file.size);
    if (!check.ok) {
      setError(check.error || "文件校验未通过");
      return;
    }
    setUploading(true);
    try {
      const buf = await file.arrayBuffer();
      const bytes = new Uint8Array(buf);
      let binary = "";
      for (let i = 0; i < bytes.length; i += 1) {
        binary += String.fromCharCode(bytes[i]);
      }
      const contentBase64 = btoa(binary);
      await api.uploadSharedKbDocument(selectedKb.id, { fileName: file.name, contentBase64 });
      setNotice(`已上传文档「${file.name}」`);
      const resp = await api.listSharedKbDocuments(selectedKb.id);
      setDocs(Array.isArray(resp?.items) ? resp.items : []);
      await loadKbs(selectedKb.id);
    } catch (err: any) {
      setError(err?.message || "上传文档失败");
    } finally {
      setUploading(false);
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  };

  const handlePreview = async (doc: SharedKnowledgeDocument) => {
    if (!selectedKb) return;
    setError("");
    try {
      const resp = await api.previewSharedKbDocument(selectedKb.id, doc.id);
      setPreview({ name: resp.originalName || doc.originalName, content: resp.content || "", truncated: resp.truncated });
    } catch (err: any) {
      setError(err?.message || "预览文档失败");
    }
  };

  const handleConfirmDelete = async () => {
    if (!confirmDelete) return;
    setError("");
    try {
      if (confirmDelete.kind === "kb") {
        await api.deleteSharedKb(confirmDelete.kb.id);
        setNotice(`已删除资料库「${confirmDelete.kb.name}」`);
        setConfirmDelete(null);
        await loadKbs();
      } else {
        await api.deleteSharedKbDocument(confirmDelete.kbId, confirmDelete.doc.id);
        setNotice(`已删除文档「${confirmDelete.doc.originalName}」`);
        setConfirmDelete(null);
        if (preview?.name === confirmDelete.doc.originalName) setPreview(null);
        const resp = await api.listSharedKbDocuments(confirmDelete.kbId);
        setDocs(Array.isArray(resp?.items) ? resp.items : []);
        await loadKbs(confirmDelete.kbId);
      }
    } catch (err: any) {
      setError(err?.message || "删除失败");
    }
  };

  return (
    <main className="tk-page">
      <div className="tk-container">
        <div className="tk-header">
          <div className="tk-header-left">
            <button className="tk-back-btn" onClick={onBack}>← 返回广场</button>
            <div>
              <h1 className="tk-title">共享资料库</h1>
              <p className="tk-subtitle">
                全企业公共与部门共享知识库管理；在 Bot 右侧「资料库」Tab 挂载后，对话将自动按关键词引用相关片段（≤ 3000 字符）。
              </p>
            </div>
          </div>
          {createScopes.length > 0 ? (
            <button className="tk-btn-primary" onClick={openCreateKb}>+ 新建资料库</button>
          ) : null}
        </div>

        {error ? <div className="tk-alert tk-alert-error">{error}</div> : null}
        {notice ? <div className="tk-alert tk-alert-success">{notice}</div> : null}

        <div className="tk-toolbar">
          <div className="tk-segmented" role="tablist" aria-label="资料库作用域筛选">
            {([
              ["all", "全部"],
              ["public", "全企业公共"],
              ["department", "部门共享"],
            ] as const).map(([key, label]) => (
              <button
                key={key}
                type="button"
                className={`tk-seg-btn${scopeFilter === key ? " active" : ""}`}
                onClick={() => setScopeFilter(key)}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        {loading ? (
          <div className="tk-empty">正在加载共享资料库…</div>
        ) : filtered.length === 0 ? (
          <div className="tk-empty">暂无可见共享资料库。</div>
        ) : (
          <div className="tk-kb-layout">
            <div className="tk-kb-list">
              {filtered.map((kb) => (
                <button
                  key={kb.id}
                  type="button"
                  className={`tk-kb-item${kb.id === selectedId ? " selected" : ""}`}
                  onClick={() => setSelectedId(kb.id)}
                >
                  <div className="tk-card-top">
                    <span className="tk-doc-name">{kb.name}</span>
                    <span className={`tk-badge tk-badge-${kb.scopeType}`}>{sharedKbScopeLabel(kb.scopeType)}</span>
                  </div>
                  <div className="tk-doc-meta">
                    {kb.department ? `${kb.department} · ` : ""}{kb.documentCount} 篇文档
                  </div>
                </button>
              ))}
            </div>

            {selectedKb ? (
              <section className="tk-kb-detail">
                <div className="tk-card-top">
                  <div>
                    <h2 className="tk-card-title">{selectedKb.name}</h2>
                    <p className="tk-subtitle">{selectedKb.description || "暂无简介"}</p>
                  </div>
                  {canManageSelected ? (
                    <div className="tk-action-group">
                      <button type="button" className="tk-btn-soft" onClick={() => openEditKb(selectedKb)}>编辑</button>
                      <button type="button" className="tk-btn-danger" onClick={() => setConfirmDelete({ kind: "kb", kb: selectedKb })}>删除</button>
                    </div>
                  ) : null}
                </div>

                {canManageSelected ? (
                  <div className="tk-upload-bar">
                    <div className="tk-upload-hint">
                      白名单格式：<strong>.md / .txt / .json / .csv / .yaml / .yml</strong>，单文件上限 <strong>5 MB</strong>（服务端严格校验合法 UTF-8 纯文本，拒收二进制伪造）。
                    </div>
                    <div>
                      <input
                        ref={fileInputRef}
                        type="file"
                        className="tk-file-input-hidden"
                        accept=".md,.txt,.json,.csv,.yaml,.yml"
                        onChange={(e) => handleFileChosen(e.target.files?.[0] || null)}
                      />
                      <button
                        type="button"
                        className="tk-btn-primary"
                        disabled={uploading}
                        onClick={() => fileInputRef.current?.click()}
                      >
                        {uploading ? "上传校验中…" : "上传文档"}
                      </button>
                    </div>
                  </div>
                ) : null}

                {docs.length === 0 ? (
                  <div className="tk-empty">该资料库尚未上传文档。</div>
                ) : (
                  <div className="tk-doc-list">
                    {docs.map((doc) => (
                      <div className="tk-doc-row" key={doc.id}>
                        <div className="tk-doc-info">
                          <span className="tk-doc-name">{doc.originalName}</span>
                          <span className="tk-doc-meta num">
                            {formatFileSize(doc.sizeBytes)} · 上传者 {doc.uploadedBy}
                          </span>
                        </div>
                        <div className="tk-action-group">
                          <button type="button" className="tk-btn-soft" onClick={() => handlePreview(doc)}>预览</button>
                          {canManageSelected ? (
                            <button
                              type="button"
                              className="tk-btn-danger"
                              onClick={() => setConfirmDelete({ kind: "doc", kbId: selectedKb.id, doc })}
                            >
                              删除
                            </button>
                          ) : null}
                        </div>
                      </div>
                    ))}
                  </div>
                )}

                {preview ? (
                  <div className="tk-preview-box">
                    <div className="tk-preview-head">
                      <span>文档预览：{preview.name}{preview.truncated ? "（已截断显示）" : ""}</span>
                      <button type="button" className="tk-btn-soft" onClick={() => setPreview(null)}>关闭预览</button>
                    </div>
                    <pre className="tk-preview-pre">{preview.content}</pre>
                  </div>
                ) : null}
              </section>
            ) : null}
          </div>
        )}
      </div>

      {/* Create / Edit KB Modal */}
      {kbModalOpen ? (
        <div className="tk-modal-backdrop" role="dialog" aria-modal="true">
          <div className="tk-modal">
            <h3 className="tk-modal-title">{editingKb ? "编辑共享资料库" : "新建共享资料库"}</h3>
            <div className="tk-form-group">
              <label className="tk-label">资料库名称</label>
              <input className="tk-input" value={kbName} onChange={(e) => setKbName(e.target.value)} placeholder="例如：生信测序 SOP 知识库" />
            </div>
            {!editingKb ? (
              <div className="tk-form-group">
                <label className="tk-label">作用域</label>
                <select className="tk-select" value={kbScope} onChange={(e) => setKbScope(e.target.value as SharedKbScope)}>
                  {createScopes.map((sc) => (
                    <option key={sc} value={sc}>{sharedKbScopeLabel(sc)}</option>
                  ))}
                </select>
              </div>
            ) : null}
            {!editingKb && kbScope === "department" ? (
              <div className="tk-form-group">
                <label className="tk-label">所属部门</label>
                <input
                  className="tk-input"
                  value={kbDept}
                  onChange={(e) => setKbDept(e.target.value)}
                  disabled={actorTier === "bot_admin" && Boolean(actorDept)}
                />
              </div>
            ) : null}
            <div className="tk-form-group">
              <label className="tk-label">简介</label>
              <textarea className="tk-textarea" value={kbDesc} onChange={(e) => setKbDesc(e.target.value)} placeholder="描述资料库涵盖的文档范围" />
            </div>
            <div className="tk-modal-footer">
              <button type="button" className="tk-btn-soft" onClick={() => setKbModalOpen(false)}>取消</button>
              <button type="button" className="tk-btn-primary" disabled={savingKb} onClick={handleSaveKb}>
                {savingKb ? "保存中…" : "保存"}
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Confirm Delete Modal */}
      {confirmDelete ? (
        <div className="tk-modal-backdrop" role="dialog" aria-modal="true">
          <div className="tk-modal">
            <h3 className="tk-modal-title">
              {confirmDelete.kind === "kb" ? "确认删除共享资料库" : "确认删除文档"}
            </h3>
            <p className="tk-subtitle">
              {confirmDelete.kind === "kb"
                ? `删除「${confirmDelete.kb.name}」将同时清理其下所有文档及 Bot 挂载关系。`
                : `确认永久删除文档「${confirmDelete.doc.originalName}」？`}
            </p>
            <div className="tk-modal-footer">
              <button type="button" className="tk-btn-soft" onClick={() => setConfirmDelete(null)}>取消</button>
              <button type="button" className="tk-btn-danger" onClick={handleConfirmDelete}>确认删除</button>
            </div>
          </div>
        </div>
      ) : null}
    </main>
  );
}
