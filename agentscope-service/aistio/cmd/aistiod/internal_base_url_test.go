package main

import "testing"

func TestResolveAistioInternalBaseURL(t *testing.T) {
	t.Setenv("AISTIO_INTERNAL_BASE_URL", "")
	if got := resolveAistioInternalBaseURL(""); got != "" {
		t.Fatalf("empty bind should not fall back to 8080, got %q", got)
	}
	if got := resolveAistioInternalBaseURL("bad-addr"); got != "" {
		t.Fatalf("invalid bind should not fall back to 8080, got %q", got)
	}
	if got := resolveAistioInternalBaseURL(":8081"); got != "http://127.0.0.1:8081" {
		t.Fatalf("valid bind should derive own port, got %q", got)
	}
	t.Setenv("AISTIO_INTERNAL_BASE_URL", "http://control:8081/")
	if got := resolveAistioInternalBaseURL(""); got != "http://control:8081" {
		t.Fatalf("explicit env should win, got %q", got)
	}
}
