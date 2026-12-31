import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  CHANNEL_CENTER_TABS,
  channelAskSummary,
  channelStatusLabel,
  dwsRuleSentence,
  dwsStatusLabel,
} from "./src/channelCenterCopy.ts";

describe("channel center copy", () => {
  it("uses plain task names for the three entries", () => {
    assert.equal(CHANNEL_CENTER_TABS.channels, "钉钉机器人");
    assert.equal(CHANNEL_CENTER_TABS.targets, "定时推群");
    assert.equal(CHANNEL_CENTER_TABS.personal, "我的钉钉分身");
  });

  it("describes how people ask the robot in groups", () => {
    assert.equal(channelAskSummary({ allowGroupChat: true }), "群里 @ 机器人即可提问");
    assert.equal(
      channelAskSummary({
        allowGroupChat: true,
        autoAnswerFromKnowledge: true,
        autoAnswerGroups: [{ conversationId: "c1" }, { conversationId: "c2" }],
      }),
      "2 个群可以不 @ 提问",
    );
    assert.equal(
      channelAskSummary({ autoAnswerFromKnowledge: true, autoAnswerGroups: [] }),
      "免 @ 还没准备好，请先选群并连接钉钉",
    );
    assert.equal(channelAskSummary({}), "目前只接待私聊");
  });

  it("uses reception language for channel status", () => {
    assert.equal(channelStatusLabel(false), "正在接待");
    assert.equal(channelStatusLabel(true), "已暂停");
  });

  it("describes a help rule in one plain sentence", () => {
    assert.equal(
      dwsRuleSentence({
        triggerSource: "both",
        botName: "我的小秘书",
        actionMode: "direct_reply",
      }),
      "有人单聊找你，或在群里 @ 你时，交给 我的小秘书 直接回复",
    );
  });

  it("uses plain language for personal DingTalk avatar status", () => {
    assert.equal(dwsStatusLabel(null), "还没连接");
    assert.equal(dwsStatusLabel({ status: "connected" }), "已连接");
    assert.equal(dwsStatusLabel({ status: "connected", emergencyStopped: true }), "已暂停");
    assert.equal(dwsStatusLabel({ status: "authorizing" }), "等待扫码");
  });
});
