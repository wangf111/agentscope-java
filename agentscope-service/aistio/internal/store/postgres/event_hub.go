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
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	eventHubInitialBackoff = 100 * time.Millisecond
	eventHubMaxBackoff     = 5 * time.Second
	eventHubConnectTimeout = 10 * time.Second
)

// eventHub multiplexes all WaitForNew SSE subscribers over a single dedicated
// PostgreSQL LISTEN connection that is completely isolated from Store.pool.
type eventHub struct {
	connCfg *pgx.ConnConfig
	channel string

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	wg     sync.WaitGroup

	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}

	connected      atomic.Bool
	reconnectCount atomic.Int64

	closeOnce sync.Once
}

func newEventHub(initCtx context.Context, connCfg *pgx.ConnConfig, channel string) (*eventHub, error) {
	if connCfg == nil {
		return nil, fmt.Errorf("postgres event hub: nil conn config")
	}
	if channel == "" {
		channel = sessionEventNotifyChannel
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &eventHub{
		connCfg: connCfg.Copy(),
		channel: channel,
		ctx:     ctx,
		cancel:  cancel,
		done:    make(chan struct{}),
		subs:    make(map[string]map[chan struct{}]struct{}),
	}

	// Perform initial connection and LISTEN synchronously so the hub is ready
	// before Open returns and initial subscribers never miss notifications.
	initialConn, err := h.dialAndListen(initCtx)
	if err != nil {
		cancel()
		close(h.done)
		return nil, err
	}
	h.connected.Store(true)

	h.wg.Add(1)
	go h.run(initialConn)
	return h, nil
}

func (h *eventHub) dialAndListen(ctx context.Context) (*pgx.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, eventHubConnectTimeout)
	defer cancel()

	conn, err := pgx.ConnectConfig(dialCtx, h.connCfg.Copy())
	if err != nil {
		return nil, fmt.Errorf("postgres event hub connect: %w", err)
	}
	if _, err := conn.Exec(dialCtx, "LISTEN "+h.channel); err != nil {
		_ = conn.Close(context.Background())
		return nil, fmt.Errorf("postgres event hub listen %s: %w", h.channel, err)
	}
	return conn, nil
}

func (h *eventHub) run(initialConn *pgx.Conn) {
	defer h.wg.Done()
	defer close(h.done)

	conn := initialConn
	backoff := eventHubInitialBackoff

	for {
		if conn != nil {
			h.connected.Store(true)
			backoff = eventHubInitialBackoff
			err := h.listenLoop(conn)
			h.connected.Store(false)
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = conn.Close(closeCtx)
			cancel()
			conn = nil

			if h.ctx.Err() != nil {
				return
			}
			log.Printf("WARN postgres event_hub: LISTEN connection dropped, will reconnect: %v", err)
		}

		// Reconnect with exponential backoff.
		for {
			if h.ctx.Err() != nil {
				return
			}
			timer := time.NewTimer(backoff)
			select {
			case <-h.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}

			nextConn, err := h.dialAndListen(h.ctx)
			if err != nil {
				if h.ctx.Err() != nil {
					return
				}
				log.Printf("WARN postgres event_hub: reconnect failed (backoff=%s): %v", backoff, err)
				backoff *= 2
				if backoff > eventHubMaxBackoff {
					backoff = eventHubMaxBackoff
				}
				continue
			}

			conn = nextConn
			h.connected.Store(true)
			reconn := h.reconnectCount.Add(1)
			log.Printf("INFO postgres event_hub: LISTEN reconnected (reconnect_count=%d)", reconn)
			// Wake all active subscribers so nobody misses events written during the disconnect gap.
			h.broadcastAll()
			break
		}
	}
}

func (h *eventHub) listenLoop(conn *pgx.Conn) error {
	for {
		notification, err := conn.WaitForNotification(h.ctx)
		if err != nil {
			return err
		}
		if notification != nil {
			h.notify(notification.Payload)
		}
	}
}

// Subscribe registers a buffered (cap 1) wake channel for sessionFK.
// Callers MUST invoke the returned unsubscribe function (typically via defer).
func (h *eventHub) Subscribe(sessionFK string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)

	h.mu.Lock()
	bucket := h.subs[sessionFK]
	if bucket == nil {
		bucket = make(map[chan struct{}]struct{})
		h.subs[sessionFK] = bucket
	}
	bucket[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			if b := h.subs[sessionFK]; b != nil {
				delete(b, ch)
				if len(b) == 0 {
					delete(h.subs, sessionFK)
				}
			}
			h.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

func (h *eventHub) notify(sessionFK string) {
	h.mu.Lock()
	bucket := h.subs[sessionFK]
	for ch := range bucket {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *eventHub) broadcastAll() {
	h.mu.Lock()
	for _, bucket := range h.subs {
		for ch := range bucket {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	h.mu.Unlock()
}

// Done is closed when the hub has stopped.
func (h *eventHub) Done() <-chan struct{} {
	return h.done
}

// Stats returns a point-in-time snapshot of eventHub metrics.
func (h *eventHub) Stats() EventHubStats {
	if h == nil {
		return EventHubStats{}
	}
	h.mu.Lock()
	activeSessions := len(h.subs)
	activeSubscribers := 0
	for _, bucket := range h.subs {
		activeSubscribers += len(bucket)
	}
	h.mu.Unlock()

	return EventHubStats{
		Connected:         h.connected.Load(),
		ActiveSubscribers: activeSubscribers,
		ActiveSessions:    activeSessions,
		ReconnectCount:    h.reconnectCount.Load(),
	}
}

// Close gracefully stops the background LISTEN loop and closes the dedicated connection.
func (h *eventHub) Close() {
	if h == nil {
		return
	}
	h.closeOnce.Do(func() {
		h.cancel()
		h.wg.Wait()
	})
}
