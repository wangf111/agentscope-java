import test, { after } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const cacheDir = mkdtempSync(join(tmpdir(), "sidebar-apps-"));
const vite = await createServer({
  cacheDir,
  configFile: false,
  esbuild: { jsx: "automatic" },
  root: new URL(".", import.meta.url).pathname,
  logLevel: "silent",
  server: { middlewareMode: true, hmr: false, ws: false },
  appType: "custom",
  optimizeDeps: { noDiscovery: true, include: [] },
});
after(async () => { await vite.close(); rmSync(cacheDir, { recursive: true, force: true }); });

const { SidebarFooter, subscribeSidebarMenuDismissal } = await vite.ssrLoadModule("/src/SidebarFooter.tsx");

const common = ["Bot 广场", "连接器中心", "通道中心", "我的记忆", "模板中心", "共享资料库", "模型配置", "用量统计"];
const adminOnly = ["配额与审计", "成员与角色管理", "客户端发版"];
const ids = ["plaza", "connectors", "channel-center", "user-memory", "template-center", "shared-kb", "model-config", "usage", "quota-audit", "admin-roles", "desktop-releases"];

function render(role: string, initialOpen: "apps" | "user" | null, currentView = "bot") {
  const actions = Object.fromEntries(ids.map((id) => [id, () => {}]));
  return renderToStaticMarkup(createElement(SidebarFooter, {
    user: { username: "tester", display_name: "测试用户", enterprise_roles: [role] },
    currentView,
    actions,
    avatar: createElement("span", null, "测"),
    role,
    roleLabel: role,
    onShowHidden: async () => {},
    onLogout: () => {},
    initialOpen,
  }));
}

function menuItems(html: string): string[] {
  return Array.from(html.matchAll(/<button[^>]*role="menuitem"[^>]*>(.*?)<\/button>/g), (match) =>
    match[1].replace(/<[^>]+>/g, "").trim());
}

test("application launcher is collapsed initially and exposes popup semantics", () => {
  const html = render("member", null);
  assert.match(html, /aria-label="应用"[^>]*aria-haspopup="menu"[^>]*aria-expanded="false"/);
  assert.doesNotMatch(html, /role="menu"/);
});

test("application panel shows administrator entries only to administrators", () => {
  for (const role of ["member", "bot_admin", "reviewer"]) {
    const html = render(role, "apps");
    assert.deepEqual(menuItems(html), common, role);
    assert.doesNotMatch(html, /管理后台/);
  }
  const admin = render("admin", "apps");
  assert.deepEqual([...menuItems(admin)].sort(), [...common, ...adminOnly].sort());
  assert.match(admin, /aria-expanded="true"/);
  assert.match(admin, /role="menu" aria-label="应用"/);
});

test("current application module is highlighted with aria-current", () => {
  const html = render("admin", "apps", "connectors");
  const current = Array.from(html.matchAll(/<button[^>]*aria-current="page"[^>]*>(.*?)<\/button>/g));
  assert.equal(current.length, 1);
  assert.match(current[0][0], /side-apps-item active/);
  assert.match(current[0][1], /连接器中心/);
  assert.doesNotMatch(render("admin", "apps", "bot"), /aria-current="page"/);
});

test("avatar menu contains personal actions only and does not repeat application modules", () => {
  const apps = menuItems(render("admin", "apps"));
  const accountHtml = render("admin", "user");
  const account = menuItems(accountHtml);
  assert.equal(new Set(apps).size, apps.length);
  assert.deepEqual(account, ["显示已隐藏会话", "退出登录"]);
  assert.deepEqual(apps.filter((item) => account.includes(item)), []);
  assert.match(accountHtml, /账号 tester/);
  assert.match(accountHtml, /side-account-logout[^>]*>退出登录/);

  const sidebar = fs.readFileSync(new URL("./src/Sidebar.tsx", import.meta.url), "utf8");
  assert.doesNotMatch(sidebar, /side-nav-groups|知识与效率/);
  for (const label of [...common, ...adminOnly]) {
    assert.equal(sidebar.includes(">" + label + "<"), false, label);
  }
});

test("Escape and outside clicks close the panel and restore focus to its trigger", async () => {
  for (const initialOpen of ["apps", "user"] as const) {
    const doc = new EventTarget() as unknown as Document;
    const inside = {} as Node;
    const outside = {} as Node;
    let closed = 0;
    let focused = 0;
    const trigger = {
      contains: (node: Node | null) => (node as unknown) === trigger,
      focus: () => { focused += 1; },
    };
    const unsubscribe = subscribeSidebarMenuDismissal(
      doc,
      { contains: (node: Node | null) => node === inside },
      trigger,
      () => { closed += 1; },
    );
    const key = (value: string) => {
      const event = new Event("keydown", { cancelable: true });
      Object.defineProperty(event, "key", { value });
      doc.dispatchEvent(event);
      return event;
    };
    const click = (target: Node) => {
      const event = new Event("click");
      Object.defineProperty(event, "target", { value: target });
      doc.dispatchEvent(event);
    };

    key("Enter");
    click(inside);
    click(trigger as unknown as Node);
    assert.equal(closed, 0, initialOpen);

    const escape = key("Escape");
    assert.equal(closed, 1, initialOpen);
    assert.equal(focused, 1, initialOpen);
    assert.equal(escape.defaultPrevented, true, initialOpen);

    click(outside);
    assert.equal(closed, 2, initialOpen);
    assert.equal(focused, 2, initialOpen);

    unsubscribe();
    key("Escape");
    click(outside);
    assert.equal(closed, 2, initialOpen);
    assert.equal(focused, 2, initialOpen);
  }

  const footer = fs.readFileSync(new URL("./src/SidebarFooter.tsx", import.meta.url), "utf8");
  assert.match(footer, /return subscribeSidebarMenuDismissal\(document, panel, trigger, \(\) => setOpen\(null\)\)/);
  assert.doesNotMatch(footer, /style=/);
});
