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
package io.agentscope.builder.web.a2a;

import java.time.Duration;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Single source of truth for A2A delegation step timeout across client, server, runner, bridge, and
 * queue poller ({@code builder.delegation.step-timeout-ms}).
 */
@Component
public class DelegationTimeoutProperties {

    public static final String PROPERTY_KEY = "builder.delegation.step-timeout-ms";
    public static final long DEFAULT_STEP_TIMEOUT_MS = 420_000L;
    public static final long MIN_STEP_TIMEOUT_MS = 10_000L;
    private static final long LEASE_BUFFER_MS = 60_000L;

    private final Duration stepTimeout;

    public DelegationTimeoutProperties() {
        this(DEFAULT_STEP_TIMEOUT_MS);
    }

    @Autowired
    public DelegationTimeoutProperties(
            @Value("${builder.delegation.step-timeout-ms:420000}") long stepTimeoutMs) {
        this.stepTimeout = Duration.ofMillis(Math.max(MIN_STEP_TIMEOUT_MS, stepTimeoutMs));
    }

    public Duration stepTimeout() {
        return stepTimeout;
    }

    public long stepTimeoutMs() {
        return stepTimeout.toMillis();
    }

    public long leaseMs() {
        return Math.max(LEASE_BUFFER_MS, stepTimeout.toMillis() + LEASE_BUFFER_MS);
    }

    public static Duration resolveOrDefault(Duration candidate) {
        if (candidate == null || candidate.isNegative() || candidate.isZero()) {
            return Duration.ofMillis(DEFAULT_STEP_TIMEOUT_MS);
        }
        return candidate;
    }
}
