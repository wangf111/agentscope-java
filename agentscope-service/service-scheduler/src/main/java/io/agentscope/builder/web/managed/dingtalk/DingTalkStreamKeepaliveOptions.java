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
 * Tunables for the resilient DingTalk Stream client. Defaults: ping every 25s, pong timeout 15s,
 * clock-jump threshold 15s, clock-jump probe timeout 5s, status grace 15s, backoff 1s..60s.
 * Every value can be overridden through {@code builder.scheduler.dingtalk.*} in
 * {@code application.yml} or the corresponding environment variables.
 */
public record DingTalkStreamKeepaliveOptions(
        long pingIntervalMs,
        long pongTimeoutMs,
        long clockJumpThresholdMs,
        long clockJumpProbeTimeoutMs,
        long statusGraceMs,
        long initialBackoffMs,
        long maxBackoffMs) {

    public static final long DEFAULT_PING_INTERVAL_MS = 25_000L;
    public static final long DEFAULT_PONG_TIMEOUT_MS = 15_000L;
    public static final long DEFAULT_CLOCK_JUMP_THRESHOLD_MS = 15_000L;
    public static final long DEFAULT_CLOCK_JUMP_PROBE_TIMEOUT_MS = 5_000L;
    public static final long DEFAULT_STATUS_GRACE_MS = 15_000L;
    public static final long DEFAULT_INITIAL_BACKOFF_MS = 1_000L;
    public static final long DEFAULT_MAX_BACKOFF_MS = 60_000L;

    public DingTalkStreamKeepaliveOptions {
        pingIntervalMs = positive(pingIntervalMs, DEFAULT_PING_INTERVAL_MS);
        pongTimeoutMs = positive(pongTimeoutMs, DEFAULT_PONG_TIMEOUT_MS);
        clockJumpThresholdMs = positive(clockJumpThresholdMs, DEFAULT_CLOCK_JUMP_THRESHOLD_MS);
        clockJumpProbeTimeoutMs =
                positive(clockJumpProbeTimeoutMs, DEFAULT_CLOCK_JUMP_PROBE_TIMEOUT_MS);
        statusGraceMs = statusGraceMs < 0 ? DEFAULT_STATUS_GRACE_MS : statusGraceMs;
        initialBackoffMs = positive(initialBackoffMs, DEFAULT_INITIAL_BACKOFF_MS);
        maxBackoffMs = Math.max(initialBackoffMs, positive(maxBackoffMs, DEFAULT_MAX_BACKOFF_MS));
    }

    private static long positive(long v, long def) {
        return v > 0 ? v : def;
    }

    /** Returns the default options. */
    public static DingTalkStreamKeepaliveOptions defaults() {
        return new DingTalkStreamKeepaliveOptions(
                DEFAULT_PING_INTERVAL_MS,
                DEFAULT_PONG_TIMEOUT_MS,
                DEFAULT_CLOCK_JUMP_THRESHOLD_MS,
                DEFAULT_CLOCK_JUMP_PROBE_TIMEOUT_MS,
                DEFAULT_STATUS_GRACE_MS,
                DEFAULT_INITIAL_BACKOFF_MS,
                DEFAULT_MAX_BACKOFF_MS);
    }
}
