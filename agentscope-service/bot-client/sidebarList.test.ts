import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { listedSidebarBots } from "./src/sidebarList.ts";

describe("listedSidebarBots", () => {
  const bots = [
    { agent_id: "bot-primary", name: "集团秘书长" },
    { agent_id: "bot-dean", name: "院长" },
    { agent_id: "bot-doc", name: "文档" },
  ];

  it("keeps the primary bot out of the conversation list", () => {
    assert.deepEqual(
      listedSidebarBots(bots, "bot-primary").map((bot) => bot.agent_id),
      ["bot-dean", "bot-doc"],
    );
  });

  it("returns every bot when there is no primary bot", () => {
    assert.deepEqual(
      listedSidebarBots(bots, "").map((bot) => bot.agent_id),
      ["bot-primary", "bot-dean", "bot-doc"],
    );
  });
});
