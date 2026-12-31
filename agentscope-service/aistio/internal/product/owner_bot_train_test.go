package product

import "testing"

func TestOwnerMayTrainCurrentBot(t *testing.T) {
	if !ownerMayTrainCurrentBot(true, false, "create_bot") {
		t.Fatal("primary bot session should keep management tools")
	}
	if !ownerMayTrainCurrentBot(false, true, "save_bot_memory_item") {
		t.Fatal("bot owner should train memory from the bot session")
	}
	if !ownerMayTrainCurrentBot(false, true, "update_bot_rules") {
		t.Fatal("bot owner should update rules from the bot session")
	}
	if !ownerMayTrainCurrentBot(false, true, "save_bot_persona") {
		t.Fatal("bot owner should save persona from the bot session")
	}
	if !ownerMayTrainCurrentBot(false, true, "create_bot") {
		t.Fatal("bot owner should create bots from a non-primary session")
	}
	if !ownerMayTrainCurrentBot(false, false, "create_bot") {
		t.Fatal("any resolved user should create bots from a non-primary session")
	}
	if ownerMayTrainCurrentBot(false, false, "save_bot_memory_item") {
		t.Fatal("non-owner must not change bot memory")
	}
}

func TestPickPlazaBotOwner(t *testing.T) {
	if got := pickPlazaBotOwner("label-owner", "kv-owner", "publisher", "creator"); got != "label-owner" {
		t.Fatalf("label owner should win, got %q", got)
	}
	if got := pickPlazaBotOwner("", "kv-owner", "publisher", "creator"); got != "kv-owner" {
		t.Fatalf("private meta owner should win over publisher, got %q", got)
	}
	if got := pickPlazaBotOwner("", "", "publisher", "creator"); got != "publisher" {
		t.Fatalf("listing publisher should win over creator, got %q", got)
	}
	if got := pickPlazaBotOwner("", "", "", "admin"); got != "admin" {
		t.Fatalf("creator should own unlabeled bots, got %q", got)
	}
	if got := pickPlazaBotOwner("", "", "", ""); got != "" {
		t.Fatalf("unknown owner must fail closed, got %q", got)
	}
}
