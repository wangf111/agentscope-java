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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	controlmodel "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/conversation"
	"github.com/spring-ai-alibaba/aistio/internal/dataplane"
	"github.com/spring-ai-alibaba/aistio/internal/store"
	_ "github.com/spring-ai-alibaba/aistio/internal/store/memory"
)

type recordingManagedSessionAbortSender struct {
	calls []struct {
		sessionID string
		ownerID   string
	}
	err error
}

func (r *recordingManagedSessionAbortSender) AbortManagedSession(_ context.Context, sessionID, ownerID string) error {
	r.calls = append(r.calls, struct {
		sessionID string
		ownerID   string
	}{sessionID: sessionID, ownerID: ownerID})
	return r.err
}

func TestAbortManagedCatalogSessionInRequiresActionSucceedsWithoutInstanceRef(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverMemory})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	agent, err := st.AgentCatalog().CreateAgent(ctx, &controlmodel.Agent{
		Tenant: "default", Namespace: "default", AgentKey: "managed-plaza-bot",
		DisplayName: "Managed Plaza Bot", Status: controlmodel.AgentActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := st.AgentCatalog().CreateBinding(ctx, &controlmodel.AgentBinding{
		AgentID: agent.ID, Tenant: agent.Tenant, Namespace: agent.Namespace,
		Kind:          controlmodel.DataPlaneManaged,
		Configuration: json.RawMessage(`{"ownerRef":"namespace:default:default","managedDefinitionRef":"managed-plaza-bot"}`),
		Enabled:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	busy := true
	session, err := st.Sessions().Upsert(ctx, &store.Session{
		Tenant: agent.Tenant, Namespace: agent.Namespace, AgentID: agent.ID, AgentName: agent.AgentKey,
		BindingID: binding.ID, SessionID: "managed-requires-action-session",
		Phase: store.SessionPhaseActive, Busy: &busy,
		// Managed catalog sessions intentionally have no legacy InstanceRef.
		InstanceRef: "",
	})
	if err != nil {
		t.Fatal(err)
	}

	aborts := &recordingManagedSessionAbortSender{}
	// Provide a Registry so s.sessionOps is active (exact production setup that previously returned 503).
	server := NewServer(ServerOptions{
		Store:                st,
		Registry:             dataplane.NewRegistry(),
		ManagedSessionAborts: aborts,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+session.ID.String()+"/abort", nil)
	rec := httptest.NewRecorder()
	server.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(aborts.calls) != 1 || aborts.calls[0].sessionID != session.SessionID ||
		aborts.calls[0].ownerID != "namespace:default:default" {
		t.Fatalf("unexpected AbortManagedSession calls: %+v", aborts.calls)
	}

	updated, err := st.Sessions().GetByID(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Phase != store.SessionPhaseIdle {
		t.Fatalf("expected phase=%q after abort, got %q", store.SessionPhaseIdle, updated.Phase)
	}
	if updated.Busy != nil && *updated.Busy {
		t.Fatalf("expected busy=false after abort")
	}
	// Verify a subsequent turn is now allowed on the same session.
	if err := conversation.CheckChatActive(ctx, st, updated); err != nil {
		t.Fatalf("expected subsequent turn to be allowed after abort, got err=%v", err)
	}
}

func TestAbortManagedCatalogSessionRejectsTerminatedSession(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverMemory})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	agent, err := st.AgentCatalog().CreateAgent(ctx, &controlmodel.Agent{
		Tenant: "default", Namespace: "default", AgentKey: "managed-terminated-bot",
		DisplayName: "Managed Terminated Bot", Status: controlmodel.AgentActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := st.AgentCatalog().CreateBinding(ctx, &controlmodel.AgentBinding{
		AgentID: agent.ID, Tenant: agent.Tenant, Namespace: agent.Namespace,
		Kind:          controlmodel.DataPlaneManaged,
		Configuration: json.RawMessage(`{"ownerRef":"namespace:default:default","managedDefinitionRef":"managed-plaza-bot"}`),
		Enabled:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.Sessions().Upsert(ctx, &store.Session{
		Tenant: agent.Tenant, Namespace: agent.Namespace, AgentID: agent.ID, AgentName: agent.AgentKey,
		BindingID: binding.ID, SessionID: "managed-terminated-session",
		Phase: store.SessionPhaseTerminated,
	})
	if err != nil {
		t.Fatal(err)
	}

	aborts := &recordingManagedSessionAbortSender{}
	server := NewServer(ServerOptions{
		Store:                st,
		Registry:             dataplane.NewRegistry(),
		ManagedSessionAborts: aborts,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+session.ID.String()+"/abort", nil)
	rec := httptest.NewRecorder()
	server.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found, got status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(aborts.calls) != 0 {
		t.Fatalf("expected 0 AbortManagedSession calls for terminated session, got %+v", aborts.calls)
	}
}

func TestAbortNonCatalogActiveSessionWithoutInstanceRefStillReturns503(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverMemory})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	busy := true
	session, err := st.Sessions().Upsert(ctx, &store.Session{
		Tenant: "default", Namespace: "default", AgentName: "legacy-byo-agent",
		SessionID: "legacy-active-session", Phase: store.SessionPhaseActive, Busy: &busy,
		InstanceRef: "",
	})
	if err != nil {
		t.Fatal(err)
	}

	server := NewServer(ServerOptions{
		Store:    st,
		Registry: dataplane.NewRegistry(),
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+session.ID.String()+"/abort", nil)
	rec := httptest.NewRecorder()
	server.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 Service Unavailable for legacy session, got status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "session has no instanceRef while active") {
		t.Fatalf("expected legacy error message, got body=%s", rec.Body.String())
	}
}
