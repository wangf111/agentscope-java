// MCP Apps are optional UI. Normalize upstream resolve failures so the browser keeps the
// regular tool output without a console error. Adapter-level access checks still apply before proxying.

export function unmatchedMcpAppResolveBody(toolName = "") {
  return {
    supported: false,
    found: false,
    app: null,
    toolName: toolName || "",
  };
}

export function normalizeMcpAppResolveResponse(status, bodyText, toolName = "") {
  const code = Number(status || 0);
  if (code < 200 || code >= 300) {
    return {
      status: 200,
      body: JSON.stringify(unmatchedMcpAppResolveBody(toolName)),
      contentType: "application/json; charset=utf-8",
    };
  }
  return { status: code, body: bodyText, contentType: null };
}
