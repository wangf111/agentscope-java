// Copyright 2024-2026 the original author or authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package product

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestInternalRuntimePoolStatsEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	srv := &Server{
		cfg: Config{InternalToken: "test-internal-token-123"},
	}
	r := gin.New()
	r.Use(srv.internalMiddleware())
	srv.registerInternal(r)

	// 1. Missing token -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/internal/runtime-pool-stats", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 2. Wrong token -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/internal/runtime-pool-stats", nil)
	req.Header.Set("X-Builder-Internal-Token", "wrong-token")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", rec.Code)
	}

	// 3. Valid token, nil provider -> graceful memory driver response
	req = httptest.NewRequest(http.MethodGet, "/api/internal/runtime-pool-stats", nil)
	req.Header.Set("X-Builder-Internal-Token", "test-internal-token-123")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d: %s", rec.Code, rec.Body.String())
	}
	var memBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &memBody); err != nil {
		t.Fatalf("decode memory response: %v", err)
	}
	if memBody["driver"] != "memory" {
		t.Fatalf("expected driver=memory, got %+v", memBody)
	}

	// 4. Valid token with custom provider -> returns snapshot
	srv.SetRuntimePoolStatsProvider(func() any {
		return map[string]any{
			"driver": "postgres",
			"query_pool": map[string]any{
				"max_conns":      40,
				"acquired_conns": 1,
			},
			"lock_pool": map[string]any{
				"max_conns":      16,
				"acquired_conns": 0,
			},
			"event_hub": map[string]any{
				"connected":          true,
				"active_subscribers": 30,
				"active_sessions":    10,
				"reconnect_count":    0,
			},
		}
	})
	req = httptest.NewRequest(http.MethodGet, "/api/internal/runtime-pool-stats", nil)
	req.Header.Set("X-Builder-Internal-Token", "test-internal-token-123")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with provider, got %d", rec.Code)
	}
	var pgBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &pgBody); err != nil {
		t.Fatalf("decode postgres response: %v", err)
	}
	if pgBody["driver"] != "postgres" {
		t.Fatalf("expected driver=postgres, got %+v", pgBody)
	}
	hub, _ := pgBody["event_hub"].(map[string]any)
	if hub["connected"] != true || hub["active_subscribers"] != float64(30) {
		t.Fatalf("unexpected event_hub payload: %+v", hub)
	}
}
