package product

import "testing"

func TestNormalizeDataScopeMode(t *testing.T) {
	if got := normalizeDataScopeMode(map[string]any{}, true); got != "caller" {
		t.Fatalf("create default = %q", got)
	}
	if got := normalizeDataScopeMode(map[string]any{}, false); got != "legacy" {
		t.Fatalf("existing missing = %q", got)
	}
	if got := normalizeDataScopeMode(map[string]any{"data_scope_mode": "shared"}, false); got != "shared" {
		t.Fatalf("snake shared = %q", got)
	}
	if got := normalizeDataScopeMode(map[string]any{"dataScopeMode": "nope"}, false); got != "legacy" {
		t.Fatalf("invalid = %q", got)
	}
}

func TestAllowUnboundChatByMode(t *testing.T) {
	if !allowUnboundChat("shared", map[string]any{}, false) {
		t.Fatal("shared DM should allow unbound")
	}
	if allowUnboundChat("caller", map[string]any{"allowUnboundDm": true}, false) {
		t.Fatal("caller DM must require bind")
	}
	if allowUnboundChat("legacy", map[string]any{}, false) {
		t.Fatal("legacy without flag stays closed")
	}
	if !callerModeRequiresBind("caller", "") {
		t.Fatal("caller unbound requires bind")
	}
	if callerModeRequiresBind("caller", "user-a") {
		t.Fatal("bound caller should pass")
	}
}

func TestChannelIDFromExternalKey(t *testing.T) {
	if got := channelIDFromExternalKey("verified-channel:ch-1:user-a:slot"); got != "ch-1" {
		t.Fatalf("verified = %q", got)
	}
	if got := channelIDFromExternalKey("unbound-channel:ch-2:staff:slot"); got != "ch-2" {
		t.Fatalf("unbound = %q", got)
	}
	if got := channelIDFromExternalKey("channel:ch-3:group:cid:msg:1"); got != "ch-3" {
		t.Fatalf("group = %q", got)
	}
}

func TestPersonalOwnerForScope(t *testing.T) {
	if got := personalOwnerForScope("shared", "owner", "caller-a"); got != "" {
		t.Fatalf("shared must not inject personal, got %q", got)
	}
	if got := personalOwnerForScope("caller", "owner", "caller-a"); got != "caller-a" {
		t.Fatalf("caller mode uses speaker, got %q", got)
	}
	if got := personalOwnerForScope("caller", "owner", ""); got != "" {
		t.Fatalf("caller unbound injects nobody, got %q", got)
	}
	if got := personalOwnerForScope("legacy", "owner", "owner"); got != "owner" {
		t.Fatalf("legacy owner keeps personal, got %q", got)
	}
	if got := personalOwnerForScope("legacy", "owner", "caller-a"); got != "" {
		t.Fatalf("legacy other caller gets none, got %q", got)
	}
}
