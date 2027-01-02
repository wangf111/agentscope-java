import { useEffect, useMemo, useState } from "react";
import { api, getToken } from "./api";
import {
  buildLibraryFiles,
  extractChatLinks,
  filterLibraryItems,
  isImagePath,
  shareLibraryPath,
  sortLibraryFiles,
  type LibraryFileItem,
} from "./libraryHelpers";

type Props = {
  agentId: string;
  sessionId?: string;
  artifacts: any[] | null | undefined;
};

export function BotLibraryPanel({ agentId, sessionId, artifacts }: Props) {
  const [stars, setStars] = useState<string[]>([]);
  const [removed, setRemoved] = useState<string[]>([]);
  const [messages, setMessages] = useState<Array<{ id?: string; role?: string; text?: string; content?: string }>>([]);
  const [query, setQuery] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [previewName, setPreviewName] = useState("");
  const [previewText, setPreviewText] = useState("");
  const [previewImageUrl, setPreviewImageUrl] = useState("");
  const [busyPath, setBusyPath] = useState("");

  useEffect(() => {
    let cancelled = false;
    if (!sessionId) {
      setMessages([]);
      return;
    }
    api.messages(sessionId, agentId)
      .then((data) => {
        if (!cancelled) setMessages(Array.isArray(data?.messages) ? data.messages : []);
      })
      .catch(() => {
        if (!cancelled) setMessages([]);
      });
    return () => {
      cancelled = true;
    };
  }, [agentId, sessionId]);

  useEffect(() => {
    let cancelled = false;
    api.getLibraryMeta(agentId)
      .then((meta) => {
        if (cancelled) return;
        setStars(Array.isArray(meta?.stars) ? meta.stars.map(String) : []);
        setRemoved(Array.isArray(meta?.removed) ? meta.removed.map(String) : []);
      })
      .catch(() => {
        if (!cancelled) {
          setStars([]);
          setRemoved([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [agentId]);

  useEffect(() => {
    return () => {
      if (previewImageUrl) URL.revokeObjectURL(previewImageUrl);
    };
  }, [previewImageUrl]);

  const files = useMemo(
    () => sortLibraryFiles(buildLibraryFiles(artifacts, removed), stars),
    [artifacts, removed, stars],
  );
  const links = useMemo(() => extractChatLinks(messages), [messages]);
  const visibleFiles = useMemo(() => filterLibraryItems(files, query), [files, query]);
  const visibleLinks = useMemo(() => filterLibraryItems(links, query), [links, query]);

  async function openFile(item: LibraryFileItem) {
    setError("");
    setNotice("");
    setBusyPath(item.path);
    try {
      const headers = new Headers();
      const token = getToken();
      if (token) headers.set("Authorization", "Bearer " + token);
      const response = await fetch(api.artifactUrl(agentId, item.path), { headers });
      if (!response.ok) throw new Error("读取失败");
      const blob = await response.blob();
      if (previewImageUrl) URL.revokeObjectURL(previewImageUrl);
      setPreviewImageUrl("");
      setPreviewText("");
      setPreviewName(item.path);
      if (isImagePath(item.path)) {
        const typed = blob.type?.startsWith("image/")
          ? blob
          : new Blob([await blob.arrayBuffer()], { type: "image/png" });
        setPreviewImageUrl(URL.createObjectURL(typed));
        return;
      }
      if (/\.(xlsx|xls|pdf|zip|docx)$/i.test(item.path)) {
        const href = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = href;
        a.download = item.name;
        a.click();
        URL.revokeObjectURL(href);
        setPreviewText("已开始下载 " + item.name);
        return;
      }
      setPreviewText(await blob.text());
    } catch (err: any) {
      setError(err?.message || "打开失败");
    } finally {
      setBusyPath("");
    }
  }

  async function toggleStar(path: string, starred: boolean) {
    setError("");
    try {
      const meta = await api.setLibraryStar(agentId, path, starred);
      setStars(Array.isArray(meta?.stars) ? meta.stars.map(String) : []);
    } catch (err: any) {
      setError(err?.message || "标星失败");
    }
  }

  async function removeFromLibrary(path: string) {
    setError("");
    try {
      const meta = await api.setLibraryRemoved(agentId, path, true);
      setRemoved(Array.isArray(meta?.removed) ? meta.removed.map(String) : []);
      setNotice("已从资料库移除（工作区文件仍保留）");
      if (previewName === path) {
        setPreviewName("");
        setPreviewText("");
        if (previewImageUrl) URL.revokeObjectURL(previewImageUrl);
        setPreviewImageUrl("");
      }
    } catch (err: any) {
      setError(err?.message || "移除失败");
    }
  }

  async function copyShare(path: string) {
    setError("");
    const url = shareLibraryPath(agentId, path);
    try {
      await navigator.clipboard.writeText(url);
      setNotice("已复制需登录的资料链接");
    } catch {
      setError("复制失败，请手动复制地址栏接口链接");
    }
  }

  return (
    <div className="block library-panel">
      <h3>资料库</h3>
      <div className="muted">
        收纳本 Bot 的产出、聊天上传的文件/图片，以及对话里出现的链接。支持搜索、标星、分享（需登录链接）与从资料库移除；不会改造成问答知识库。
      </div>
      <input
        className="field u-full-my-8"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="搜索文件名、路径或链接"
        aria-label="搜索资料库"
      />
      {error ? <div className="error">{error}</div> : null}
      {notice ? <div className="muted library-notice">{notice}</div> : null}

      <div className="library-section-title">文件与图片</div>
      {visibleFiles.length ? (
        visibleFiles.map((item) => {
          const starred = stars.includes(item.path);
          return (
            <div className="artifact-item-row" key={item.key}>
              <button
                type="button"
                className="soft-btn artifact-item-main"
                disabled={busyPath === item.path}
                onClick={() => openFile(item)}
                title={item.path}
              >
                <span className="artifact-item-name">{item.name}</span>
                <span className="artifact-item-dir">
                  {item.source} · {item.path}
                </span>
              </button>
              <div className="library-actions">
                <button type="button" className="artifact-download-btn" onClick={() => toggleStar(item.path, !starred)}>
                  {starred ? "取消标星" : "标星"}
                </button>
                <button type="button" className="artifact-download-btn" onClick={() => copyShare(item.path)}>
                  分享
                </button>
                <button type="button" className="artifact-download-btn" onClick={() => removeFromLibrary(item.path)}>
                  移除
                </button>
              </div>
            </div>
          );
        })
      ) : (
        <div className="muted">还没有可展示的文件。上传附件或让 Bot 写出交付物后会显示在这里。</div>
      )}

      <div className="library-section-title">对话链接</div>
      {visibleLinks.length ? (
        visibleLinks.map((item) => (
          <div className="artifact-item-row" key={item.key}>
            <a className="soft-btn artifact-item-main md-link" href={item.url} target="_blank" rel="noopener noreferrer">
              <span className="artifact-item-name">{item.title}</span>
              <span className="artifact-item-dir">链接</span>
            </a>
          </div>
        ))
      ) : (
        <div className="muted">对话里还没有可收录的链接。</div>
      )}

      {previewName ? (
        <div className="artifact-preview">
          <strong>{previewName}</strong>
          {previewImageUrl ? (
            <img className="library-image-preview" src={previewImageUrl} alt={previewName} />
          ) : (
            <pre>{previewText}</pre>
          )}
        </div>
      ) : null}
    </div>
  );
}
