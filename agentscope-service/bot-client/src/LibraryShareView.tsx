import { useEffect, useState } from "react";
import { api, getToken } from "./api";
import { fileNameOf, isImagePath, type LibraryShareTarget } from "./libraryHelpers";

type Props = { target: LibraryShareTarget };

export function LibraryShareView({ target }: Props) {
  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [text, setText] = useState("");
  const [imageUrl, setImageUrl] = useState("");
  const [downloadUrl, setDownloadUrl] = useState("");
  const name = fileNameOf(target.path);

  useEffect(() => {
    let cancelled = false;
    let objectUrl = "";
    async function load() {
      setStatus("loading");
      setError("");
      try {
        const headers = new Headers();
        const token = getToken();
        if (token) headers.set("Authorization", "Bearer " + token);
        const response = await fetch(api.artifactUrl(target.bot, target.path), { headers });
        if (response.status === 401) throw new Error("登录已失效，请重新登录后再打开");
        if (response.status === 403 || response.status === 404) throw new Error("文件不存在，或你没有权限查看");
        if (!response.ok) throw new Error("读取失败");
        const blob = await response.blob();
        if (cancelled) return;
        if (isImagePath(target.path)) {
          const typed = blob.type?.startsWith("image/")
            ? blob
            : new Blob([await blob.arrayBuffer()], { type: "image/png" });
          objectUrl = URL.createObjectURL(typed);
          setImageUrl(objectUrl);
        } else if (/\.(xlsx|xls|pdf|zip|docx)$/i.test(target.path)) {
          objectUrl = URL.createObjectURL(blob);
          setDownloadUrl(objectUrl);
        } else {
          setText(await blob.text());
        }
        setStatus("ready");
      } catch (err: any) {
        if (cancelled) return;
        setError(err?.message || "打开失败");
        setStatus("error");
      }
    }
    void load();
    return () => {
      cancelled = true;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [target.bot, target.path]);

  return (
    <div className="library-share-page">
      <div className="library-share-card">
        <h1 className="library-share-title">资料库分享</h1>
        <div className="muted">此链接需要登录后查看，并按当前登录用户与 Bot 校验权限。</div>
        <div className="library-share-name" data-testid="library-share-name">{name}</div>
        <div className="muted library-share-path">{target.path}</div>
        {status === "loading" ? <div className="muted">正在打开文件…</div> : null}
        {status === "error" ? <div className="error" data-testid="library-share-error">{error}</div> : null}
        {status === "ready" && imageUrl ? (
          <img className="library-share-image" src={imageUrl} alt={name} data-testid="library-share-image" />
        ) : null}
        {status === "ready" && downloadUrl ? (
          <a className="soft-btn" href={downloadUrl} download={name}>下载 {name}</a>
        ) : null}
        {status === "ready" && !imageUrl && !downloadUrl ? (
          <pre className="library-share-text" data-testid="library-share-text">{text}</pre>
        ) : null}
        <a className="soft-btn library-share-back" href="/">返回 Bot 广场</a>
      </div>
    </div>
  );
}
