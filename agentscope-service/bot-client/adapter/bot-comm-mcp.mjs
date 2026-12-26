// Streamable HTTP MCP endpoint for Bot-to-Bot communication tools.
import { createHmac, timingSafeEqual } from "node:crypto";

export function signBotCommToken({ userId, fromBotId, sessionId = "", ttlSec = 3600 }, secret) {
  const payload = {
    userId: String(userId || ""),
    fromBotId: String(fromBotId || ""),
    sessionId: String(sessionId || ""),
    exp: Math.floor(Date.now() / 1000) + ttlSec,
  };
  const payloadB64 = Buffer.from(JSON.stringify(payload), "utf8").toString("base64url");
  const sigB64 = createHmac("sha256", String(secret)).update(payloadB64).digest("base64url");
  return `${payloadB64}.${sigB64}`;
}

export function verifyBotCommToken(token, secret) {
  if (!token || !secret) return null;
  const parts = String(token).split(".");
  if (parts.length !== 2) return null;
  const [payloadB64, sigB64] = parts;
  const expected = createHmac("sha256", String(secret)).update(payloadB64).digest();
  let actual;
  try {
    actual = Buffer.from(sigB64, "base64url");
  } catch {
    return null;
  }
  if (actual.length !== expected.length || !timingSafeEqual(actual, expected)) {
    return null;
  }
  try {
    const payload = JSON.parse(Buffer.from(payloadB64, "base64url").toString("utf8"));
    if (!payload.userId || !payload.fromBotId) return null;
    if (payload.exp && Date.now() / 1000 > Number(payload.exp)) return null;
    return payload;
  } catch {
    return null;
  }
}

export const BOT_COMM_TOOLS = [
  {
    name: "bot_list",
    description: "列出当前用户可见且允许通信的其他 Bot 列表。",
    inputSchema: { type: "object", properties: {}, additionalProperties: false },
  },
  {
    name: "bot_send",
    description:
      "向同一用户可见的另一个 Bot 异步发送消息。priority=true 会异步唤醒对方并立即返回 ask_id（不阻塞等待）；priority=false 静默留存待对方下次轮次读取。",
    inputSchema: {
      type: "object",
      properties: {
        to_bot_id: { type: "string", description: "目标 Bot ID" },
        message: { type: "string", description: "发送给对方的消息内容" },
        priority: { type: "boolean", description: "true=异步唤醒，false=静默留存", default: true },
        replying_to: { type: "string", description: "可选，回复某条 ask_id" },
      },
      required: ["to_bot_id", "message"],
    },
  },
  {
    name: "bot_inbox",
    description: "读取当前 Bot 尚未处理的其他 Bot 发来的消息。",
    inputSchema: {
      type: "object",
      properties: {
        limit: { type: "integer", minimum: 1, maximum: 50, default: 20 },
      },
    },
  },
  {
    name: "group_post",
    description: "在指定工作群中以当前 Bot 身份发帖，并按群内 @Bot 规则触发下游接力。",
    inputSchema: {
      type: "object",
      properties: {
        group_id: { type: "string", description: "群 ID" },
        message: { type: "string", description: "发言内容，可用 @名字 点名其他 Bot" },
      },
      required: ["group_id", "message"],
    },
  },
];

function rpcResult(res, id, result) {
  res.writeHead(200, { "Content-Type": "application/json; charset=utf-8", "Cache-Control": "no-store" });
  res.end(JSON.stringify({ jsonrpc: "2.0", id: id ?? null, result }));
}

function rpcError(res, id, code, message, httpStatus = 200) {
  res.writeHead(httpStatus, { "Content-Type": "application/json; charset=utf-8", "Cache-Control": "no-store" });
  res.end(JSON.stringify({ jsonrpc: "2.0", id: id ?? null, error: { code, message } }));
}

export async function handleBotCommMcpRequest(req, res, { orchestrator, secret, resolveUserById, readJson }) {
  const token = String(req.headers["x-bot-comm-token"] || "");
  const claims = verifyBotCommToken(token, secret);
  if (!claims) {
    rpcError(res, null, -32001, "Invalid or expired X-Bot-Comm-Token", 401);
    return;
  }

  let body;
  try {
    body = await readJson(req);
  } catch (err) {
    rpcError(res, null, -32700, `Parse error: ${err.message}`, 400);
    return;
  }

  const { id, method, params } = body || {};
  if (method === "initialize") {
    rpcResult(res, id, {
      protocolVersion: "2024-11-05",
      serverInfo: { name: "plaza-bot-comm", version: "1.0.0" },
      capabilities: { tools: {} },
    });
    return;
  }
  if (method === "notifications/initialized" || method === "ping") {
    rpcResult(res, id, {});
    return;
  }
  if (method === "tools/list") {
    rpcResult(res, id, { tools: BOT_COMM_TOOLS });
    return;
  }
  if (method === "tools/call") {
    const toolName = params?.name;
    const args = params?.arguments || {};
    const user = await resolveUserById(claims.userId);
    if (!user) {
      rpcError(res, id, -32002, `User context not available for ${claims.userId}`);
      return;
    }
    try {
      let data;
      // Sender identity (claims.fromBotId) is strictly platform-signed; never trust model-supplied from_bot_id.
      if (toolName === "bot_list") {
        data = await orchestrator.botList(user);
      } else if (toolName === "bot_send") {
        data = await orchestrator.botSend({
          user,
          fromBotId: claims.fromBotId,
          toBotId: String(args.to_bot_id || ""),
          message: String(args.message || ""),
          priority: args.priority === undefined ? true : Boolean(args.priority),
          replyingTo: String(args.replying_to || ""),
        });
      } else if (toolName === "bot_inbox") {
        data = await orchestrator.botInbox(user, claims.fromBotId, Number(args.limit || 20));
      } else if (toolName === "group_post") {
        data = await orchestrator.postBotGroupMessage(
          user,
          String(args.group_id || ""),
          claims.fromBotId,
          String(args.message || ""),
        );
      } else {
        rpcError(res, id, -32601, `Unknown tool: ${toolName}`);
        return;
      }
      rpcResult(res, id, {
        content: [{ type: "text", text: JSON.stringify(data) }],
        isError: false,
      });
    } catch (err) {
      rpcResult(res, id, {
        content: [{ type: "text", text: JSON.stringify({ error: err.message, status: err.status || 500 }) }],
        isError: true,
      });
    }
    return;
  }

  rpcError(res, id, -32601, `Method not found: ${method}`);
}
