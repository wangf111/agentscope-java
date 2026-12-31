import { useEffect, useMemo, useState } from "react";
import { getToken } from "./api";

export type AutoAnswerGroup = { conversationId: string; name: string };

type DwsAccount = {
  status?: string;
  emergencyStopped?: boolean;
  displayName?: string;
  lastError?: string;
};

type LoginInfo = {
  userCode?: string;
  verificationUri?: string;
  verificationUriComplete?: string;
  expiresAt?: string;
};

async function dwsReq<T = any>(method: string, path: string, body?: unknown): Promise<T> {
  const token = getToken();
  const res = await fetch("/api/plaza/dws-avatar" + path, {
    method,
    credentials: "include",
    headers: {
      Accept: "application/json",
      ...(token ? { Authorization: "Bearer " + token } : {}),
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
    },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data?.error || data?.message || "请求失败（HTTP " + res.status + "）");
  }
  return data as T;
}

function dwsReady(account: DwsAccount | null): boolean {
  return Boolean(account && account.status === "connected" && !account.emergencyStopped);
}

export function ChannelAutoAnswerFields({
  enabled,
  groups,
  botName,
  disabled,
  onChange,
}: {
  enabled: boolean;
  groups: AutoAnswerGroup[];
  botName: string;
  disabled?: boolean;
  onChange: (next: { groups?: AutoAnswerGroup[]; botName?: string }) => void;
}) {
  const [account, setAccount] = useState<DwsAccount | null>(null);
  const [loginInfo, setLoginInfo] = useState<LoginInfo | null>(null);
  const [availableGroups, setAvailableGroups] = useState<AutoAnswerGroup[]>([]);
  const [manualId, setManualId] = useState("");
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const ready = dwsReady(account);

  async function refreshAccount() {
    const res = await dwsReq<any>("GET", "/account");
    setAccount(res.account || null);
    return res.account || null;
  }

  async function refreshGroups() {
    const res = await dwsReq<any>("GET", "/groups");
    const items = Array.isArray(res.items) ? res.items : [];
    setAvailableGroups(
      items
        .map((item: any) => ({
          conversationId: String(item.conversationId || "").trim(),
          name: String(item.name || item.conversationId || "").trim(),
        }))
        .filter((item: AutoAnswerGroup) => item.conversationId),
    );
  }

  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    (async () => {
      try {
        const acct = await refreshAccount();
        if (!cancelled && dwsReady(acct)) await refreshGroups();
      } catch (err: any) {
        if (!cancelled) setError(err?.message || "读取 DWS 授权状态失败");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [enabled]);

  useEffect(() => {
    if (!enabled || !loginInfo) return;
    const timer = window.setInterval(() => {
      void dwsReq<any>("GET", "/login/status")
        .then(async (res) => {
          if (res.account?.status === "connected") {
            setLoginInfo(null);
            setAccount(res.account);
            await refreshGroups();
          }
        })
        .catch(() => undefined);
    }, 2000);
    return () => window.clearInterval(timer);
  }, [enabled, loginInfo]);

  const selectedIds = useMemo(() => new Set(groups.map((g) => g.conversationId)), [groups]);
  const filtered = availableGroups.filter((g) => {
    const q = query.trim().toLowerCase();
    if (!q) return true;
    return g.name.toLowerCase().includes(q) || g.conversationId.toLowerCase().includes(q);
  });

  if (!enabled) return null;

  return (
    <div className="cc-auto-answer">
      <div className="cc-auto-answer-status">
        <strong>个人钉钉 DWS 授权</strong>
        {ready ? (
          <em>已连接{account?.displayName ? `：${account.displayName}` : ""}。免 @ 读群将使用你本人的 DWS 分身。</em>
        ) : (
          <em>
            {account?.emergencyStopped
              ? "DWS 分身已暂停，恢复后才能读取群消息。"
              : account?.status === "authorizing"
                ? "正在等待扫码授权。"
                : "免 @ 自动回答需要先完成个人钉钉 DWS 分身授权。"}
          </em>
        )}
        {!ready ? (
          <button
            type="button"
            className="cc-btn-primary"
            disabled={disabled || busy}
            onClick={async () => {
              setBusy(true);
              setError("");
              try {
                const res = await dwsReq<any>("POST", "/login/start", {});
                setLoginInfo(res.login || null);
              } catch (err: any) {
                setError(err?.message || "发起扫码授权失败");
              } finally {
                setBusy(false);
              }
            }}
          >
            去扫码授权
          </button>
        ) : null}
        {loginInfo?.verificationUriComplete || loginInfo?.verificationUri ? (
          <a href={loginInfo.verificationUriComplete || loginInfo.verificationUri} target="_blank" rel="noreferrer">
            打开钉钉授权页{loginInfo.userCode ? `（验证码 ${loginInfo.userCode}）` : ""}
          </a>
        ) : null}
      </div>

      <div className="cc-field">
        <label htmlFor="cc-auto-bot-name">机器人在群里的显示名</label>
        <input
          id="cc-auto-bot-name"
          className="cc-input"
          disabled={disabled || !ready}
          placeholder="例如群里看到的机器人名称"
          value={botName}
          onChange={(e) => onChange({ botName: e.target.value })}
        />
      </div>

      <div className="cc-field">
        <label htmlFor="cc-auto-group-search">免 @ 生效群</label>
        <input
          id="cc-auto-group-search"
          className="cc-input"
          disabled={disabled || !ready}
          placeholder={ready ? "搜索群名" : "请先完成 DWS 授权"}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <div className="cc-auto-group-list">
          {filtered.map((group) => (
            <label key={group.conversationId} className={`cc-policy${ready ? "" : " is-disabled"}`}>
              <input
                type="checkbox"
                disabled={disabled || !ready}
                checked={selectedIds.has(group.conversationId)}
                onChange={(e) => {
                  const next = e.target.checked
                    ? [...groups, group]
                    : groups.filter((item) => item.conversationId !== group.conversationId);
                  onChange({ groups: next });
                }}
              />
              <span>
                <strong>{group.name || group.conversationId}</strong>
                <em>{group.conversationId}</em>
              </span>
            </label>
          ))}
          {ready && filtered.length === 0 ? <div className="cc-hint">没有匹配的群。可在下方手动填写会话 ID。</div> : null}
        </div>
        <div className="cc-auto-manual">
          <input
            className="cc-input"
            disabled={disabled || !ready}
            placeholder="找不到群时，填写 openConversationId"
            value={manualId}
            onChange={(e) => setManualId(e.target.value)}
          />
          <button
            type="button"
            className="soft-btn"
            disabled={disabled || !ready || !manualId.trim()}
            onClick={() => {
              const conversationId = manualId.trim();
              if (!selectedIds.has(conversationId)) {
                onChange({ groups: [...groups, { conversationId, name: conversationId }] });
              }
              setManualId("");
            }}
          >
            添加
          </button>
        </div>
        {groups.length > 0 ? (
          <div className="cc-hint">已选 {groups.length} 个群。配置人必须已在这些群里，否则读不到消息。</div>
        ) : (
          <div className="cc-hint">请至少选择一个群。未选群时不能开启免 @ 自动回答。</div>
        )}
      </div>
      {error ? <div className="cc-hint">{error}</div> : null}
    </div>
  );
}

export function autoAnswerReady(enabled: boolean, groups: AutoAnswerGroup[], botName: string, dwsConnected: boolean): string | null {
  if (!enabled) return null;
  if (!dwsConnected) return "开启免 @ 自动回答前，请先完成个人钉钉 DWS 分身授权。";
  if (!botName.trim()) return "开启免 @ 自动回答前，请填写机器人在群里的显示名。";
  if (!groups.length) return "开启免 @ 自动回答前，请先选择要监听的群。";
  return null;
}
