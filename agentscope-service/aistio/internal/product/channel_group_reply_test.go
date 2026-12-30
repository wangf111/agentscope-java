// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import "testing"

func TestChannelGroupExternalKeyIncludesMessageID(t *testing.T) {
	ch := channelRow{ChannelID: "ch-1"}
	first := channelGroupExternalKey(ch, ChannelInbound{PeerID: "cid-ok-1", MessageID: "m-grp-1"})
	second := channelGroupExternalKey(ch, ChannelInbound{PeerID: "cid-ok-1", MessageID: "m-grp-2"})
	if first == second {
		t.Fatalf("each group question must get its own session, got shared key %q", first)
	}
	want := "channel:ch-1:group:cid-ok-1:msg:m-grp-1"
	if first != want {
		t.Fatalf("unexpected group key: got %q want %q", first, want)
	}
}

func TestGroupUnmentionedSilentUnlessAutoAnswer(t *testing.T) {
	mentioned := false
	in := ChannelInbound{PeerKind: "GROUP", Mentioned: &mentioned, Text: "数据中台怎么用"}
	if decideGroupReply(map[string]any{}, in) != groupReplySilent {
		t.Fatalf("unmentioned group messages must stay silent when auto-answer is off")
	}
	if decideGroupReply(map[string]any{"autoAnswerFromKnowledge": true}, in) != groupReplyAutoAnswer {
		t.Fatalf("unmentioned group messages must enter knowledge auto-answer when enabled")
	}
}

func TestGroupMentionedAlwaysAnswers(t *testing.T) {
	mentioned := true
	in := ChannelInbound{PeerKind: "GROUP", Mentioned: &mentioned, Text: "@bot 数据中台怎么用"}
	if decideGroupReply(map[string]any{}, in) != groupReplyAnswer {
		t.Fatalf("explicit @ must still force a full answer")
	}
}

func TestOmittedMentionedStaysBackwardCompatible(t *testing.T) {
	in := ChannelInbound{PeerKind: "GROUP", Text: "总结一下"}
	if decideGroupReply(map[string]any{}, in) != groupReplyAnswer {
		t.Fatalf("omitted mentioned must keep current DingTalk @-only behavior")
	}
}
