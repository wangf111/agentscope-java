const AUTH_SCHEME_RE = /^\s*(bearer|basic|token)\s+(.+)$/i;
const PLACEHOLDER_RE = /\{\{\s*[a-zA-Z0-9_.-]+\s*\}\}/g;
const HARDCODED_SECRET_RE = /(sk-[a-z0-9_-]{8,}|ghp_[a-z0-9]{10,}|gho_[a-z0-9]{10,}|github_pat_[a-z0-9_]{10,}|xox[baprs]-[a-z0-9-]{10,}|akia[0-9a-z]{12,}|aiza[0-9a-z_-]{16,})/i;

const SENSITIVE_HEADER_KEYWORDS = [
  "authorization",
  "proxy-authorization",
  "x-api-key",
  "api-key",
  "apikey",
  "api_key",
  "token",
  "secret",
  "password",
  "passwd",
  "cookie",
  "credential",
  "x-auth",
  "x-access",
];

export function isSensitiveConnectorHeaderKey(key) {
  const lower = String(key || "").trim().toLowerCase();
  if (!lower) return false;
  return SENSITIVE_HEADER_KEYWORDS.some((kw) => lower.includes(kw));
}

function isPlaceholderOnly(raw) {
  const trimmed = String(raw ?? "").trim();
  if (!trimmed) return true;
  return trimmed.replace(PLACEHOLDER_RE, "").trim() === "";
}

export function maskConnectorHeaderValue(key, raw) {
  if (typeof raw !== "string") return raw;
  const trimmed = raw.trim();
  if (!trimmed) return raw;
  const schemeMatch = AUTH_SCHEME_RE.exec(trimmed);
  if (schemeMatch) {
    const scheme = schemeMatch[1];
    const rest = schemeMatch[2].trim();
    if (isPlaceholderOnly(rest)) return raw;
    if (
      isSensitiveConnectorHeaderKey(key) ||
      HARDCODED_SECRET_RE.test(rest.replace(PLACEHOLDER_RE, ""))
    ) {
      return `${scheme} ****`;
    }
    return raw;
  }
  if (isSensitiveConnectorHeaderKey(key)) {
    if (isPlaceholderOnly(trimmed)) return raw;
    return "****";
  }
  if (HARDCODED_SECRET_RE.test(trimmed.replace(PLACEHOLDER_RE, ""))) {
    return "****";
  }
  return raw;
}

export function maskConnectorHeadersTemplate(headers) {
  if (!headers || typeof headers !== "object" || Array.isArray(headers)) {
    return headers;
  }
  const out = {};
  for (const [k, v] of Object.entries(headers)) {
    out[k] = maskConnectorHeaderValue(k, v);
  }
  return out;
}

export function sanitizeConnectorTemplateResponse(tpl) {
  if (!tpl || typeof tpl !== "object") return tpl;
  const next = { ...tpl };
  if (next.headersTemplate && typeof next.headersTemplate === "object") {
    next.headersTemplate = maskConnectorHeadersTemplate(next.headersTemplate);
  }
  if (next.headers_template && typeof next.headers_template === "object") {
    next.headers_template = maskConnectorHeadersTemplate(next.headers_template);
  }
  if (next.queryParamsTemplate && typeof next.queryParamsTemplate === "object") {
    next.queryParamsTemplate = maskConnectorHeadersTemplate(next.queryParamsTemplate);
  }
  if (next.query_params_template && typeof next.query_params_template === "object") {
    next.query_params_template = maskConnectorHeadersTemplate(next.query_params_template);
  }
  return next;
}

export function sanitizeConnectorSubmissionResponse(sub) {
  if (!sub || typeof sub !== "object") return sub;
  const next = { ...sub };
  if (next.manifest && typeof next.manifest === "object") {
    next.manifest = sanitizeConnectorTemplateResponse(next.manifest);
  }
  return next;
}
