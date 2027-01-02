package main

import (
	"context"
	"net/http"
	"testing"
)

func TestResolveControlPlaneRequiresExplicitURLWithoutAutoProbing(t *testing.T) {
	t.Setenv("AGENTSCOPE_SERVER", "")
	t.Setenv("AISTIO_CONTROL_PLANE", "")
	if got, err := resolveControlPlane(context.Background(), ""); err == nil || got != "" {
		t.Fatalf("expected error when control plane unset, got url=%q err=%v", got, err)
	}
	if got, err := resolveControlPlane(context.Background(), "not-a-url"); err == nil || got != "" {
		t.Fatalf("expected error for invalid url, got url=%q err=%v", got, err)
	}
	t.Setenv("AGENTSCOPE_SERVER", "https://cp.example:8443/")
	got, err := resolveControlPlane(context.Background(), "")
	if err != nil || got != "https://cp.example:8443" {
		t.Fatalf("expected normalized env URL, got url=%q err=%v", got, err)
	}
}

func TestDefaultAPIEndpointAndRequireAPIEndpoint(t *testing.T) {
	t.Setenv("AGENTSCOPE_CONTROL_PLANE", "")
	t.Setenv("AISTIO_CONTROL_PLANE", "")
	if got := defaultAPIEndpoint(); got != "" {
		t.Fatalf("defaultAPIEndpoint() = %q, want empty", got)
	}
	prev := apiEndpoint
	t.Cleanup(func() { apiEndpoint = prev })
	apiEndpoint = ""
	if _, err := doAPI(http.MethodGet, "/api/v1/version", nil); err == nil {
		t.Fatal("expected doAPI to fail when apiEndpoint is empty")
	}
	apiEndpoint = "ftp://127.0.0.1:8080"
	if _, err := requireAPIEndpoint(); err == nil {
		t.Fatal("expected requireAPIEndpoint to reject ftp scheme")
	}
	apiEndpoint = " http://control.test:8081/ "
	got, err := requireAPIEndpoint()
	if err != nil || got != "http://control.test:8081" {
		t.Fatalf("requireAPIEndpoint() = (%q, %v)", got, err)
	}
}
