import { resolveSelftestAdapterBase } from "./control-plane-base.mjs";
const BASE = resolveSelftestAdapterBase();

async function req(path, { method = "GET", token, body, form } = {}) {
  const headers = {};
  if (token) headers.Authorization = `Bearer ${token}`;
  let payload;
  if (form) {
    payload = form;
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }
  const response = await fetch(`${BASE}${path}`, { method, headers, body: payload });
  const text = await response.text();
  let data = text;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = text;
  }
  if (!response.ok) {
    throw new Error(`${method} ${path} -> ${response.status} ${typeof data === "string" ? data : JSON.stringify(data)}`);
  }
  return data;
}

function assert(cond, message) {
  if (!cond) throw new Error(message);
}

const results = [];
function pass(name) {
  results.push(`PASS ${name}`);
  console.log(`PASS ${name}`);
}

const login = await req("/bot-plaza/auth/login", {
  method: "POST",
  body: { username: "admin", password: "admin" },
});
assert(login.token, "login missing token");
pass("login");
const token = login.token;

const creds = await req("/credential/", { token });
assert((creds.credentials || []).length > 0, "credentials empty");
pass("credentials");

const home = await req("/bot-plaza/home", { token });
assert(home.primary_bot_id, "missing primary bot");
assert((home.bots || []).length > 0, "home bots empty");
pass(`home bots=${home.bots.length} primary=${home.primary_bot_id}`);

const templates = await req("/bot-plaza/templates", { token });
assert((templates.items || []).length >= 5, "templates missing");
pass("templates");

const created = await req("/bot-plaza/bots", {
  method: "POST",
  token,
  body: { template_id: "tpl-doc", name: `文档自测${Date.now().toString().slice(-4)}` },
});
assert(created.agent_id && created.session_id, "create bot failed");
pass(`create bot ${created.agent_id}`);

const detail = await req(`/bot-plaza/bots/${created.agent_id}`, { token });
assert(detail.session_id, "bot detail missing session");
pass("bot detail");

await req(`/bot-plaza/bots/${created.agent_id}`, {
  method: "PATCH",
  token,
  body: { name: `${created.name}-改名`, summary: "自测简介", rules: "先给结论", avatar_url: "" },
});
const renamed = await req(`/bot-plaza/bots/${created.agent_id}`, { token });
assert(renamed.name.endsWith("-改名"), "rename failed");
pass("rename bot");

await req(`/bot-plaza/bots/${created.agent_id}/preference`, {
  method: "POST",
  token,
  body: { content: "回复尽量短" },
});
pass("preference");

const folder = await req("/bot-plaza/folders", { method: "POST", token, body: { name: "自测分组" } });
await req("/bot-plaza/folders/move", {
  method: "POST",
  token,
  body: { item_type: "bot", item_id: created.agent_id, folder_id: folder.id },
});
await req(`/bot-plaza/folders/${folder.id}`, { method: "PATCH", token, body: { name: "自测分组2" } });
pass("folders");

await req("/bot-plaza/sidebar", {
  method: "POST",
  token,
  body: { item_type: "bot", item_id: created.agent_id, pinned: true },
});
pass("sidebar pin");

const listing = await req("/bot-plaza/listings", {
  method: "POST",
  token,
  body: { agent_id: created.agent_id, name: renamed.name, summary: "自测上架" },
});
assert(listing.id, "listing failed");
await req("/bot-plaza/reviews", { token });
await req(`/bot-plaza/listings/${listing.id}/review`, {
  method: "POST",
  token,
  body: { decision: "approve" },
});
const listings = await req("/bot-plaza/listings?q=", { token });
assert((listings.items || []).some((item) => item.id === listing.id), "published listing missing");
await req(`/bot-plaza/listings/${listing.id}/subscribe`, { method: "POST", token });
await req(`/bot-plaza/listings/${listing.id}/rating`, { method: "POST", token, body: { score: 5, comment: "ok" } });
await req(`/bot-plaza/listings/${listing.id}/unsubscribe`, { method: "POST", token });
pass("plaza listing/review/subscribe/rate");

const form = new FormData();
form.append("file", new Blob(["hello bot"], { type: "text/plain" }), "note.txt");
const uploaded = await req(`/bot-plaza/bots/${created.agent_id}/files`, { method: "POST", token, form });
assert(uploaded.path === "inbox/note.txt", "upload path mismatch");
const artifacts = await req(`/bot-plaza/bots/${created.agent_id}/artifacts`, { token });
assert((artifacts.items || []).some((item) => item.path === "inbox/note.txt"), "artifact missing");
const content = await req(
  `/bot-plaza/bots/${created.agent_id}/artifacts/content?path=${encodeURIComponent("inbox/note.txt")}`,
  { token },
);
assert(String(content).includes("hello bot"), "artifact content mismatch");
pass("files/artifacts");

