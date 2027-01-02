import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";

const panel = fs.readFileSync(new URL("./src/DelegationPanel.tsx", import.meta.url), "utf8");
const app = fs.readFileSync(new URL("./src/App.tsx", import.meta.url), "utf8");
const css = fs.readFileSync(new URL("./src/styles.css", import.meta.url), "utf8");

test("delegation panel is mounted under the 1:1 header and stays collapsed by default", () => {
  assert.match(app, /<DelegationPanel agentId=\{agentId\} \/>/);
  assert.match(panel, /useState\(false\)/);
  assert.match(panel, /后台协作进行中/);
  assert.match(panel, /停止协作/);
  assert.match(panel, /process-panel delegation-panel/);
});

test("delegation panel adds no inline style or native dialog", () => {
  assert.equal(panel.includes("style="), false);
  assert.equal(/window\.(alert|confirm|prompt)\s*\(/.test(panel), false);
  assert.match(css, /\.delegation-bar/);
  assert.match(css, /\.delegation-stop/);
});

const apiSrc = fs.readFileSync(new URL("./src/api.ts", import.meta.url), "utf8");

test("delegation panel supports parallel layout and restrained resume button", () => {
  assert.match(panel, /后台协作进行中（并行）/);
  assert.match(panel, /delegation-steps-grid/);
  assert.match(panel, /delegation-resume-btn/);
  assert.match(panel, /续跑/);
  assert.match(panel, /interrupted:\s*"已中断"/);
  assert.match(panel, /isDelegationResumable/);
  assert.match(apiSrc, /resumeDelegation/);
  assert.match(apiSrc, /\/delegations\/\$\{encodeURIComponent\(delegationId\)\}\/resume/);
  assert.match(css, /\.delegation-resume/);
  assert.match(css, /\.delegation-steps-grid/);
  assert.equal(panel.includes("dangerouslySetInnerHTML"), false);
});
