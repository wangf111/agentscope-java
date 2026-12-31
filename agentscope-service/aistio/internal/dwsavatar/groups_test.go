// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package dwsavatar

import "testing"

func TestParseMyGroups(t *testing.T) {
	got, err := parseMyGroups(`{"groups":[{"conversationId":"cid-1","name":"答疑群"},{"conversationId":"cid-1","name":"重复"},{"conversationId":"","name":"空"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ConversationID != "cid-1" || got[0].Name != "答疑群" {
		t.Fatalf("unexpected groups: %+v", got)
	}
}
