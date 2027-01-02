import { useEffect, useState } from "react";
import { api } from "./api";
import { BotSharedKnowledgeSection } from "./BotSharedKnowledgeSection";

type Doc = { id: string; name: string; path: string; size?: number };
type Link = { id: string; title: string; url: string };
type Props = { agentId: string };

export function BotReferencesPanel({ agentId }: Props) {
  const [documents, setDocuments] = useState<Doc[]>([]);
  const [links, setLinks] = useState<Link[]>([]);
  const [title, setTitle] = useState("");
  const [url, setUrl] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);

  async function reload() {
    const data = await api.listReferences(agentId);
    setDocuments(Array.isArray(data?.documents) ? data.documents : []);
    setLinks(Array.isArray(data?.links) ? data.links : []);
  }

  useEffect(() => {
    let cancelled = false;
    reload().catch((err) => {
      if (!cancelled) setError(err?.message || "加载参考资料失败");
    });
    return () => { cancelled = true; };
  }, [agentId]);

  async function addLink() {
    setError(""); setNotice("");
    if (!url.trim()) { setError("请填写参考链接"); return; }
    setBusy(true);
    try {
      await api.addReferenceLink(agentId, { title: title.trim(), url: url.trim() });
      setTitle(""); setUrl(""); setNotice("已添加参考链接"); await reload();
    } catch (err: any) { setError(err?.message || "添加失败"); }
    finally { setBusy(false); }
  }

  async function removeLink(id: string) {
    setBusy(true); setError("");
    try { await api.deleteReferenceLink(agentId, id); await reload(); }
    catch (err: any) { setError(err?.message || "删除失败"); }
    finally { setBusy(false); }
  }

  async function uploadFile(file: File | null) {
    if (!file) return;
    setBusy(true); setError(""); setNotice("");
    try { await api.uploadReferenceFile(agentId, file); setNotice("已上传参考文档"); await reload(); }
    catch (err: any) { setError(err?.message || "上传失败"); }
    finally { setBusy(false); }
  }

  async function removeDoc(path: string) {
    setBusy(true); setError("");
    try { await api.deleteReferenceFile(agentId, path); await reload(); }
    catch (err: any) { setError(err?.message || "删除失败"); }
    finally { setBusy(false); }
  }

  return (
    <>
      <div className="block">
        <h3>参考资料</h3>
        <div className="muted">挂载仅你本人可见的参考文档与链接，供本 Bot 在 1:1 与派活子会话中查阅。企业知识库请继续在连接器中接入，不会混入这里。</div>
        {error ? <div className="error">{error}</div> : null}
        {notice ? <div className="muted library-notice">{notice}</div> : null}
        <div className="library-section-title">参考文档</div>
        <label className="soft-btn library-upload">
          上传参考文档
          <input type="file" className="u-hidden-file" accept=".md,.txt,.json,.csv,.yaml,.yml,.pdf" disabled={busy}
            onChange={(e) => { const file = e.target.files?.[0] || null; e.target.value = ""; void uploadFile(file); }} />
        </label>
        {documents.length ? documents.map((doc) => (
          <div className="artifact-item-row" key={doc.id}>
            <div className="soft-btn artifact-item-main">
              <span className="artifact-item-name">{doc.name}</span>
              <span className="artifact-item-dir">{doc.path}</span>
            </div>
            <button type="button" className="artifact-download-btn" disabled={busy} onClick={() => removeDoc(doc.path)}>移除</button>
          </div>
        )) : (<div className="muted">尚未上传参考文档。</div>)}
        <div className="library-section-title">参考链接</div>
        <input className="field u-full-my-8" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="标题（可选）" />
        <input className="field u-full-my-8" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://..." />
        <button type="button" className="soft-btn" disabled={busy} onClick={addLink}>添加参考链接</button>
        {links.length ? links.map((link) => (
          <div className="artifact-item-row" key={link.id}>
            <a className="soft-btn artifact-item-main md-link" href={link.url} target="_blank" rel="noopener noreferrer">
              <span className="artifact-item-name">{link.title || link.url}</span>
              <span className="artifact-item-dir">{link.url}</span>
            </a>
            <button type="button" className="artifact-download-btn" disabled={busy} onClick={() => removeLink(link.id)}>移除</button>
          </div>
        )) : (<div className="muted">尚未添加参考链接。</div>)}
      </div>
      <div className="block"><BotSharedKnowledgeSection agentId={agentId} /></div>
    </>
  );
}
