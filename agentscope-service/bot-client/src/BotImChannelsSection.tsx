import { useEffect, useState } from "react";
import { getToken } from "./api";
import { buildImChannelRows } from "./botSideCards";

async function dwsGet(path: string): Promise<any> {
  const token = getToken();
  const res = await fetch("/bot-plaza/dws-avatar" + path, {
    credentials: "include",
    headers: {
      Accept: "application/json",
      ...(token ? { Authorization: "Bearer " + token } : {}),
    },
  });
  if (!res.ok) return null;
  return res.json().catch(() => null);
}

export function BotImChannelsSection({
  agentId,
  channels,
  groupTargets,
  onOpenChannelCenter,
}: {
  agentId: string;
  channels: any[];
  groupTargets: any[];
  onOpenChannelCenter?: () => void;
}) {
  const [dwsAccount, setDwsAccount] = useState<any>(null);
  const [dwsRoutes, setDwsRoutes] = useState<any[]>([]);
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setLoaded(false);
    Promise.all([dwsGet("/account").catch(() => null), dwsGet("/routes").catch(() => null)])
      .then(([acct, routes]) => {
        if (cancelled) return;
        setDwsAccount(acct?.account || null);
        setDwsRoutes(Array.isArray(routes?.routes) ? routes.routes : []);
      })
      .finally(() => {
        if (!cancelled) setLoaded(true);
      });
    return () => {
      cancelled = true;
    };
  }, [agentId]);

  const rows = buildImChannelRows({
    agentId,
    channels,
    groupTargets,
    dwsAccount,
    dwsRoutes,
  });

  return (
    <div className="bsc-card">
      <div className="bc-head bsc-head">
        <h3>IM 通道 · {loaded ? rows.length : "…"}</h3>
      </div>
      {!loaded ? (
        <div className="bsc-note">正在加载 IM 通道…</div>
      ) : rows.length === 0 ? (
        <div className="bsc-empty">
          <span className="bsc-note">这个 Bot 还没有接入 IM 通道。</span>
          {onOpenChannelCenter ? (
            <button type="button" className="cm-btn cm-btn-sm" onClick={onOpenChannelCenter}>
              去通道中心接入
            </button>
          ) : null}
        </div>
      ) : (
        <>
          <ul className="bsc-list">
            {rows.map((row) => (
              <li key={row.key} className="bsc-row">
                <div className="bsc-row-main">
                  <span className="bsc-row-name" title={row.title || row.name}>{row.name}</span>
                  <span className="bsc-tag">{row.typeLabel}</span>
                  <span
                    className={
                      "bsc-status " +
                      (row.status === "运行中" ? "bsc-status--on" : row.status === "已暂停" ? "bsc-status--paused" : "bsc-status--off")
                    }
                  >
                    {row.status}
                  </span>
                </div>
              </li>
            ))}
          </ul>
          <div className="bsc-note">只读展示已绑定到本 Bot 的钉钉机器人、群路由和个人钉钉分身。</div>
        </>
      )}
    </div>
  );
}

