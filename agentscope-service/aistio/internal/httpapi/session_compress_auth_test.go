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

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/spring-ai-alibaba/aistio/internal/dataplane"
	"github.com/spring-ai-alibaba/aistio/internal/prober"
	"github.com/spring-ai-alibaba/aistio/internal/store"
	_ "github.com/spring-ai-alibaba/aistio/internal/store/memory"
)

func TestControlPlaneCompressForwardsInternalTokenToDataPlane(t *testing.T) {
	const validToken = "cp-dp-shared-internal-secret"
	var gotHeader atomic.Value
	var dpHits atomic.Int32

	// Mock data plane enforcing the exact same X-Builder-Internal-Token rule as DataSecurityConfig.
	dpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/agentscope/sessions/plaza-sess-1/compress":
			dpHits.Add(1)
			tok := r.Header.Get("X-Builder-Internal-Token")
			gotHeader.Store(tok)
			if tok != validToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"accepted":true,"phase":"idle","result":{"compacted":true}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/agentscope/sessions/plaza-sess-1/state":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"plaza-sess-1","phase":"idle","busy":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dpServer.Close()

	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverMemory})
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := dataplane.NewRegistry()
	hp := prober.NewHTTPProber()
	hp.InternalToken = validToken

	srv := NewServer(ServerOptions{
		Store:         st,
		Registry:      reg,
		Prober:        hp,
		InternalToken: validToken,
	})

	// 1. Register external agent with routingKey + session-command capability
	regBody, _ := json.Marshal(map[string]any{
		"tenant":       "default",
		"namespace":    "default",
		"agentKey":     "agentscope-java-dataplane",
		"instanceKey":  "dp-inst-1",
		"framework":    "agentscope-java",
		"routingKey":   dpServer.URL,
		"capabilities": []string{"session-reporting", "context-query", "message-query", "session-command"},
	})
	regReq := httptest.NewRequest(http.MethodPost, "/api/v1/agent-registrations", bytes.NewReader(regBody))
	regReq.Header.Set("Content-Type", "application/json")
	regResp := httptest.NewRecorder()
	srv.router.ServeHTTP(regResp, regReq)
	if regResp.Code != http.StatusCreated {
		t.Fatalf("expected 201 from /api/v1/agent-registrations, got %d: %s", regResp.Code, regResp.Body.String())
	}

	// 2. Seed an idle session bound to that agent
	sess, err := st.Sessions().Upsert(context.Background(), &store.Session{
		Tenant:    "default",
		Namespace: "default",
		AgentName: "agentscope-java-dataplane",
		SessionID: "plaza-sess-1",
		Phase:     store.SessionPhaseIdle,
	})
	if err != nil {
		t.Fatalf("upsert session: %v", err)
	}

	// 3. Call control plane POST /api/v1/sessions/:sessionId/compress -> must forward X-Builder-Internal-Token and succeed (200)
	compReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID.String()+"/compress", nil)
	compResp := httptest.NewRecorder()
	srv.router.ServeHTTP(compResp, compReq)
	if compResp.Code != http.StatusOK {
		t.Fatalf("expected 200 from control plane /compress, got %d: %s", compResp.Code, compResp.Body.String())
	}
	if dpHits.Load() != 1 {
		t.Fatalf("expected 1 hit on data plane /compress, got %d", dpHits.Load())
	}
	if gotHeader.Load() != validToken {
		t.Fatalf("expected X-Builder-Internal-Token=%q, got %q", validToken, gotHeader.Load())
	}

	// 4. Verify mismatched token is rejected by data plane (control plane does not falsely return 200)
	badSrv := NewServer(ServerOptions{
		Store:         st,
		Registry:      reg,
		Prober:        prober.NewHTTPProber(),
		InternalToken: "wrong-token",
	})
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID.String()+"/compress", nil)
	badResp := httptest.NewRecorder()
	badSrv.router.ServeHTTP(badResp, badReq)
	if badResp.Code == http.StatusOK {
		t.Fatalf("expected non-200 when control plane sends wrong internal token, got 200: %s", badResp.Body.String())
	}
}
