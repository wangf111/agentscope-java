import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { validateChannelWizardStep } from "./src/channelWizard.ts";

describe("validateChannelWizardStep", () => {
  it("blocks create step 1 when default bot is missing", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 1,
        editing: false,
        defaultAgentId: "",
        appKey: "",
        appSecret: "",
      }),
      "请先选择要接待的 Bot。",
    );
  });

  it("lets create step 1 continue when a bot is selected", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 1,
        editing: false,
        defaultAgentId: "bot-1",
        appKey: "",
        appSecret: "",
      }),
      null,
    );
  });

  it("blocks create step 2 when App Key or App Secret is empty", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 2,
        editing: false,
        defaultAgentId: "bot-1",
        appKey: "",
        appSecret: "",
      }),
      "请填写钉钉应用的 App Key 和 App Secret。",
    );
  });

  it("lets create step 2 continue when credentials are filled", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 2,
        editing: false,
        defaultAgentId: "bot-1",
        appKey: "ak",
        appSecret: "as",
      }),
      null,
    );
  });

  it("lets edit step 2 continue with blank secrets", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 2,
        editing: true,
        defaultAgentId: "bot-1",
        appKey: "",
        appSecret: "",
      }),
      null,
    );
  });
});
