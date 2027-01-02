// adapter 内所有服务地址与回调端口的唯一解析入口。
// 控制面优先级：PLAZA_CONTROL_BASE > JAVA_CONTROL_BASE >
// 兼容旧别名 AISTIO_CONTROL_URL > CONTROL_BASE > JAVA_BASE（无默认回落）。

function clean(value) {
  return String(value).trim().replace(/\/+$/, "");
}

export function requireExplicitHttpUrl(name, raw) {
  const trimmed = String(raw ?? "").trim();
  if (!trimmed) {
    throw new Error(`${name} must be set explicitly to an http(s) URL`);
  }
  let parsed;
  try {
    parsed = new URL(trimmed);
  } catch {
    throw new Error(`${name} must be a valid http(s) URL: ${trimmed}`);
  }
  if ((parsed.protocol !== "http:" && parsed.protocol !== "https:") || !parsed.host) {
    throw new Error(`${name} must be a valid http(s) URL: ${trimmed}`);
  }
  return clean(trimmed);
}

export function resolveControlPlaneBase(env = process.env, explicitBase = "") {
  const raw =
    explicitBase ||
    env.PLAZA_CONTROL_BASE ||
    env.JAVA_CONTROL_BASE ||
    env.AISTIO_CONTROL_URL ||
    env.CONTROL_BASE ||
    env.JAVA_BASE ||
    "";
  return requireExplicitHttpUrl(
    "PLAZA_CONTROL_BASE (or JAVA_CONTROL_BASE / AISTIO_CONTROL_URL / CONTROL_BASE / JAVA_BASE)",
    raw,
  );
}

export function resolveGatewayBase(env = process.env, explicitBase = "") {
  const raw = explicitBase || env.JAVA_BASE || "";
  return requireExplicitHttpUrl("JAVA_BASE", raw);
}

export function resolveDataplaneBase(env = process.env) {
  const raw = env.DATAPLANE_BASE || env.JAVA_DATA_BASE || "";
  return requireExplicitHttpUrl("DATAPLANE_BASE (or JAVA_DATA_BASE)", raw);
}

export function resolveDataplaneSessionBase(env = process.env) {
  return resolveDataplaneBase(env);
}

export function resolvePublicBase(env = process.env, { required = false } = {}) {
  const raw = String(env.BOT_PUBLIC_BASE || "").trim();
  if (!raw) {
    if (required) {
      throw new Error("BOT_PUBLIC_BASE must be set explicitly to an http(s) URL when SSO is enabled");
    }
    return "";
  }
  return requireExplicitHttpUrl("BOT_PUBLIC_BASE", raw);
}

export function resolveAdapterPort(env = process.env) {
  return Number(env.BOT_ADAPTER_PORT || 52775);
}

// 回调地址优先使用当前请求实际接入的本地端口，确保与 adapter 监听端口一致。
export function resolveAdapterBase(req, env = process.env) {
  const actualPort = Number(req?.socket?.localPort || 0);
  return "http://127.0.0.1:" + (actualPort > 0 ? actualPort : resolveAdapterPort(env));
}

export function resolveSelftestAdapterBase(env = process.env) {
  if (String(env.BOT_ADAPTER || "").trim()) {
    return requireExplicitHttpUrl("BOT_ADAPTER", env.BOT_ADAPTER);
  }
  const explicitPort = String(env.BOT_ADAPTER_PORT || "").trim();
  if (!explicitPort || !/^\d+$/.test(explicitPort) || Number(explicitPort) <= 0) {
    throw new Error("BOT_ADAPTER (or BOT_ADAPTER_PORT) must be set explicitly for adapter selftest");
  }
  return "http://127.0.0.1:" + Number(explicitPort);
}
