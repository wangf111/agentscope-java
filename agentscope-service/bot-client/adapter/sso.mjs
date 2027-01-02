import { resolvePublicBase } from "./control-plane-base.mjs";
import { randomUUID } from "node:crypto";
import fs from "node:fs";

const DEFAULT_AUTH_URI = "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/authorize";
const DEFAULT_TOKEN_URI = "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/accessToken";
const DEFAULT_PROFILE_URI = "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/profile";

const USER_NAME_PATHS = [
  ["id"],
  ["attributes", "account_no"],
  ["userName"],
  ["username"],
  ["attributes", "username"],
  ["attributes", "employeeNo"],
];

const EMPLOYEE_NO_PATHS = [
  ["attributes", "account_no"],
  ["attributes", "employeeNo"],
  ["attributes", "jobNumber"],
  ["attributes", "workNo"],
  ["employeeNo"],
  ["jobNumber"],
  ["workNo"],
  ["id"],
];

const REAL_NAME_PATHS = [
  ["attributes", "realName"],
  ["attributes", "cn"],
  ["attributes", "displayName"],
  ["attributes", "name"],
  ["realName"],
  ["displayName"],
  ["name"],
];

const EMAIL_PATHS = [
  ["attributes", "email"],
  ["attributes", "mail"],
  ["email"],
  ["mail"],
];

const DEPARTMENT_PATHS = [
  ["attributes", "department"],
  ["attributes", "deptName"],
  ["attributes", "orgName"],
  ["attributes", "departmentName"],
  ["department"],
  ["deptName"],
  ["orgName"],
  ["departmentName"],
];

const DINGTALK_UNION_ID_PATHS = [
  ["attributes", "dingtalkUnionId"],
  ["attributes", "dingtalk_union_id"],
  ["attributes", "unionId"],
  ["dingtalkUnionId"],
  ["dingtalk_union_id"],
];

const DINGTALK_STAFF_ID_PATHS = [
  ["attributes", "dingtalkStaffId"],
  ["attributes", "dingtalk_staff_id"],
  ["attributes", "staffId"],
  ["dingtalkStaffId"],
  ["dingtalk_staff_id"],
];

const EXTERNAL_SUB_PATHS = [
  ["id"],
  ["sub"],
  ["attributes", "account_no"],
  ["userName"],
];

function textAt(root, path) {
  let current = root;
  for (const segment of path) {
    if (!current || typeof current !== "object") return "";
    current = current[segment];
  }
  if (current == null || typeof current === "object") return "";
  return String(current).trim();
}

function firstText(root, paths) {
  for (const path of paths) {
    const text = textAt(root, path);
    if (text) return text;
  }
  return "";
}

