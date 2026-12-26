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
	"testing"
)

func TestDisableChannelClearsRuntimeStarted(t *testing.T) {
	f := channelSetup(t)
	f.router.POST("/api/internal/channels/runtime", f.s.internalChannelRuntimeReport)

	// Mark channel as running via internal runtime report
	w := f.request(t, http.MethodPost, "/api/internal/channels/runtime", map[string]any{
		"channels": []map[string]any{
			{"channelId": f.ch.ChannelID, "started": true},
		},
	}, f.user)
	if w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("runtime report failed: status=%d body=%s", w.Code, w.Body.String())
	}

	assertChannelState := func(wantDisabled, wantStarted bool) {
		t.Helper()
		gw := f.request(t, http.MethodGet, "/api/channels/"+f.ch.ChannelID, nil, f.user)
		if gw.Code != http.StatusOK {
			t.Fatalf("getChannel failed: status=%d body=%s", gw.Code, gw.Body.String())
		}
		var detail map[string]any
		if err := json.Unmarshal(gw.Body.Bytes(), &detail); err != nil {
			t.Fatalf("decode detail: %v", err)
		}
		if gotDisabled, _ := detail["disabled"].(bool); gotDisabled != wantDisabled {
			t.Fatalf("disabled=%v, want %v (detail=%v)", gotDisabled, wantDisabled, detail)
		}
		if gotStarted, _ := detail["started"].(bool); gotStarted != wantStarted {
			t.Fatalf("started=%v, want %v (detail=%v)", gotStarted, wantStarted, detail)
		}
	}

	assertChannelState(false, true)

	// Path A: POST /api/channels/:channelId/disable immediately clears runtime_started
	dw := f.request(t, http.MethodPost, "/api/channels/"+f.ch.ChannelID+"/disable", nil, f.user)
	if dw.Code != http.StatusNoContent {
		t.Fatalf("disableChannel failed: status=%d body=%s", dw.Code, dw.Body.String())
	}
	assertChannelState(true, false)

	// Racing runtime report for a disabled channel must NOT flip runtime_started back to true
	rw := f.request(t, http.MethodPost, "/api/internal/channels/runtime", map[string]any{
		"channels": []map[string]any{
			{"channelId": f.ch.ChannelID, "started": true},
		},
	}, f.user)
	if rw.Code != http.StatusNoContent && rw.Code != http.StatusOK {
		t.Fatalf("racing runtime report failed: status=%d body=%s", rw.Code, rw.Body.String())
	}
	assertChannelState(true, false)

	// Path B: re-enable, set runtime_started=true, then disable via PUT /api/channels/:channelId
	ew := f.request(t, http.MethodPost, "/api/channels/"+f.ch.ChannelID+"/enable", nil, f.user)
	if ew.Code != http.StatusNoContent {
		t.Fatalf("enableChannel failed: status=%d body=%s", ew.Code, ew.Body.String())
	}
	w = f.request(t, http.MethodPost, "/api/internal/channels/runtime", map[string]any{
		"channels": []map[string]any{
			{"channelId": f.ch.ChannelID, "started": true},
		},
	}, f.user)
	if w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("runtime report after re-enable failed: status=%d body=%s", w.Code, w.Body.String())
	}
	assertChannelState(false, true)

	uw := f.request(t, http.MethodPut, "/api/channels/"+f.ch.ChannelID, map[string]any{
		"disabled":   true,
		"properties": map[string]any{"appId": "cli_test", "appSecret": "sec_test"},
	}, f.user)
	if uw.Code != http.StatusOK {
		t.Fatalf("updateChannel disable failed: status=%d body=%s", uw.Code, uw.Body.String())
	}
	assertChannelState(true, false)
}
