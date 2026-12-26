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

package postgres

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/spring-ai-alibaba/aistio/internal/store"
)

func TestEventHubSubscribeUnsubscribeNoLeak(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &eventHub{
		ctx:  ctx,
		done: make(chan struct{}),
		subs: make(map[string]map[chan struct{}]struct{}),
	}
	h.connected.Store(true)

	const numSessions = 10
	const subsPerSession = 5
	var unsubs []func()
	var chs []<-chan struct{}

	for i := 0; i < numSessions; i++ {
		sid := uuid.NewString()
		for j := 0; j < subsPerSession; j++ {
			ch, unsub := h.Subscribe(sid)
			chs = append(chs, ch)
			unsubs = append(unsubs, unsub)
		}
		// Double-notify with unread buffered channels must never block.
		h.notify(sid)
		h.notify(sid)
	}

	st := h.Stats()
	if !st.Connected || st.ActiveSessions != numSessions || st.ActiveSubscribers != numSessions*subsPerSession {
		t.Fatalf("unexpected hub stats before unsub: %+v", st)
	}

	// Verify every subscriber received a buffered wake signal.
	for idx, ch := range chs {
		select {
		case <-ch:
		default:
			t.Fatalf("subscriber %d did not receive wake signal", idx)
		}
	}

	// Idempotent unsubscribe must clean all buckets to zero.
	for _, unsub := range unsubs {
		unsub()
		unsub()
	}

	after := h.Stats()
	if after.ActiveSessions != 0 || after.ActiveSubscribers != 0 {
		t.Fatalf("expected zero subscribers/sessions after unsub, got %+v", after)
	}
}

func TestEventHubBroadcastAllNonBlocking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &eventHub{
		ctx:  ctx,
		done: make(chan struct{}),
		subs: make(map[string]map[chan struct{}]struct{}),
	}

	ch1, u1 := h.Subscribe("s1")
	defer u1()
	ch2, u2 := h.Subscribe("s2")
	defer u2()

	// Pre-fill ch1 to verify broadcastAll does not block on full channels.
	h.notify("s1")
	h.broadcastAll()

	select {
	case <-ch1:
	default:
		t.Fatal("expected ch1 signaled")
	}
	select {
	case <-ch2:
	default:
		t.Fatal("expected ch2 signaled by broadcastAll")
	}
}

func TestPostgresEventHubMultiplexingAndReconnect(t *testing.T) {
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	rawStore, err := Open(ctx, store.Config{
		Driver:           store.DriverPostgres,
		PostgresDSN:      dsn,
		MaxOpenConns:     4,
		MaxIdleConns:     1,
		LockMaxOpenConns: 4,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rawStore.Close()
	if err := rawStore.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pgStore := rawStore.(*Store)

	sess, err := pgStore.Sessions().Upsert(ctx, &store.Session{
		Tenant:    "default",
		AgentName: "pool-test-agent",
		Namespace: "default",
		SessionID: "sess-" + uuid.NewString(),
		Phase:     "Running",
	})
	if err != nil {
		t.Fatalf("Upsert session: %v", err)
	}

	// Launch 12 WaitForNew subscribers (3x MaxOpenConns=4) and hold 2 session locks.
	waitCtx, waitCancel := context.WithCancel(ctx)
	defer waitCancel()

	const numWaiters = 12
	errCh := make(chan error, numWaiters)
	for i := 0; i < numWaiters; i++ {
		go func() {
			errCh <- pgStore.Events().WaitForNew(waitCtx, sess.ID, 0)
		}()
	}

	// Hold 2 advisory locks concurrently in lockPool.
	lockReady := make(chan struct{}, 2)
	lockRelease := make(chan struct{})
	var lockWG sync.WaitGroup
	for i := 0; i < 2; i++ {
		lockWG.Add(1)
		key := "lock-test-" + uuid.NewString()
		go func(k string) {
			defer lockWG.Done()
			_ = pgStore.WithSessionLock(ctx, k, func(context.Context) error {
				lockReady <- struct{}{}
				<-lockRelease
				return nil
			})
		}(key)
	}
	<-lockReady
	<-lockReady

	// Wait until all 12 subscribers are registered and their short SELECT EXISTS queries have returned.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := pgStore.RuntimePoolStats()
		if st.EventHub.ActiveSubscribers >= numWaiters && st.QueryPool.AcquiredConns == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	snap := pgStore.RuntimePoolStats()
	if !snap.EventHub.Connected {
		t.Fatalf("expected event_hub connected, got %+v", snap.EventHub)
	}
	if snap.EventHub.ActiveSubscribers != numWaiters {
		t.Fatalf("expected %d active subscribers, got %+v", numWaiters, snap.EventHub)
	}
	if snap.QueryPool.AcquiredConns > 1 {
		t.Fatalf("query_pool should not be occupied by WaitForNew or WithSessionLock, got %+v", snap.QueryPool)
	}
	if snap.LockPool.AcquiredConns < 2 {
		t.Fatalf("expected lock_pool to hold >=2 connections, got %+v", snap.LockPool)
	}

	// Append an event: all 12 waiters must wake promptly.
	if err := pgStore.Events().Append(ctx, &store.SessionEvent{
		SessionFK: sess.ID,
		Seq:       1,
		EventType: "agent.message",
		Role:      "assistant",
		Content:   "hello",
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	for i := 0; i < numWaiters; i++ {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("WaitForNew returned error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("WaitForNew waiter %d timed out", i)
		}
	}
	close(lockRelease)
	lockWG.Wait()

	afterUnsub := pgStore.RuntimePoolStats()
	if afterUnsub.EventHub.ActiveSubscribers != 0 || afterUnsub.EventHub.ActiveSessions != 0 {
		t.Fatalf("expected zero subscribers after wake, got %+v", afterUnsub.EventHub)
	}

	// Test forced backend termination & automatic reconnect.
	waitCtx2, waitCancel2 := context.WithCancel(ctx)
	defer waitCancel2()
	reconnErrCh := make(chan error, 1)
	go func() {
		reconnErrCh <- pgStore.Events().WaitForNew(waitCtx2, sess.ID, 1)
	}()
	time.Sleep(50 * time.Millisecond)

	_, err = pgStore.pool.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE 'LISTEN%' AND pid <> pg_backend_pid()")
	if err != nil {
		t.Fatalf("pg_terminate_backend: %v", err)
	}

	// Reconnect broadcast wakes waiter, and hub reconnect_count increments.
	select {
	case err := <-reconnErrCh:
		if err != nil {
			t.Fatalf("WaitForNew after reconnect returned err: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WaitForNew did not wake on reconnect broadcast")
	}

	reconnDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(reconnDeadline) {
		st := pgStore.RuntimePoolStats().EventHub
		if st.Connected && st.ReconnectCount >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	finalHub := pgStore.RuntimePoolStats().EventHub
	if !finalHub.Connected || finalHub.ReconnectCount < 1 {
		t.Fatalf("expected event_hub reconnected with reconnect_count>=1, got %+v", finalHub)
	}
}