function readYamlValue(text, key) {
  const match = text.match(new RegExp(`^\\s*${key}:\\s*(.+)$`, "m"));
  return match ? match[1].trim().replace(/^['"]|['"]$/g, "") : "";
}

export function loadUmsConfig() {
  const config = {
    clientId: process.env.OAUTH2_UMS_CLIENT_ID || "",
    clientSecret: process.env.OAUTH2_UMS_CLIENT_SECRET || "",
    authorizationUri: process.env.OAUTH2_UMS_AUTHORIZATION_URI || DEFAULT_AUTH_URI,
    tokenUri: process.env.OAUTH2_UMS_TOKEN_URI || DEFAULT_TOKEN_URI,
    profileUri: process.env.OAUTH2_UMS_USER_INFO_URI || DEFAULT_PROFILE_URI,
    publicBase: "",
  };
  const explicitFile = String(process.env.SSO_CONFIG_FILE || "").trim();
  if ((!config.clientId || !config.clientSecret) && explicitFile && fs.existsSync(explicitFile)) {
    const text = fs.readFileSync(explicitFile, "utf8");
    config.clientId = config.clientId || readYamlValue(text, "client-id");
    config.clientSecret = config.clientSecret || readYamlValue(text, "client-secret");
  }
  const ssoEnabled = Boolean(config.clientId && config.clientSecret);
  config.publicBase = resolvePublicBase(process.env, { required: ssoEnabled });
  config.redirectUri =
    process.env.OAUTH2_UMS_REDIRECT_URI ||
    (config.publicBase ? `${config.publicBase}/bot-plaza/auth/sso/callback` : "");
  return config;
}

export function extractUmsProfile(body) {
  const username = firstText(body, USER_NAME_PATHS);
  if (!username) {
    throw new Error("IAM 未返回用户名");
  }
  return {
    username,
    employeeNo: firstText(body, EMPLOYEE_NO_PATHS) || username,
    displayName: firstText(body, REAL_NAME_PATHS) || username,
    email: firstText(body, EMAIL_PATHS),
    department: firstText(body, DEPARTMENT_PATHS),
    dingtalkUnionId: firstText(body, DINGTALK_UNION_ID_PATHS),
    dingtalkStaffId: firstText(body, DINGTALK_STAFF_ID_PATHS),
    externalSub: firstText(body, EXTERNAL_SUB_PATHS) || username,
  };
}

export function buildAuthorizeUrl({ authorizationUri, clientId, redirectUri, state }) {
  const url = new URL(authorizationUri);
  url.searchParams.set("response_type", "code");
  url.searchParams.set("client_id", clientId);
  url.searchParams.set("redirect_uri", redirectUri);
  url.searchParams.set("state", state);
  return url.toString();
}

export function parseTokenPayload(text) {
  const raw = String(text || "").trim();
  let data = null;
  if (raw.startsWith("{")) {
    data = JSON.parse(raw);
  } else if (raw.includes("access_token=")) {
    data = Object.fromEntries(new URLSearchParams(raw));
  }
  const accessToken = String(data?.access_token || "").trim();
  if (!accessToken) {
    throw new Error("IAM token response does not contain access_token");
  }
  return { accessToken, expiresIn: Number(data.expires_in) || 3600 };
}

export function createSsoSession() {
  const states = new Map();
  const tickets = new Map();
  return {
    issueState() {
      const state = randomUUID();
      states.set(state, Date.now() + 10 * 60 * 1000);
      return state;
    },
    takeState(state) {
      const expires = states.get(state);
      states.delete(state);
      return Boolean(expires && expires > Date.now());
    },
    issueTicket(payload) {
      const ticket = randomUUID();
      tickets.set(ticket, { payload, expires: Date.now() + 2 * 60 * 1000 });
      return ticket;
    },
    takeTicket(ticket) {
      const item = tickets.get(ticket);
      tickets.delete(ticket);
      if (!item || item.expires < Date.now()) return null;
      return item.payload;
    },
  };
}

export function consumeState(session, state) {
  return session.takeState(state);
}

export function issueTicket(session, payload) {
  return session.issueTicket(payload);
}

export function consumeTicket(session, ticket) {
  return session.takeTicket(ticket);
}

async function readText(response) {
  const text = await response.text();
  if (text.length > 64 * 1024) {
    throw new Error("IAM 响应过大");
  }
  return text;
}

export async function exchangeUmsCode(config, code) {
  const params = new URLSearchParams({
    client_id: config.clientId,
    client_secret: config.clientSecret,
    code,
    redirect_uri: config.redirectUri,
  });
  const getUrl = `${config.tokenUri}${config.tokenUri.includes("?") ? "&" : "?"}${params}`;
  let payload = await readText(await fetch(getUrl, { headers: { Accept: "application/json" } }));
  try {
    return parseTokenPayload(payload);
  } catch {
    params.set("grant_type", "authorization_code");
    payload = await readText(
      await fetch(config.tokenUri, {
        method: "POST",
        headers: {
          Accept: "application/json",
          "Content-Type": "application/x-www-form-urlencoded",
        },
        body: params,
      }),
    );
    return parseTokenPayload(payload);
  }
}

export async function fetchUmsProfile(config, accessToken) {
  const url = `${config.profileUri}${config.profileUri.includes("?") ? "&" : "?"}access_token=${encodeURIComponent(accessToken)}`;
  const text = await readText(await fetch(url, { headers: { Accept: "application/json" } }));
  return extractUmsProfile(JSON.parse(text));
}
