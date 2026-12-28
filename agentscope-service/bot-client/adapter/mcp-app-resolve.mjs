// Normalize unmatched MCP App resolve responses so browsers do not log HTTP 404.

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
  if (code === 404 || code === 405) {
    return {
      status: 200,
      body: JSON.stringify(unmatchedMcpAppResolveBody(toolName)),
      contentType: "application/json; charset=utf-8",
    };
  }
  return { status: code, body: bodyText, contentType: null };
}
