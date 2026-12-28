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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.builder.runtime.config.ChannelConfigEntry;
import io.agentscope.builder.web.config.ChannelRuntimeCatalog;
import io.agentscope.builder.web.config.SchedulerChannelRuntime;
import io.agentscope.core.message.Msg;
import io.agentscope.harness.agent.gateway.ChannelManager;
import io.agentscope.harness.agent.gateway.Gateway;
import io.agentscope.harness.agent.gateway.channel.Channel;
import io.agentscope.harness.agent.gateway.channel.ChannelConfig;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import java.lang.reflect.Method;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

/** Verifies the disconnect debounce applied when reporting channel runtime status. */
class SchedulerChannelRuntimeHealthTest {

    private static final ObjectMapper JSON = new ObjectMapper();
    private static final long GRACE = 15_000L;

    private HttpServer controlPlane;
    private final AtomicReference<String> lastReport = new AtomicReference<>();

    @BeforeEach
    void setUp() throws Exception {
        controlPlane = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        controlPlane.createContext(
                "/api/internal/channels/runtime",
                ex -> {
                    lastReport.set(
                            new String(ex.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
                    ex.sendResponseHeaders(200, -1);
                    ex.close();
                });
        controlPlane.start();
    }

    @AfterEach
    void tearDown() {
        controlPlane.stop(0);
    }

    static final class HealthChannel implements Channel, ChannelRuntimeHealth {
        volatile HealthSnapshot snapshot;

        HealthChannel(HealthSnapshot snapshot) {
            this.snapshot = snapshot;
        }

        @Override
        public String channelId() {
            return "ding-1";
        }

        @Override
        public ChannelConfig config() {
            return null;
        }

        @Override
        public Mono<Msg> dispatch(InboundMessage message) {
            return Mono.empty();
        }

        @Override
        public HealthSnapshot healthSnapshot() {
            return snapshot;
        }
    }

    private JsonNode report(HealthChannel channel) throws Exception {
        ChannelManager manager = new ChannelManager();
        manager.register(channel);
        ChannelRuntimeCatalog catalog = new ChannelRuntimeCatalog();
        ChannelConfigEntry entry =
                JSON.convertValue(Map.of("type", "dingtalk"), ChannelConfigEntry.class);
        catalog.replaceAll(Map.of("ding-1", entry));
        SchedulerChannelRuntime runtime =
                new SchedulerChannelRuntime(
                        manager,
                        (Gateway) null,
                        WebClient.create("http://127.0.0.1:" + controlPlane.getAddress().getPort()),
                        JSON,
                        catalog,
                        1,
                        10L,
                        0L,
                        true,
                        25_000L,
                        15_000L,
                        15_000L,
                        5_000L,
                        GRACE,
                        1_000L,
                        60_000L);
        Method m =
                SchedulerChannelRuntime.class.getDeclaredMethod("reportRuntimeStatus", Set.class);
        m.setAccessible(true);
        lastReport.set(null);
        m.invoke(runtime, Set.of());
        assertTrue(lastReport.get() != null, "runtime status report expected");
        return JSON.readTree(lastReport.get()).path("channels").get(0);
    }

    @Test
    void shortDisconnectWithinGraceKeepsStartedTrue() throws Exception {
        long now = System.currentTimeMillis();
        JsonNode item =
                report(
                        new HealthChannel(
                                new ChannelRuntimeHealth.HealthSnapshot(
                                        false, now - 5_000L, 0L, 0L, 1L, "pong timeout")));
        assertTrue(item.path("started").asBoolean());
        assertFalse(item.has("error"));
    }

    @Test
    void disconnectBeyondGraceReportsStartedFalseWithSanitizedError() throws Exception {
        long now = System.currentTimeMillis();
        JsonNode item =
                report(
                        new HealthChannel(
                                new ChannelRuntimeHealth.HealthSnapshot(
                                        false,
                                        now - 20_000L,
                                        0L,
                                        0L,
                                        3L,
                                        ResilientDingTalkStreamClient.sanitize(
                                                "websocket connect failed ticket=SECRET-TICKET"))));
        assertFalse(item.path("started").asBoolean());
        assertEquals("websocket connect failed ticket=***", item.path("error").asText());
        assertFalse(lastReport.get().contains("SECRET-TICKET"));
    }

    @Test
    void reconnectRestoresStartedTrueImmediately() throws Exception {
        long now = System.currentTimeMillis();
        HealthChannel channel =
                new HealthChannel(
                        new ChannelRuntimeHealth.HealthSnapshot(
                                false, now - 60_000L, 0L, 0L, 3L, "pong timeout"));
        assertFalse(report(channel).path("started").asBoolean());
        channel.snapshot = new ChannelRuntimeHealth.HealthSnapshot(true, 0L, now, now, 3L, null);
        JsonNode item = report(channel);
        assertTrue(item.path("started").asBoolean());
        assertFalse(item.has("error"));
    }

    @Test
    void connectedSnapshotIsStarted() {
        ChannelRuntimeHealth.ReportedStatus s =
                ChannelRuntimeHealth.evaluate(
                        new ChannelRuntimeHealth.HealthSnapshot(true, 0L, 1L, 1L, 0L, null),
                        System.currentTimeMillis(),
                        GRACE);
        assertTrue(s.started());
    }
}
