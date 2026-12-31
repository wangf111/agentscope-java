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
package io.agentscope.builder.web.managed;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

import org.junit.jupiter.api.Test;

class ForkSandboxToolTokenServiceTest {

    private final ForkSandboxToolTokenService tokens =
            new ForkSandboxToolTokenService("unit-test-sandbox-token-secret");

    @Test
    void issuedTokenResolvesToTheSameSession() {
        String token = tokens.issue("namespace:default:default", "sess-1");

        ForkSandboxToolTokenService.SessionRef ref = tokens.require(token);

        assertThat(ref.ownerId()).isEqualTo("namespace:default:default");
        assertThat(ref.sessionId()).isEqualTo("sess-1");
    }

    @Test
    void rejectsTamperedToken() {
        String token = tokens.issue("owner", "sess-1") + "x";

        assertThatThrownBy(() -> tokens.require(token))
                .isInstanceOf(IllegalArgumentException.class)
                .hasMessageContaining("令牌");
    }
}
