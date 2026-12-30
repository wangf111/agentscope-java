import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { validateChannelWizardStep } from "./src/channelWizard.ts";

describe("validateChannelWizardStep", () => {
  it("blocks create step 1 when App Key or App Secret is empty", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 1,
        editing: false,
        defaultAgentId: "bot-1",
        appKey: "",
        appSecret: "",
      }),
      "请填写默认接待 Bot、App Key 和 App Secret。",
    );
  });

  it("blocks create step 1 when default bot is missing", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 1,
        editing: false,
        defaultAgentId: "",
        appKey: "ak",
        appSecret: "as",
      }),
      "请填写默认接待 Bot、App Key 和 App Secret。",
    );
  });

  it("lets create step 1 continue when bot and credentials are filled", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 1,
        editing: false,
        defaultAgentId: "bot-1",
        appKey: "ak",
        appSecret: "as",
      }),
      null,
    );
  });

  it("lets edit step 1 continue with blank secrets", () => {
    assert.equal(
      validateChannelWizardStep({
        step: 1,
        editing: true,
        defaultAgentId: "bot-1",
        appKey: "",
        appSecret: "",
      }),
      null,
    );
  });
});
