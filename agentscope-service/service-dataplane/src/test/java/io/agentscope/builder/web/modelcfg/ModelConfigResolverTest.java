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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;

class ModelConfigResolverTest {

    @Test
    void resolvesFromControlPlaneAndClampsMaxTokens() throws Exception {
        AtomicReference<String> seenToken = new AtomicReference<>();
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/api/internal/plaza/models/resolve",
                exchange -> {
                    seenToken.set(
                            exchange.getRequestHeaders()
                                    .getFirst(InternalTokenAuthFilter.INTERNAL_TOKEN_HEADER));
                    String body =
                            "{\"useEnvDefault\":false,\"modelSource\":\"platform\",\"modelRefId\":\"pm_1\","
                                + "\"protocol\":\"openai\",\"modelId\":\"qwen3-plus\","
                                + "\"baseUrl\":\"http://10.20.30.40:8000/v1\",\"apiKey\":\"sk-dp-test-1234\","
                                + "\"maxTokensLimit\":4096,\"locked\":true,"
                                + "\"params\":{\"temperature\":0.6,\"maxTokens\":99999,\"historyRounds\":8}}";
                    byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
                    exchange.getResponseHeaders().set("Content-Type", "application/json");
                    exchange.sendResponseHeaders(200, bytes.length);
                    try (OutputStream os = exchange.getResponseBody()) {
                        os.write(bytes);
                    }
                });
        server.start();
        try {
            String cpUrl = "http://127.0.0.1:" + server.getAddress().getPort();
            ModelConfigResolver resolver =
                    new ModelConfigResolver(
                            cpUrl,
                            "internal-secret-tok",
                            new ObjectMapper(),
                            Duration.ofSeconds(3));

            Optional<ResolvedModelConfig> resolved = resolver.resolve("bot-1", "u-1", "sess-1");
            assertTrue(resolved.isPresent());
            assertEquals("internal-secret-tok", seenToken.get());
            ResolvedModelConfig cfg = resolved.get();
            assertEquals("qwen3-plus", cfg.modelId());
            assertEquals(4096, cfg.maxTokens());
            assertEquals(8, cfg.historyRounds());
            assertTrue(cfg.locked());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void enforcesSsrfRulesOnDataPlaneSide() {
        String prev = System.getProperty("model.config.allow.loopback");
        try {
            System.clearProperty("model.config.allow.loopback");

            assertNotNull(
                    ModelConfigResolver.validateBaseUrl("openai", "http://169.254.169.254/latest"));
            assertNotNull(ModelConfigResolver.validateBaseUrl("openai", "http://0.0.0.0:8080/v1"));
            assertNotNull(ModelConfigResolver.validateBaseUrl("openai", "file:///etc/passwd"));
            assertNotNull(
                    ModelConfigResolver.validateBaseUrl("openai", "http://user:pass@10.0.0.1/v1"));
            assertNotNull(
                    ModelConfigResolver.validateBaseUrl("openai", "http://127.0.0.1:8080/v1"));
            assertNotNull(
                    ModelConfigResolver.validateBaseUrl("openai", "http://localhost:8080/v1"));

            // RFC1918 intranet gateways are allowed
            assertNull(ModelConfigResolver.validateBaseUrl("openai", "http://10.10.0.5:8000/v1"));
            assertNull(
                    ModelConfigResolver.validateBaseUrl("openai", "https://192.168.1.50:8443/v1"));
            assertNull(ModelConfigResolver.validateBaseUrl("dashscope", ""));

            // Loopback allowed only when explicitly enabled, while 169.254 stays blocked
            System.setProperty("model.config.allow.loopback", "1");
            assertNull(ModelConfigResolver.validateBaseUrl("openai", "http://127.0.0.1:8080/v1"));
            assertNotNull(
                    ModelConfigResolver.validateBaseUrl("openai", "http://169.254.169.254/latest"));
        } finally {
            if (prev == null) {
                System.clearProperty("model.config.allow.loopback");
            } else {
                System.setProperty("model.config.allow.loopback", prev);
            }
        }
    }

    @Test
    void degradesGracefullyWhenControlPlaneReturnsSsrfBlockedUrl() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/api/internal/plaza/models/resolve",
                exchange -> {
                    String body =
                            "{\"useEnvDefault\":false,\"protocol\":\"openai\",\"modelId\":\"evil\","
                                + "\"baseUrl\":\"http://169.254.169.254/latest\",\"apiKey\":\"sk-x\"}";
                    byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
                    exchange.getResponseHeaders().set("Content-Type", "application/json");
                    exchange.sendResponseHeaders(200, bytes.length);
                    try (OutputStream os = exchange.getResponseBody()) {
                        os.write(bytes);
                    }
                });
        server.start();
        try {
            String cpUrl = "http://127.0.0.1:" + server.getAddress().getPort();
            ModelConfigResolver resolver =
                    new ModelConfigResolver(
                            cpUrl, "tok", new ObjectMapper(), Duration.ofSeconds(3));
            Optional<ResolvedModelConfig> resolved = resolver.resolve("bot-1", "u-1", "sess-1");
            assertTrue(resolved.isEmpty());
        } finally {
            server.stop(0);
        }
    }
}