const primary = await req(`/bot-plaza/bots/${home.primary_bot_id}`, { token });
await req("/chat/", {
  method: "POST",
  token,
  body: {
    agent_id: home.primary_bot_id,
    session_id: primary.session_id,
    input: { name: "user", role: "user", content: [{ type: "text", text: "请只回复：自测通过" }] },
  },
});
let messages = { messages: [], is_running: true };
const deadline = Date.now() + 90000;
while (Date.now() < deadline) {
  messages = await req(`/sessions/${primary.session_id}/messages?agent_id=${home.primary_bot_id}`, { token });
  const last = (messages.messages || []).at(-1);
  if (!messages.is_running && last?.role === "assistant") break;
  await new Promise((resolve) => setTimeout(resolve, 1000));
}
assert(!messages.is_running, "chat still running");
assert((messages.messages || []).some((item) => item.role === "assistant"), "no assistant reply");
pass(`chat reply messages=${messages.messages.length}`);

await req(`/bot-plaza/bots/${home.primary_bot_id}/inbox`, { method: "POST", token });
await req(`/bot-plaza/inbox/bot/${home.primary_bot_id}/unread`, { method: "POST", token });
await req(`/bot-plaza/inbox/bot/${home.primary_bot_id}/read`, { method: "POST", token });
pass("inbox");

const group = await req("/bot-plaza/groups", {
  method: "POST",
  token,
  body: { name: `自测群${Date.now().toString().slice(-4)}`, member_bot_ids: [home.primary_bot_id, created.agent_id] },
});
await req(`/bot-plaza/groups/${group.group.id}/messages`, {
  method: "POST",
  token,
  body: { content: "请只回复：群聊自测", mention_bot_ids: [created.agent_id] },
});
let groupDetail = group;
const groupDeadline = Date.now() + 90000;
while (Date.now() < groupDeadline) {
  groupDetail = await req(`/bot-plaza/groups/${group.group.id}`, { token });
  if ((groupDetail.messages || []).some((item) => item.sender_type === "bot")) break;
  await new Promise((resolve) => setTimeout(resolve, 1000));
}
assert((groupDetail.messages || []).some((item) => item.sender_type === "bot"), "group bot reply missing");
pass("group chat");

const thread = await req("/bot-plaza/threads", {
  method: "POST",
  token,
  body: { bot_a: home.primary_bot_id, bot_b: created.agent_id, content: "请只回复：互聊自测" },
});
let threadDetail = thread;
const threadDeadline = Date.now() + 120000;
while (Date.now() < threadDeadline) {
  threadDetail = await req(`/bot-plaza/threads/${thread.thread.id}`, { token });
  if ((threadDetail.messages || []).length >= 2) break;
  await new Promise((resolve) => setTimeout(resolve, 1000));
}
assert((threadDetail.messages || []).length >= 2, "thread replies missing");
pass("bot thread");

let scheduleOk = false;
try {
  const schedule = await req("/schedule/", {
    method: "POST",
    token,
    body: {
      name: `${renamed.name} 例行任务`,
      description: "客户端创建的例行任务",
      cron_expression: "*/30 9-21 * * *",
      timezone: "Asia/Shanghai",
      agent_id: created.agent_id,
      enabled: true,
    },
  });
  const listed = await req("/schedule/", { token });
  assert((listed.schedules || listed.items || []).some((item) => item.id === schedule.id), "schedule list missing");
  await req(`/schedule/${schedule.id}`, { method: "PATCH", token, body: { enabled: false } });
  scheduleOk = true;
  pass("schedules");
} catch (error) {
  console.log(`FAIL schedules: ${error.message}`);
}

await req("/bot-plaza/primary", { method: "POST", token, body: { agent_id: home.primary_bot_id } });
await req(`/bot-plaza/bots/${created.agent_id}`, { method: "DELETE", token });
await req(`/bot-plaza/folders/${folder.id}`, { method: "DELETE", token });
await req(`/bot-plaza/groups/${group.group.id}`, { method: "DELETE", token });
await req(`/bot-plaza/threads/${thread.thread.id}`, { method: "DELETE", token });
pass("cleanup delete");

if (!scheduleOk) process.exitCode = 1;
console.log(`DONE ${results.length} checks`);
