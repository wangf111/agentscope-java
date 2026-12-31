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
  const [showManual, setShowManual] = useState(false);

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
        if (!cancelled) setError(err?.message || "读取钉钉连接状态失败");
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
        <strong>连接你的钉钉</strong>
        {ready ? (
          <em>已连接{account?.displayName ? `：${account.displayName}` : ""}。免 @ 读群会用你本人的钉钉。</em>
        ) : (
          <em>
            {account?.emergencyStopped
              ? "分身已暂停，恢复后才能读取群消息。"
              : account?.status === "authorizing"
                ? "正在等待扫码。"
                : "不 @ 也回答，需要先用手机钉钉扫码连接。"}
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
                setError(err?.message || "发起扫码失败");
              } finally {
                setBusy(false);
              }
            }}
          >
            扫码连接
          </button>
        ) : null}
        {loginInfo?.verificationUriComplete || loginInfo?.verificationUri ? (
          <a href={loginInfo.verificationUriComplete || loginInfo.verificationUri} target="_blank" rel="noreferrer">
            打开钉钉授权页{loginInfo.userCode ? `（验证码 ${loginInfo.userCode}）` : ""}
          </a>
        ) : null}
      </div>

      <div className="cc-field">
        <label htmlFor="cc-auto-bot-name">群里看到的机器人名字</label>
        <input
          id="cc-auto-bot-name"
          className="cc-input"
          disabled={disabled || !ready}
          placeholder="和钉钉群里显示的名字保持一致"
          value={botName}
          onChange={(e) => onChange({ botName: e.target.value })}
        />
      </div>

      <div className="cc-field">
        <label htmlFor="cc-auto-group-search">哪些群可以不 @ 提问</label>
        <input
          id="cc-auto-group-search"
          className="cc-input"
          disabled={disabled || !ready}
          placeholder={ready ? "搜索群名" : "请先连接钉钉"}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        {groups.length > 0 ? (
          <div className="cc-selected-groups">
            {groups.map((group) => (
              <button
                key={group.conversationId}
                type="button"
                className="cc-selected-group"
                disabled={disabled || !ready}
                onClick={() =>
                  onChange({
                    groups: groups.filter((item) => item.conversationId !== group.conversationId),
                  })
                }
              >
                {group.name || "未命名群"} ×
              </button>
            ))}
          </div>
        ) : null}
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
                <strong>{group.name || "未命名群"}</strong>
              </span>
            </label>
          ))}
          {ready && filtered.length === 0 ? <div className="cc-hint">没有找到这个群。可以在下方手动添加。</div> : null}
        </div>
        <button
          type="button"
          className="cc-more-toggle"
          disabled={disabled || !ready}
          onClick={() => setShowManual((v) => !v)}
        >
          {showManual ? "收起手动添加" : "列表里找不到这个群？"}
        </button>
        {showManual ? (
          <div className="cc-auto-manual">
            <input
              className="cc-input"
              disabled={disabled || !ready}
              placeholder="填写群会话编号"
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
        ) : null}
        {groups.length > 0 ? (
          <div className="cc-hint">已选 {groups.length} 个群。你需要已经在这些群里，否则读不到消息。</div>
        ) : (
          <div className="cc-hint">请至少选择一个群。</div>
        )}
      </div>
      {error ? <div className="cc-hint">{error}</div> : null}
    </div>
  );
}

export function autoAnswerReady(enabled: boolean, groups: AutoAnswerGroup[], botName: string, dwsConnected: boolean): string | null {
  if (!enabled) return null;
  if (!dwsConnected) return "开启免 @ 提问前，请先连接你的钉钉。";
  if (!botName.trim()) return "请填写群里看到的机器人名字。";
  if (!groups.length) return "请至少选择一个要监听的群。";
  return null;
}
