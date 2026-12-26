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
	"log"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const slowLockAcquireWarnThreshold = 200 * time.Millisecond

// PoolStats exposes key pgxpool metrics for internal diagnostics.
type PoolStats struct {
	TotalConns        int32 `json:"total_conns"`
	AcquiredConns     int32 `json:"acquired_conns"`
	IdleConns         int32 `json:"idle_conns"`
	MaxConns          int32 `json:"max_conns"`
	EmptyAcquireCount int64 `json:"empty_acquire_count"`
	AcquireDurationMs int64 `json:"acquire_duration_ms"`
}

// EventHubStats exposes the multiplexed LISTEN hub state.
type EventHubStats struct {
	Connected         bool  `json:"connected"`
	ActiveSubscribers int   `json:"active_subscribers"`
	ActiveSessions    int   `json:"active_sessions"`
	ReconnectCount    int64 `json:"reconnect_count"`
}

// RuntimePoolStatsSnapshot is returned by Store.RuntimePoolStats.
type RuntimePoolStatsSnapshot struct {
	Driver    string        `json:"driver"`
	QueryPool PoolStats     `json:"query_pool"`
	LockPool  PoolStats     `json:"lock_pool"`
	EventHub  EventHubStats `json:"event_hub"`
}

func snapshotPoolStats(p *pgxpool.Pool) PoolStats {
	if p == nil {
		return PoolStats{}
	}
	st := p.Stat()
	return PoolStats{
		TotalConns:        st.TotalConns(),
		AcquiredConns:     st.AcquiredConns(),
		IdleConns:         st.IdleConns(),
		MaxConns:          st.MaxConns(),
		EmptyAcquireCount: st.EmptyAcquireCount(),
		AcquireDurationMs: st.AcquireDuration().Milliseconds(),
	}
}

// RuntimePoolStats returns a structured snapshot of query_pool, lock_pool, and event_hub.
func (s *Store) RuntimePoolStats() RuntimePoolStatsSnapshot {
	s.checkPoolPressure()
	return RuntimePoolStatsSnapshot{
		Driver:    "postgres",
		QueryPool: snapshotPoolStats(s.pool),
		LockPool:  snapshotPoolStats(s.lockPool),
		EventHub:  s.eventHub.Stats(),
	}
}

// RuntimePoolStatsAny returns RuntimePoolStats as any for decoupled injection
// into internal HTTP diagnostics without importing postgres types in callers.
func (s *Store) RuntimePoolStatsAny() any {
	return s.RuntimePoolStats()
}

func (s *Store) checkPoolPressure() {
	checkOne := func(name string, p *pgxpool.Pool, last *atomic.Int64) {
		if p == nil {
			return
		}
		st := p.Stat()
		cur := st.EmptyAcquireCount()
		prev := last.Load()
		if cur > prev && last.CompareAndSwap(prev, cur) {
			log.Printf("WARN postgres %s saturation: empty_acquire_count=%d (delta=%d) acquired=%d total=%d max=%d acquire_duration_ms=%d",
				name, cur, cur-prev, st.AcquiredConns(), st.TotalConns(), st.MaxConns(), st.AcquireDuration().Milliseconds())
		}
	}
	checkOne("query_pool", s.pool, &s.lastQueryEmptyAcquires)
	checkOne("lock_pool", s.lockPool, &s.lastLockEmptyAcquires)
}
