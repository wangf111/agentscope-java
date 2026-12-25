import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { groupAvatarLayout, groupFaces } from "./src/groupAvatar.ts";

describe("groupFaces", () => {
  const bots = [
    { agent_id: "bot-sec", name: "集团秘书长", avatar_url: "sec.png" },
    { agent_id: "bot-doc", name: "文档", avatar_url: "" },
    { agent_id: "bot-research", name: "调研", avatar_url: "research.png" },
    { agent_id: "bot-meet", name: "会议", avatar_url: "" },
  ];

  it("uses member bots and their avatars, up to four faces", () => {
    const faces = groupFaces(
      {
        members: [
          { member_type: "user", member_id: "demo", display_name: "集团董事长" },
          { member_type: "bot", member_id: "bot-sec", display_name: "集团秘书长" },
          { member_type: "bot", member_id: "bot-research", display_name: "调研" },
          { member_type: "bot", member_id: "bot-doc", display_name: "文档" },
          { member_type: "bot", member_id: "bot-meet", display_name: "会议" },
        ],
      },
      bots,
    );
    assert.deepEqual(faces, [
      { name: "集团秘书长", url: "sec.png" },
      { name: "调研", url: "research.png" },
      { name: "文档", url: "" },
      { name: "会议", url: "" },
    ]);
  });

  it("falls back to member_bot_ids when members are missing", () => {
    const faces = groupFaces({ member_bot_ids: ["bot-doc", "bot-meet"] }, bots);
    assert.deepEqual(faces, [
      { name: "文档", url: "" },
      { name: "会议", url: "" },
    ]);
  });
});

describe("groupAvatarLayout", () => {
  it("keeps a single bot as a one-face tile and packs 2 to 4 faces", () => {
    assert.equal(groupAvatarLayout(0), 1);
    assert.equal(groupAvatarLayout(1), 1);
    assert.equal(groupAvatarLayout(2), 2);
    assert.equal(groupAvatarLayout(3), 3);
    assert.equal(groupAvatarLayout(4), 4);
    assert.equal(groupAvatarLayout(9), 4);
  });
});
