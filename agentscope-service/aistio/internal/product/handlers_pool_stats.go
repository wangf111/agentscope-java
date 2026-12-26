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
	"net/http"

	"github.com/gin-gonic/gin"
)

// RuntimePoolStatsProvider returns a JSON-serializable snapshot of runtime store
// connection pools and the multiplexed event hub.
type RuntimePoolStatsProvider func() any

// SetRuntimePoolStatsProvider injects the runtime-store pool diagnostics provider
// exposed via GET /api/internal/runtime-pool-stats.
func (s *Server) SetRuntimePoolStatsProvider(fn RuntimePoolStatsProvider) {
	if s != nil {
		s.runtimePoolStatsProvider = fn
	}
}

func (s *Server) internalRuntimePoolStats(c *gin.Context) {
	if s.runtimePoolStatsProvider == nil {
		c.JSON(http.StatusOK, gin.H{"driver": "memory"})
		return
	}
	stats := s.runtimePoolStatsProvider()
	if stats == nil {
		c.JSON(http.StatusOK, gin.H{"driver": "memory"})
		return
	}
	c.JSON(http.StatusOK, stats)
}
