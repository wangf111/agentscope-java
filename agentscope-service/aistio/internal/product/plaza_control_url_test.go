package product

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
)

func unsetBuilderControlURL(t *testing.T) {
	t.Helper()
	prev, had := os.LookupEnv("BUILDER_CONTROL_URL")
	if err := os.Unsetenv("BUILDER_CONTROL_URL"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("BUILDER_CONTROL_URL", prev)
		} else {
			_ = os.Unsetenv("BUILDER_CONTROL_URL")
		}
	})
}

func TestRequireBuilderControlURLRejectsMissingAndInvalid(t *testing.T) {
	cases := []struct {
		name  string
		unset bool
		value string
	}{
		{name: "unset", unset: true},
		{name: "empty", value: ""},
		{name: "spaces", value: "   "},
		{name: "not a url", value: "not-a-url"},
		{name: "missing scheme", value: "127.0.0.1:8081"},
		{name: "unsupported scheme", value: "ftp://127.0.0.1:8081"},
		{name: "missing host", value: "http://"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unset {
				unsetBuilderControlURL(t)
			} else {
				t.Setenv("BUILDER_CONTROL_URL", tc.value)
			}
			got, err := RequireBuilderControlURL()
			if err == nil {
				t.Fatal("expected startup validation failure")
			}
			if got != "" {
				t.Fatal("failed validation must not return a URL")
			}
		})
	}
}

func TestRequireBuilderControlURLAcceptsExplicitHTTP(t *testing.T) {
	t.Setenv("BUILDER_CONTROL_URL", " https://control.example:8443/ ")
	got, err := RequireBuilderControlURL()
	if err != nil {
		t.Fatalf("explicit https URL rejected: %v", err)
	}
	if got != "https://control.example:8443" {
		t.Fatal("unexpected normalized URL")
	}
}

func TestPlazaCallsDoNotRequestWhenControlURLMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	check := func(t *testing.T) {
		t.Helper()
		before := hits.Load()
		s := &Server{}
		c := plazaTestContext()
		if _, _, err := s.plazaV1(c, http.MethodPost, "/api/v1/agents", map[string]any{"name": "x"}); err == nil {
			t.Fatal("plazaV1 should fail when control URL is missing or invalid")
		}
		if _, _, _, _, err := s.plazaLoginFull(c.Request.Context(), "user", "pass"); err == nil {
			t.Fatal("login should fail when control URL is missing or invalid")
		}
		s.plazaPublicRegister(plazaRegisterContext())
		if hits.Load() != before {
			t.Fatal("request was sent while BUILDER_CONTROL_URL was unusable")
		}
	}

	for _, value := range []string{"", "   ", "not-a-url"} {
		t.Setenv("BUILDER_CONTROL_URL", value)
		check(t)
	}
	unsetBuilderControlURL(t)
	check(t)
	_ = srv.URL
}

func TestPlazaCallsUseOnlyConfiguredControlURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var configuredHits atomic.Int32
	var otherHits atomic.Int32
	configured := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		configuredHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token": "test-token", "userId": "u1", "username": "u1", "roles": []string{"user"},
		})
	}))
	defer configured.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	t.Setenv("BUILDER_CONTROL_URL", configured.URL)
	s := &Server{}
	c := plazaTestContext()
	if _, _, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents", nil); err != nil {
		t.Fatalf("plazaV1: %v", err)
	}
	if _, _, _, _, err := s.plazaLoginFull(c.Request.Context(), "user", "pass"); err != nil {
		t.Fatalf("login: %v", err)
	}
	s.plazaPublicRegister(plazaRegisterContext())
	if configuredHits.Load() < 3 {
		t.Fatalf("configured control plane hits = %d, want at least 3", configuredHits.Load())
	}
	if otherHits.Load() != 0 {
		t.Fatalf("unexpected hits on a different address: %d", otherHits.Load())
	}
}

func plazaTestContext() *gin.Context {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/plaza/bots", nil)
	return c
}

func plazaRegisterContext() *gin.Context {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body, _ := json.Marshal(map[string]string{"username": "new-user", "password": "pass", "display_name": "n"})
	c.Request = httptest.NewRequest(http.MethodPost, "/api/plaza/auth/register", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c
}
