package main

import "testing"

func TestRequireExplicitControlPlaneURL(t *testing.T) {
	for _, bad := range []string{"", "   ", "127.0.0.1:8080", "ftp://127.0.0.1:8080", "http://"} {
		if got, err := requireExplicitControlPlaneURL(bad); err == nil || got != "" {
			t.Fatalf("expected rejection for %q, got (%q, %v)", bad, got, err)
		}
	}
	got, err := requireExplicitControlPlaneURL(" https://control.example:8443/ ")
	if err != nil || got != "https://control.example:8443" {
		t.Fatalf("unexpected result: (%q, %v)", got, err)
	}
}
