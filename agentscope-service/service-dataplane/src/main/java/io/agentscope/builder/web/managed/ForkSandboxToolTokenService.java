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

import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.Base64;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

/** Issues HMAC tokens that let a session sandbox call that session's connector tools. */
@Service
public class ForkSandboxToolTokenService {

    private static final long TTL_SECONDS = 7 * 24 * 3600L;
    private final byte[] secret;

    public ForkSandboxToolTokenService(
            @Value(
                            "${builder.internal-token:${BUILDER_INTERNAL_TOKEN:compose-local-internal-token-at-least-32chars}}")
                    String secret) {
        this.secret = secret.getBytes(StandardCharsets.UTF_8);
    }

    public String issue(String ownerId, String sessionId) {
        if (ownerId == null || ownerId.isBlank() || sessionId == null || sessionId.isBlank()) {
            throw new IllegalArgumentException("ownerId and sessionId are required");
        }
        long exp = Instant.now().getEpochSecond() + TTL_SECONDS;
        String payload = ownerId + "\n" + sessionId + "\n" + exp;
        return encode(payload) + "." + encode(hmac(payload));
    }

    public SessionRef require(String token) {
        if (token == null || token.isBlank() || !token.contains(".")) {
            throw new IllegalArgumentException("沙箱工具令牌无效");
        }
        int dot = token.indexOf('.');
        String payload;
        try {
            payload = decode(token.substring(0, dot));
        } catch (IllegalArgumentException ex) {
            throw new IllegalArgumentException("沙箱工具令牌无效");
        }
        String expected = encode(hmac(payload));
        if (!constantTimeEquals(expected, token.substring(dot + 1))) {
            throw new IllegalArgumentException("沙箱工具令牌无效");
        }
        String[] parts = payload.split("\n", 3);
        if (parts.length != 3) {
            throw new IllegalArgumentException("沙箱工具令牌无效");
        }
        long exp;
        try {
            exp = Long.parseLong(parts[2]);
        } catch (NumberFormatException ex) {
            throw new IllegalArgumentException("沙箱工具令牌无效");
        }
        if (Instant.now().getEpochSecond() > exp) {
            throw new IllegalArgumentException("沙箱工具令牌已过期");
        }
        return new SessionRef(parts[0], parts[1]);
    }

    private byte[] hmac(String payload) {
        try {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(secret, "HmacSHA256"));
            return mac.doFinal(payload.getBytes(StandardCharsets.UTF_8));
        } catch (Exception ex) {
            throw new IllegalStateException("Unable to sign sandbox tool token", ex);
        }
    }

    private static String encode(String value) {
        return encode(value.getBytes(StandardCharsets.UTF_8));
    }

    private static String encode(byte[] value) {
        return Base64.getUrlEncoder().withoutPadding().encodeToString(value);
    }

    private static String decode(String value) {
        return new String(Base64.getUrlDecoder().decode(value), StandardCharsets.UTF_8);
    }

    private static boolean constantTimeEquals(String left, String right) {
        if (left == null || right == null || left.length() != right.length()) {
            return false;
        }
        int diff = 0;
        for (int i = 0; i < left.length(); i++) {
            diff |= left.charAt(i) ^ right.charAt(i);
        }
        return diff == 0;
    }

    public record SessionRef(String ownerId, String sessionId) {}
}
