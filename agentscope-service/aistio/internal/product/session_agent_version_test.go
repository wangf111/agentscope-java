package product

import "testing"

func TestResolveSessionSnapshotVersionFollowsLatestHead(t *testing.T) {
	pinned := 1
	latest := "latest"
	versioned := "version"
	sessLatest := sessionRow{AgentVersion: &pinned, AgentRefType: &latest}
	if got := resolveSessionSnapshotVersion(sessLatest, 2); got != 2 {
		t.Fatalf("latest session version=%d, want 2", got)
	}
	sessPinned := sessionRow{AgentVersion: &pinned, AgentRefType: &versioned}
	if got := resolveSessionSnapshotVersion(sessPinned, 2); got != 1 {
		t.Fatalf("pinned session version=%d, want 1", got)
	}
}
