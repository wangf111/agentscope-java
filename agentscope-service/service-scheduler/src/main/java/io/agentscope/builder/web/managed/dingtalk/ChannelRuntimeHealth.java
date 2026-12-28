/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package io.agentscope.builder.web.managed.dingtalk;

/**
 * Optional capability for channels that can report the real health of their underlying transport
 * (for example a DingTalk Stream WebSocket). The scheduler runtime uses it to report an accurate
 * {@code started} flag to the control plane instead of assuming that a registered channel is live.
 */
public interface ChannelRuntimeHealth {

    /** Returns an immutable snapshot of the current transport health. */
    HealthSnapshot healthSnapshot();

    /**
     * Transport health snapshot.
     *
     * @param connected whether the transport is currently connected
     * @param disconnectedSinceEpochMs wall-clock time when the current disconnect began, {@code 0}
     *     while connected
     * @param lastPongEpochMs wall-clock time of the last WebSocket pong, {@code 0} if none
     * @param lastInboundEpochMs wall-clock time of the last inbound frame, {@code 0} if none
     * @param reconnectCount number of reconnect attempts scheduled so far
     * @param lastError last sanitized error summary (never contains credentials), or {@code null}
     */
    record HealthSnapshot(
            boolean connected,
            long disconnectedSinceEpochMs,
            long lastPongEpochMs,
            long lastInboundEpochMs,
            long reconnectCount,
            String lastError) {}

    /**
     * Status reported to the control plane.
     *
     * @param started whether the channel should be reported as started
     * @param error sanitized error to attach, or {@code null}
     */
    record ReportedStatus(boolean started, String error) {}

    /**
     * Applies the debounce grace period: a connected transport is reported started; a disconnected
     * transport keeps {@code started=true} until it has been down for at least {@code graceMs},
     * after which it is reported {@code started=false} with the sanitized error. Once reconnected
     * the status immediately returns to {@code started=true} without an error.
     */
    static ReportedStatus evaluate(HealthSnapshot snapshot, long nowMs, long graceMs) {
        if (snapshot == null || snapshot.connected()) {
            return new ReportedStatus(true, null);
        }
        long since = snapshot.disconnectedSinceEpochMs();
        if (since > 0 && nowMs - since >= Math.max(0L, graceMs)) {
            String err = snapshot.lastError();
            return new ReportedStatus(
                    false, err == null || err.isBlank() ? "stream disconnected" : err);
        }
        return new ReportedStatus(true, null);
    }
}
