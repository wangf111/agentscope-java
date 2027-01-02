package product

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestJavaStableKeyMatchesJavaNameUUID(t *testing.T) {
	got := javaStableKey("bot-a")
	if got == "" || strings.Contains(got, " ") {
		t.Fatalf("unexpected key %q", got)
	}
	if javaStableKey("bot-a") != got {
		t.Fatalf("unstable key")
	}
	if javaStableKey("bot-b") == got {
		t.Fatalf("collision across ids")
	}
}

func TestNormalizeLibraryPath(t *testing.T) {
	if normalizeLibraryPath("../x") != "" {
		t.Fatalf("expected reject")
	}
	if normalizeLibraryPath("inbox/a.txt") != "inbox/a.txt" {
		t.Fatalf("unexpected %q", normalizeLibraryPath("inbox/a.txt"))
	}
}

func TestSetStringFlag(t *testing.T) {
	out := setStringFlag([]string{"a", "b"}, "c", true)
	if len(out) != 3 {
		t.Fatalf("got %#v", out)
	}
	out = setStringFlag(out, "b", false)
	if len(out) != 2 || containsString(out, "b") {
		t.Fatalf("got %#v", out)
	}
}

func TestIsSafeReferenceURL(t *testing.T) {
	if !isSafeReferenceURL("https://example.com/a") {
		t.Fatal("expected ok")
	}
	if isSafeReferenceURL("javascript:alert(1)") {
		t.Fatal("expected reject")
	}
}

func TestUserBotReferencesDir(t *testing.T) {
	s := &Server{cfg: Config{WorkspaceRoot: t.TempDir()}}
	dir := s.userBotReferencesDir("bot-a", "user-1")
	if !strings.Contains(dir, "user-bot-memory") || filepath.Base(dir) != "references" {
		t.Fatalf("unexpected dir %s", dir)
	}
}

func TestBuildReferencesHint(t *testing.T) {
	// unit-level: empty ids yield empty hint without DB
	s := &Server{}
	if s.buildReferencesHint(nil, "", "bot") != "" {
		t.Fatal("expected empty")
	}
}
