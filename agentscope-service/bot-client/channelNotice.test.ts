import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { channelNoticeHost } from "./src/channelNotice.ts";

describe("channelNoticeHost", () => {
  it("puts validation errors inside the open channel modal", () => {
    assert.equal(
      channelNoticeHost(true, { kind: "err", text: "新建企业钉钉通道必须填写 App Key 和 App Secret。" }),
      "modal",
    );
  });

  it("keeps success messages on the channel page after the modal closes", () => {
    assert.equal(
      channelNoticeHost(false, { kind: "ok", text: "企业钉钉通道已创建（默认停用，核对无误后可启用）。" }),
      "page",
    );
  });

  it("hides the notice when there is nothing to show", () => {
    assert.equal(channelNoticeHost(true, null), null);
    assert.equal(channelNoticeHost(false, null), null);
  });
});
