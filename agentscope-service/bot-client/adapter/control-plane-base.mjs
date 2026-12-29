// adapter 内所有服务地址与回调端口的唯一解析入口。
// 控制面优先级：PLAZA_CONTROL_BASE > JAVA_CONTROL_BASE >
// 兼容旧别名 AISTIO_CONTROL_URL > CONTROL_BASE > JAVA_BASE > http://localhost:28080。

const initialGateway = process.env.JAVA_BASE || "http://localhost:28080";
const initialDataplane = process.env.JAVA_DATA_BASE || "http://localhost:18082";

function clean(value) {
  return String(value).replace(/\/+$/, "");
}

export function resolveControlPlaneBase(env = process.env, explicitBase = "") {
  return clean(
    explicitBase ||
      env.PLAZA_CONTROL_BASE ||
      env.JAVA_CONTROL_BASE ||
      env.AISTIO_CONTROL_URL ||
      env.CONTROL_BASE ||
      env.JAVA_BASE ||
      (env === process.env ? initialGateway : "http://localhost:28080"),
  );
}

export function resolveGatewayBase(env = process.env, explicitBase = "") {
  return clean(explicitBase || env.JAVA_BASE || (env === process.env ? initialGateway : "http://localhost:28080"));
}

export function resolveDataplaneBase(env = process.env) {
  return clean(env.DATAPLANE_BASE || env.JAVA_DATA_BASE || initialDataplane);
}

export function resolveDataplaneSessionBase() {
  return clean(initialDataplane);
}

export function resolvePublicBase(env = process.env) {
  return clean(env.BOT_PUBLIC_BASE || "http://localhost:52774");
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
  return clean(env.BOT_ADAPTER || "http://127.0.0.1:" + resolveAdapterPort(env));
}
