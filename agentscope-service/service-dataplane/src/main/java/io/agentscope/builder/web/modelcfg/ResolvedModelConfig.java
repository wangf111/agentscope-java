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
package io.agentscope.builder.web.modelcfg;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;

/**
 * Immutable per-turn resolved model and generation parameter configuration.
 *
 * <p>Security invariant: {@link #toString()} MUST NEVER include the plaintext {@code apiKey}.
 */
public record ResolvedModelConfig(
        boolean useEnvDefault,
        String modelSource,
        String modelRefId,
        String protocol,
        String modelId,
        String baseUrl,
        String apiKey,
        Double temperature,
        Double topP,
        Integer maxTokens,
        Integer maxTokensLimit,
        Integer historyRounds,
        Boolean enableThinking,
        Integer thinkingBudget,
        String reasoningEffort,
        boolean locked) {

    /**
     * Computes a stable SHA-256 hex fingerprint over connection-relevant model attributes so
     * {@link ModelInstanceCache} can safely reuse model instances without ever exposing secrets.
     */
    public String fingerprint() {
        String raw =
                nullToEmpty(protocol)
                        + "|"
                        + nullToEmpty(modelId)
                        + "|"
                        + nullToEmpty(baseUrl)
                        + "|"
                        + nullToEmpty(apiKey)
                        + "|"
                        + (enableThinking != null ? enableThinking.toString() : "");
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] digest = md.digest(raw.getBytes(StandardCharsets.UTF_8));
            StringBuilder sb = new StringBuilder(digest.length * 2);
            for (byte b : digest) {
                sb.append(String.format("%02x", b));
            }
            return sb.toString();
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 unavailable", e);
        }
    }

    public String shortFingerprint() {
        String fp = fingerprint();
        return fp.length() > 8 ? fp.substring(0, 8) : fp;
    }

    @Override
    public String toString() {
        return "ResolvedModelConfig{"
                + "useEnvDefault="
                + useEnvDefault
                + ", modelSource="
                + nullToEmpty(modelSource)
                + ", modelRefId="
                + nullToEmpty(modelRefId)
                + ", protocol="
                + nullToEmpty(protocol)
                + ", modelId="
                + nullToEmpty(modelId)
                + ", baseUrl="
                + nullToEmpty(baseUrl)
                + ", apiKeyConfigured="
                + (apiKey != null && !apiKey.isEmpty())
                + ", fingerprint="
                + shortFingerprint()
                + ", temperature="
                + temperature
                + ", topP="
                + topP
                + ", maxTokens="
                + maxTokens
                + ", maxTokensLimit="
                + maxTokensLimit
                + ", historyRounds="
                + historyRounds
                + ", enableThinking="
                + enableThinking
                + ", thinkingBudget="
                + thinkingBudget
                + ", reasoningEffort="
                + nullToEmpty(reasoningEffort)
                + ", locked="
                + locked
                + "}";
    }

    private static String nullToEmpty(String s) {
        return s == null ? "" : s;
    }
}
