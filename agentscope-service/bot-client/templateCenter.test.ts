import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";

const portal = fs.readFileSync(new URL("./src/BotPlazaPortalView.tsx", import.meta.url), "utf8");
const app = fs.readFileSync(new URL("./src/App.tsx", import.meta.url), "utf8");
const api = fs.readFileSync(new URL("./src/api.ts", import.meta.url), "utf8");
const footer = fs.readFileSync(new URL("./src/SidebarFooter.tsx", import.meta.url), "utf8");

test("template center renames the portal without changing backend paths", () => {
  assert.match(footer, /label: "模板中心"/);
  assert.match(portal, /模板中心/);
  assert.match(portal, /bp-title">模板中心/);
  assert.match(api, /\/bot-plaza\/portal\/listings/);
  assert.match(api, /portalDirectPublish/);
  assert.match(api, /portalPatchListing/);
});

test("regular employees can save their own bot as a template", () => {
  assert.match(app, /保存为模板/);
  assert.match(app, /portalDirectPublish\(\{ agent_id/);
  assert.match(portal, /保存为模板/);
  assert.match(portal, /portalDirectPublish/);
});

test("template cards show rules and reference links, and unpublish is author or admin only", () => {
  assert.match(portal, /沟通规则/);
  assert.match(portal, /参考链接/);
  assert.match(portal, /一键复制/);
  assert.match(portal, /item\.publisher_id === home\?\.user\?\.id \|\| isAdmin/);
  assert.match(portal, /下架/);
  assert.doesNotMatch(portal, /style=/);
  assert.doesNotMatch(portal, /dangerouslySetInnerHTML/);
  assert.doesNotMatch(app.slice(app.indexOf("保存为模板") - 400, app.indexOf("保存为模板") + 200), /style=/);
});
