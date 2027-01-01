package io.agentscope.builder.web.a2a;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.a2a.spec.AgentCard;
import io.a2a.util.Utils;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.SessionEventDto;
import io.agentscope.builder.web.managed.service.SessionEventLog;
import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.security.authentication.UsernamePasswordAuthenticationToken;
import org.springframework.security.core.Authentication;
import org.springframework.security.core.authority.SimpleGrantedAuthority;
import org.springframework.web.server.ResponseStatusException;

class A2aBotDelegationTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String TEST_TOKEN = "test-internal-token-32chars-0000";

    private static Authentication internalAuth() {
        return new UsernamePasswordAuthenticationToken(
                "internal",
                null,
                List.of(new SimpleGrantedAuthority(InternalTokenAuthFilter.ROLE_INTERNAL)));
    }

    @Test
    void a2aServerAndUpstreamClientRoundTripAndVisibilityGuards() throws Exception {
        String botId = "bot-dev-1";
        String hiddenBotId = "bot-priv-2";
        AtomicReference<String> receivedPrompt = new AtomicReference<>();
        AtomicReference<String> receivedSession = new AtomicReference<>();

        HttpServer httpServer = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        int port = httpServer.getAddress().getPort();

        A2aBotServerController controller =
                new A2aBotServerController(
                        (id, userId) -> {
                            if (botId.equals(id) && "user-1".equals(userId)) {
                                return new A2aBotServerController.BotCardMeta(
                                        botId, "Demo-开发", "负责写代码");
                            }
                            return null;
                        },
                        (ownerId, sessionId, callerUserId, prompt, timeout) -> {
                            receivedSession.set(sessionId);
                            receivedPrompt.set(prompt);
                            return "代码已写好：text_stats.py";
                        },
                        port,
                        Duration.ofSeconds(30));

        // Wire HTTP routes to controller with internal token check.
        httpServer.createContext(
                "/api/internal/a2a/bots/",
                exchange -> {
                    try {
                        String tok =
                                exchange.getRequestHeaders()
                                        .getFirst(InternalTokenAuthFilter.INTERNAL_TOKEN_HEADER);
                        if (!TEST_TOKEN.equals(tok)) {
                            exchange.sendResponseHeaders(401, -1);
                            return;
                        }
                        String path = exchange.getRequestURI().getPath();
                        String caller =
                                exchange.getRequestHeaders()
                                        .getFirst(ControlPlaneClient.CALLER_USER_HEADER);
                        String method = exchange.getRequestMethod();
                        if ("GET".equalsIgnoreCase(method)
                                && path.endsWith("/.well-known/agent-card.json")) {
                            String id =
                                    path.substring(
                                            "/api/internal/a2a/bots/".length(),
                                            path.length()
                                                    - "/.well-known/agent-card.json".length());
                            AgentCard card =
                                    controller
                                            .getAgentCard(id, caller, null, internalAuth())
                                            .block();
                            byte[] bytes =
                                    Utils.OBJECT_MAPPER
                                            .writeValueAsString(card)
                                            .getBytes(StandardCharsets.UTF_8);
                            exchange.getResponseHeaders()
                                    .add("Content-Type", "application/json; charset=utf-8");
                            exchange.sendResponseHeaders(200, bytes.length);
                            try (OutputStream os = exchange.getResponseBody()) {
                                os.write(bytes);
                            }
                            return;
                        }
                        if ("POST".equalsIgnoreCase(method)) {
                            String id = path.substring("/api/internal/a2a/bots/".length());
                            String body =
                                    new String(
                                            exchange.getRequestBody().readAllBytes(),
                                            StandardCharsets.UTF_8);
                            Map<String, String> hdrs = new LinkedHashMap<>();
                            exchange.getRequestHeaders()
                                    .forEach(
                                            (k, v) -> {
                                                if (v != null && !v.isEmpty())
                                                    hdrs.put(k, v.get(0));
                                            });
                            Object resp =
                                    controller
                                            .handleJsonRpc(id, body, hdrs, null, internalAuth())
                                            .block();
                            byte[] bytes =
                                    Utils.OBJECT_MAPPER
                                            .writeValueAsString(resp)
                                            .getBytes(StandardCharsets.UTF_8);
                            exchange.getResponseHeaders()
                                    .add("Content-Type", "application/json; charset=utf-8");
                            exchange.sendResponseHeaders(200, bytes.length);
                            try (OutputStream os = exchange.getResponseBody()) {
                                os.write(bytes);
                            }
                            return;
                        }
                        exchange.sendResponseHeaders(404, -1);
                    } catch (ResponseStatusException rse) {
                        exchange.sendResponseHeaders(rse.getStatusCode().value(), -1);
                    } catch (Exception ex) {
                        byte[] err =
                                String.valueOf(ex.getMessage()).getBytes(StandardCharsets.UTF_8);
                        exchange.sendResponseHeaders(500, err.length);
                        try (OutputStream os = exchange.getResponseBody()) {
                            os.write(err);
                        }
                    } finally {
                        exchange.close();
                    }
                });
        httpServer.start();
        try {
            A2aBotClientService client =
                    new A2aBotClientService(null, "http://127.0.0.1:" + port, TEST_TOKEN);
            A2aBotClientService.InvocationResult res =
                    client.invokeViaA2a(
                            botId,
                            "user-1",
                            "sess-deleg-1",
                            "user-1",
                            "请编写 text_stats.py",
                            Duration.ofSeconds(30),
                            0L);
            assertTrue(res.usedA2a());
            assertTrue(res.replyText().contains("text_stats.py"));
            assertEquals("sess-deleg-1", receivedSession.get());
            assertEquals("请编写 text_stats.py", receivedPrompt.get());

            // Visibility guard: hidden Bot must be rejected (403).
            ResponseStatusException exHidden =
                    assertThrows(
                            ResponseStatusException.class,
                            () ->
                                    controller
                                            .getAgentCard(
                                                    hiddenBotId, "user-1", null, internalAuth())
                                            .block());
            assertEquals(403, exHidden.getStatusCode().value());

            // Missing caller userId must be rejected (403).
            ResponseStatusException exNoUser =
                    assertThrows(
                            ResponseStatusException.class,
                            () -> controller.getAgentCard(botId, "", null, internalAuth()).block());
            assertEquals(403, exNoUser.getStatusCode().value());

            // Missing ROLE_INTERNAL must be rejected (403).
            Authentication nonInternal =
                    new UsernamePasswordAuthenticationToken("user-1", null, List.of());
            ResponseStatusException exNoToken =
                    assertThrows(
                            ResponseStatusException.class,
                            () ->
                                    controller
                                            .getAgentCard(botId, "user-1", null, nonInternal)
                                            .block());
            assertEquals(403, exNoToken.getStatusCode().value());
        } finally {
            httpServer.stop(0);
        }
    }

    @Test
    void a2aClientFallsBackDirectlyToDataplaneTurnWithoutAdapter() {
        AtomicInteger fallbackCalls = new AtomicInteger();
        DataplaneBotTurnBridge fakeBridge =
                new DataplaneBotTurnBridge(null, null) {
                    @Override
                    public String runTurnAndAwaitReply(
                            String ownerId,
                            String sessionId,
                            String originatingUserId,
                            String prompt,
                            Duration timeout) {
                        fallbackCalls.incrementAndGet();
                        return "fallback-ok:" + sessionId;
                    }
                };
        // Unreachable port forces A2A failure -> must fall back to DataplaneBotTurnBridge directly.
        A2aBotClientService client =
                new A2aBotClientService(fakeBridge, "http://127.0.0.1:1", TEST_TOKEN);
        A2aBotClientService.InvocationResult res =
                client.invokeTargetBot(
                        "bot-dev-1",
                        "user-1",
                        "sess-fallback-1",
                        "user-1",
                        "hello",
                        Duration.ofSeconds(10));
        assertFalse(res.usedA2a());
        assertEquals(1, fallbackCalls.get());
        assertEquals("fallback-ok:sess-fallback-1", res.replyText());
    }

    @Test
    void artifactHandoffCollectsDevFilesAndMaterializesIntoTestOpsWorkspace(@TempDir Path tempDir)
            throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        List<Map<String, Object>> stored = new ArrayList<>();

        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(
                        (method, path, body) -> {
                            try {
                                if ("POST".equals(method) && path.endsWith("/artifacts")) {
                                    @SuppressWarnings("unchecked")
                                    Map<String, Object> m = (Map<String, Object>) body;
                                    @SuppressWarnings("unchecked")
                                    List<Map<String, Object>> items =
                                            (List<Map<String, Object>>) m.get("items");
                                    stored.addAll(items);
                                    return "{\"items\":[]}";
                                }
                                if ("GET".equals(method) && path.contains("/delegation-chains/")) {
                                    return MAPPER.writeValueAsString(Map.of("items", stored));
                                }
                            } catch (Exception e) {
                                throw new RuntimeException(e);
                            }
                            return "{}";
                        },
                        paths);

        Path devRoot = paths.resolveSessionDataPath("user-1", "sess-dev");
        Files.createDirectories(devRoot);
        Map<String, String> before = handoff.snapshotWorkspace("user-1", "sess-dev");

        // Dev writes code and test files (and an internal .hidden file that must be skipped).
        Files.writeString(devRoot.resolve("text_stats.py"), "def count(s): return len(s)\n");
        Files.writeString(devRoot.resolve("test_text_stats.py"), "import text_stats\n");
        Files.writeString(devRoot.resolve(".secret"), "ignore-me");

        List<String> uploaded =
                handoff.collectAndUploadArtifacts("dlg_1", "dls_1", "user-1", "sess-dev", before);
        assertEquals(2, uploaded.size());
        assertTrue(uploaded.contains("text_stats.py"));
        assertTrue(uploaded.contains("test_text_stats.py"));

        // Materialize into TestOps workspace.
        List<String> delivered = handoff.materializeChainArtifacts("chain_1", "user-1", "sess-qa");
        assertEquals(2, delivered.size());
        Path qaRoot = paths.resolveSessionDataPath("user-1", "sess-qa");
        assertEquals(
                "def count(s): return len(s)\n", Files.readString(qaRoot.resolve("text_stats.py")));
        assertEquals("import text_stats\n", Files.readString(qaRoot.resolve("test_text_stats.py")));
    }

    @Test
    void pollerWakeEnforcesOriginatingUserAndSessionIdentityGuard() throws Exception {
        List<String> apiCalls = new ArrayList<>();
        List<String> wakes = new ArrayList<>();

        // Case 1: missing userId -> must mark delegation failed and NEVER wake.
        String missingUserJson =
                """
                {"delegation":{"id":"dlg_bad","chainId":"dlg_bad","userId":"","originSessionId":"sess_1","status":"waking","wakeState":"pending","steps":[]}}
                """;
        DelegationQueuePoller pollerBad =
                new DelegationQueuePoller(
                        (m, p, b) -> {
                            apiCalls.add(m + " " + p + " " + String.valueOf(b));
                            if ("GET".equals(m)) return missingUserJson;
                            return "{}";
                        },
                        null,
                        null,
                        (owner, sess, uid, msg) -> wakes.add(owner + ":" + sess + ":" + uid),
                        false,
                        1000,
                        60000,
                        Duration.ofSeconds(30));

        JsonNode payloadBad = MAPPER.readTree("{\"delegation_id\":\"dlg_bad\"}");
        assertThrows(
                DelegationQueuePoller.NonRetryableDelegationException.class,
                () -> pollerBad.handleWake(payloadBad));
        assertTrue(wakes.isEmpty());
        assertTrue(
                apiCalls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith(
                                                        "PATCH"
                                                            + " /api/internal/plaza/delegations/dlg_bad")
                                                && c.contains("failed")));

        // Case 2: valid originating user + originSessionId -> wakes strictly with those IDs.
        apiCalls.clear();
        String validJson =
                """
                {"delegation":{"id":"dlg_ok","chainId":"dlg_ok","userId":"usr-real","originSessionId":"sess_orig","status":"waking","wakeState":"pending","roundNo":1,"maxRounds":6,"steps":[{"targetBotId":"b-dev","targetBotName":"Demo-开发","role":"executor","status":"completed","durationMs":1200,"outputSummary":"已完成"}]}}
                """;
        DelegationQueuePoller pollerOk =
                new DelegationQueuePoller(
                        (m, p, b) -> {
                            apiCalls.add(m + " " + p + " " + String.valueOf(b));
                            if ("GET".equals(m)) return validJson;
                            if ("POST".equals(m) && p.endsWith("/authorize-wake"))
                                return "{\"authorized\":true,\"sessionOwnerId\":\"namespace:default:default\",\"userId\":\"usr-real\"}";
                            return "{}";
                        },
                        null,
                        null,
                        (owner, sess, uid, msg) -> {
                            assertTrue(msg.startsWith(DelegationQueuePoller.WAKE_PREFIX));
                            assertTrue(msg.contains("Demo-开发"));
                            wakes.add(owner + ":" + sess + ":" + uid);
                        },
                        false,
                        1000,
                        60000,
                        Duration.ofSeconds(30));

        pollerOk.handleWake(MAPPER.readTree("{\"delegation_id\":\"dlg_ok\"}"));
        assertEquals(List.of("namespace:default:default:sess_orig:usr-real"), wakes);
        assertTrue(
                apiCalls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith("PATCH /api/internal/plaza/delegations/dlg_ok")
                                                && c.contains("completed")));
    }

    @Test
    void turnBridgeTimeoutThrowsAndStepRecordedAsFailedNotCompleted() throws Exception {
        SessionEventLog mockLog = org.mockito.Mockito.mock(SessionEventLog.class);
        DataSessionService mockSession = org.mockito.Mockito.mock(DataSessionService.class);
        org.mockito.Mockito.when(mockLog.list("sess-timeout", null)).thenReturn(List.of());
        DataplaneBotTurnBridge bridge = new DataplaneBotTurnBridge(mockSession, mockLog);

        // Must throw BotTurnTimeoutException (never wrap timeout into reply text).
        assertThrows(
                DataplaneBotTurnBridge.BotTurnTimeoutException.class,
                () ->
                        bridge.awaitExistingTurnCompletion(
                                "sess-timeout", 0L, Duration.ofMillis(80)));

        // When poller executes a step whose A2A invocation times out, step MUST be patched failed
        // (never completed) and maybe-wake MUST be called so coordinator gets the failure reason.
        AtomicReference<String> patchedStatus = new AtomicReference<>("");
        AtomicReference<String> patchedError = new AtomicReference<>("");
        AtomicReference<Boolean> wakeTriggered = new AtomicReference<>(false);
        DelegationQueuePoller.ControlPlaneApi fakeApi =
                (method, path, body) -> {
                    if ("GET".equals(method) && path.endsWith("/delegations/dlg-to")) {
                        return "{\"delegation\":{\"id\":\"dlg-to\",\"chainId\":\"dlg-to\",\"userId\":\"admin\",\"originSessionId\":\"sess-coord\",\"status\":\"running\",\"steps\":[{\"id\":\"step-to\",\"targetBotId\":\"bot-dev\",\"status\":\"queued\",\"taskText\":\"write"
                                   + " code\"}]}}";
                    }
                    if ("POST".equals(method) && path.endsWith("/ensure-session")) {
                        return "{\"sessionId\":\"sess-dev-to\",\"ownerId\":\"namespace:default:default\"}";
                    }
                    if ("PATCH".equals(method) && path.endsWith("/delegation-steps/step-to")) {
                        if (body instanceof Map<?, ?> m
                                && Boolean.TRUE.equals(m.get("markEnded"))) {
                            patchedStatus.set(String.valueOf(m.get("status")));
                            patchedError.set(String.valueOf(m.get("errorMessage")));
                        }
                        return "{}";
                    }
                    if ("POST".equals(method) && path.endsWith("/maybe-wake")) {
                        wakeTriggered.set(true);
                        return "{}";
                    }
                    return "{}";
                };
        A2aBotClientService failingClient =
                new A2aBotClientService(bridge, "http://127.0.0.1:1", "") {
                    @Override
                    public InvocationResult invokeTargetBot(
                            String targetBotId,
                            String ownerId,
                            String scopeSessionId,
                            String originatingUserId,
                            String taskPrompt,
                            Duration timeout) {
                        throw new DataplaneBotTurnBridge.BotTurnTimeoutException(
                                "子 Bot 执行超时（180s）");
                    }
                };
        DelegationQueuePoller poller =
                new DelegationQueuePoller(
                        fakeApi,
                        failingClient,
                        null,
                        (o, s, u, m) -> {},
                        false,
                        1000,
                        60000,
                        Duration.ofSeconds(1));
        poller.handleStep(
                MAPPER.readTree("{\"delegation_id\":\"dlg-to\",\"step_id\":\"step-to\"}"));
        assertEquals("failed", patchedStatus.get());
        assertTrue(patchedError.get().contains("超时"));
        assertTrue(wakeTriggered.get());
    }

    @Test
    void postDeliveryA2aErrorNeverReExecutesFallbackTurn() {
        java.util.concurrent.atomic.AtomicInteger runTurnCalls =
                new java.util.concurrent.atomic.AtomicInteger(0);
        DataplaneBotTurnBridge fakeBridge =
                new DataplaneBotTurnBridge(null, null) {
                    @Override
                    public long latestSeq(String sessionId) {
                        return 5L;
                    }

                    @Override
                    public String runTurnAndAwaitReply(
                            String ownerId,
                            String sessionId,
                            String originatingUserId,
                            String prompt,
                            Duration timeout) {
                        runTurnCalls.incrementAndGet();
                        return "SHOULD_NOT_RUN";
                    }
                };

        // Simulate post-delivery read timeout / parse error (NOT PreDeliveryUnavailableException,
        // NOT ConnectException).
        A2aBotClientService client =
                new A2aBotClientService(fakeBridge, "http://127.0.0.1:18082", "tok") {
                    @Override
                    InvocationResult invokeViaA2a(
                            String targetBotId,
                            String ownerId,
                            String scopeSessionId,
                            String originatingUserId,
                            String taskPrompt,
                            Duration timeout,
                            long beforeSeq) {
                        throw new RuntimeException("Read timed out after message/send");
                    }
                };

        assertThrows(
                DataplaneBotTurnBridge.BotTurnFailureException.class,
                () ->
                        client.invokeTargetBot(
                                "bot-dev",
                                "namespace:default:default",
                                "sess-dev-1",
                                "admin",
                                "write code",
                                Duration.ofSeconds(5)));
        assertEquals(0, runTurnCalls.get(), "post-delivery error must NEVER re-run fallback turn");
    }

    @Test
    void handleAgentExecuteErrorTextRecordedAsFailedNotCompleted() throws Exception {
        assertTrue(
                A2aBotClientService.looksLikeTurnFailureText(
                        "Handle Agent execute error: 子 Bot 执行超时（超过 420s 未达到完成状态）"));
        assertTrue(
                A2aBotClientService.looksLikeTurnFailureText(
                        "Handle Agent execute error: java.lang.RuntimeException: boom"));

        DelegationTimeoutProperties props = new DelegationTimeoutProperties();
        assertEquals(Duration.ofSeconds(3600), props.stepTimeout());
        assertEquals(Duration.ofSeconds(600), props.inactivityTimeout());
        assertEquals(Duration.ofSeconds(3600), DelegationTimeoutProperties.resolveOrDefault(null));

        List<String> apiCalls = new ArrayList<>();
        DelegationQueuePoller poller =
                new DelegationQueuePoller(
                        (m, p, b) -> {
                            apiCalls.add(m + " " + p + " " + String.valueOf(b));
                            if ("GET".equals(m) && p.contains("/delegations/dlg_err_txt")) {
                                return "{\"delegation\":{\"id\":\"dlg_err_txt\",\"chainId\":\"dlg_err_txt\",\"userId\":\"admin\",\"originSessionId\":\"sess_orig\",\"status\":\"running\",\"steps\":[{\"id\":\"step_err_1\",\"targetBotId\":\"bot-dev\",\"targetBotName\":\"Demo-开发\",\"status\":\"queued\",\"taskText\":\"run\"}]}}";
                            }
                            if ("POST".equals(m) && p.endsWith("/ensure-session")) {
                                return "{\"sessionId\":\"sess_child_err\",\"ownerId\":\"namespace:default:default\"}";
                            }
                            return "{}";
                        },
                        new A2aBotClientService(null, "http://127.0.0.1:1", "") {
                            @Override
                            public InvocationResult invokeTargetBot(
                                    String targetBotId,
                                    String ownerId,
                                    String scopeSessionId,
                                    String originatingUserId,
                                    String taskPrompt,
                                    Duration timeout) {
                                return new InvocationResult(
                                        "Handle Agent execute error: 子 Bot 执行超时（超过 420s 未达到完成状态）",
                                        "t1",
                                        "c1",
                                        true);
                            }
                        },
                        null,
                        (o, s, u, msg) -> {},
                        false,
                        1000,
                        60000,
                        props.stepTimeout());

        poller.handleStep(
                MAPPER.readTree("{\"delegation_id\":\"dlg_err_txt\",\"step_id\":\"step_err_1\"}"));

        assertTrue(
                apiCalls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith(
                                                        "PATCH"
                                                            + " /api/internal/plaza/delegation-steps/step_err_1")
                                                && c.contains("status=failed")
                                                && c.contains("Handle Agent execute error")),
                "Handle Agent execute error must be recorded as status=failed, got: " + apiCalls);
    }

    @Test
    void unauthorizedWakeDeadLettersImmediatelyWithoutRetryStorm() throws Exception {
        AtomicReference<Boolean> deadLettered = new AtomicReference<>(false);
        AtomicReference<Boolean> retried = new AtomicReference<>(false);
        AtomicReference<String> delegStatus = new AtomicReference<>("");
        DelegationQueuePoller.ControlPlaneApi fakeApi =
                (method, path, body) -> {
                    if ("GET".equals(method) && path.endsWith("/delegations/dlg-403")) {
                        return "{\"delegation\":{\"id\":\"dlg-403\",\"chainId\":\"dlg-403\",\"userId\":\"bob\",\"originSessionId\":\"sess-alice\",\"status\":\"waking\",\"wakeState\":\"pending\",\"steps\":[]}}";
                    }
                    if ("POST".equals(method) && path.endsWith("/authorize-wake")) {
                        return "{\"authorized\":false,\"error\":\"发起用户无权访问原会话，拒绝唤醒\"}";
                    }
                    if ("PATCH".equals(method) && path.endsWith("/delegations/dlg-403")) {
                        if (body instanceof Map<?, ?> m) {
                            delegStatus.set(String.valueOf(m.get("status")));
                        }
                        return "{}";
                    }
                    if ("POST".equals(method) && path.endsWith("/dead-letter")) {
                        deadLettered.set(true);
                        return "{}";
                    }
                    if ("POST".equals(method) && path.endsWith("/retry")) {
                        retried.set(true);
                        return "{}";
                    }
                    return "{}";
                };
        DelegationQueuePoller poller =
                new DelegationQueuePoller(
                        fakeApi,
                        null,
                        null,
                        (o, s, u, m) -> {},
                        false,
                        1000,
                        60000,
                        Duration.ofSeconds(5));
        poller.processQueueItem(
                MAPPER.readTree(
                        "{\"id\":\"q-403\",\"kind\":\"delegation_wake\",\"payload\":{\"delegation_id\":\"dlg-403\"}}"));
        assertTrue(deadLettered.get(), "403 unauthorized wake must dead-letter immediately");
        assertFalse(retried.get(), "403 unauthorized wake must NOT retry");
        assertEquals("failed", delegStatus.get());
    }

    @Test
    void a2aClientResolvesPerBotBaseUrlsAndCustomAgentCardResolver() {
        Map<String, String> perBot =
                A2aBotClientService.parseBotBaseUrls(
                        "bot-remote-a=http://node-a.internal:9001/,bot-remote-b=http://node-b.internal:9002");
        A2aBotClientService client =
                new A2aBotClientService(
                        null, "http://default.internal:8080", perBot, TEST_TOKEN, null);
        assertEquals("http://node-a.internal:9001", client.resolveTargetBaseUrl("bot-remote-a"));
        assertEquals("http://node-b.internal:9002", client.resolveTargetBaseUrl("bot-remote-b"));
        assertEquals("http://default.internal:8080", client.resolveTargetBaseUrl("bot-local"));

        // Default base URL derivation avoids hardcoded hosts and uses configured or loopback host.
        String derived = A2aBotClientService.resolveDefaultBaseUrl("", "0.0.0.0", 9090);
        assertTrue(derived.startsWith("http://") && derived.endsWith(":9090"), derived);
        assertEquals(
                "http://svc.internal:9090",
                A2aBotClientService.resolveDefaultBaseUrl("http://svc.internal:9090/", "", 9090));

        // Server controller honors configured advertisedBaseUrl when request is absent.
        A2aBotServerController ctrl =
                new A2aBotServerController(
                        (id, u) -> null,
                        (o, s, u, p, t) -> "",
                        "http://dataplane-2.internal:8088/",
                        8088,
                        Duration.ofSeconds(30));
        assertEquals(
                "http://dataplane-2.internal:8088/api/internal/a2a/bots/bot-x",
                ctrl.resolveEndpointUrl(null, "bot-x"));
    }

    @Test
    void a2aClientUsesExternalAgentCardResolverWhenProvided() throws Exception {
        String botId = "bot-discovered-1";
        HttpServer httpServer = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        int port = httpServer.getAddress().getPort();
        String baseUrl = "http://127.0.0.1:" + port;

        A2aBotServerController controller =
                new A2aBotServerController(
                        (id, userId) ->
                                botId.equals(id)
                                        ? new A2aBotServerController.BotCardMeta(
                                                botId, "DiscoveredBot", "Discovered via registry")
                                        : null,
                        (ownerId, sessionId, callerUserId, prompt, timeout) -> "discovered-ok",
                        baseUrl,
                        port,
                        Duration.ofSeconds(30));

        httpServer.createContext(
                "/api/internal/a2a/bots/",
                exchange -> {
                    try {
                        String id =
                                exchange.getRequestURI()
                                        .getPath()
                                        .substring("/api/internal/a2a/bots/".length());
                        String body =
                                new String(
                                        exchange.getRequestBody().readAllBytes(),
                                        StandardCharsets.UTF_8);
                        Map<String, String> hdrs = new LinkedHashMap<>();
                        exchange.getRequestHeaders()
                                .forEach(
                                        (k, v) -> {
                                            if (v != null && !v.isEmpty()) hdrs.put(k, v.get(0));
                                        });
                        Object resp =
                                controller
                                        .handleJsonRpc(id, body, hdrs, null, internalAuth())
                                        .block();
                        byte[] bytes =
                                Utils.OBJECT_MAPPER
                                        .writeValueAsString(resp)
                                        .getBytes(StandardCharsets.UTF_8);
                        exchange.getResponseHeaders()
                                .add("Content-Type", "application/json; charset=utf-8");
                        exchange.sendResponseHeaders(200, bytes.length);
                        try (OutputStream os = exchange.getResponseBody()) {
                            os.write(bytes);
                        }
                    } catch (Exception ex) {
                        exchange.sendResponseHeaders(500, -1);
                    }
                });
        httpServer.start();
        try {
            AgentCard registeredCard =
                    controller.getAgentCard(botId, "user-1", null, internalAuth()).block();
            AtomicInteger resolverCalls = new AtomicInteger();
            io.agentscope.core.a2a.agent.card.AgentCardResolver customResolver =
                    agentName -> {
                        resolverCalls.incrementAndGet();
                        return registeredCard;
                    };
            A2aBotClientService client =
                    new A2aBotClientService(null, "", Map.of(), TEST_TOKEN, customResolver);
            A2aBotClientService.InvocationResult res =
                    client.invokeTargetBot(
                            botId, "owner-1", "sess-1", "user-1", "hello", Duration.ofSeconds(15));
            assertTrue(res.usedA2a());
            assertEquals("discovered-ok", res.replyText());
            assertEquals(1, resolverCalls.get());
        } finally {
            httpServer.stop(0);
        }
    }

    @Test
    void handleWakeSyncsChainArtifactsIntoCoordinatorSessionRoot(@TempDir Path tmp)
            throws Exception {
        SharedWorkspacePaths wsPaths = new SharedWorkspacePaths(tmp);
        String ownerId = "namespace:default:default";
        String originSessionId = "sess-coord-wake-sync";
        String chainId = "dlg-chain-sync-1";
        String pyContent = "def stats(s):\n    return len(s)\n";
        String b64 =
                java.util.Base64.getEncoder()
                        .encodeToString(pyContent.getBytes(StandardCharsets.UTF_8));

        AtomicReference<String> wokenSession = new AtomicReference<>();
        DelegationQueuePoller.ControlPlaneApi fakeApi =
                (method, path, body) -> {
                    if (path.endsWith("/delegations/" + chainId)) {
                        return "{\"delegation\":{\"id\":\""
                                + chainId
                                + "\",\"chainId\":\""
                                + chainId
                                + "\",\"userId\":\"admin\",\"originSessionId\":\""
                                + originSessionId
                                + "\",\"status\":\"running\",\"wakeState\":\"pending\","
                                + "\"steps\":[{\"targetBotName\":\"ChildBot\",\"status\":\"completed\",\"outputSummary\":\"done\"}]}}";
                    }
                    if (path.endsWith("/authorize-wake")) {
                        return "{\"authorized\":true,\"sessionOwnerId\":\"" + ownerId + "\"}";
                    }
                    if (path.endsWith("/delegation-chains/" + chainId + "/artifacts")) {
                        return "{\"items\":[{\"relPath\":\"text_stats.py\",\"filename\":\"text_stats.py\",\"contentBase64\":\""
                                + b64
                                + "\"}]}";
                    }
                    return "{\"ok\":true}";
                };

        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(fakeApi::call, wsPaths);
        DelegationQueuePoller poller =
                new DelegationQueuePoller(
                        fakeApi,
                        null,
                        handoff,
                        (o, s, u, m) -> wokenSession.set(s),
                        false,
                        1000L,
                        1000L,
                        Duration.ofSeconds(30));

        poller.handleWake(MAPPER.readTree("{\"delegation_id\":\"" + chainId + "\"}"));

        assertEquals(originSessionId, wokenSession.get());
        Path coordRoot = wsPaths.resolveSessionDataPath(ownerId, originSessionId);
        Path synced = coordRoot.resolve("text_stats.py");
        assertTrue(
                Files.isRegularFile(synced),
                "Child artifact must be materialized in coordinator workspace");
        assertEquals(pyContent, Files.readString(synced));
        assertFalse(
                Files.exists(coordRoot.resolve(originSessionId).resolve("text_stats.py")),
                "Coordinator sync must not create duplicate session-subdir copy");
    }

    @Test
    void doesNotCollectTranscriptReferencedFilesOutsideSessionWorkspace(@TempDir Path tempDir)
            throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        List<Map<String, Object>> stored = new ArrayList<>();
        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(
                        (method, path, body) -> {
                            if ("POST".equals(method) && path.endsWith("/artifacts")) {
                                @SuppressWarnings("unchecked")
                                Map<String, Object> m = (Map<String, Object>) body;
                                @SuppressWarnings("unchecked")
                                List<Map<String, Object>> items =
                                        (List<Map<String, Object>>) m.get("items");
                                stored.addAll(items);
                            }
                            return "{\"items\":[]}";
                        },
                        paths);
        Path conventional = tempDir.resolve("outside-session").toAbsolutePath().normalize();
        Files.createDirectories(conventional);
        String tag = "handoff-test-" + System.nanoTime();
        Path report = conventional.resolve(tag + "-report.md");
        Path stale = conventional.resolve(tag + "-stale.md");
        Path unreferenced = conventional.resolve(tag + "-unreferenced.md");
        try {
            Files.writeString(stale, "stale\n");
            Files.setLastModifiedTime(
                    stale,
                    java.nio.file.attribute.FileTime.fromMillis(
                            System.currentTimeMillis() - 3_600_000L));
            Path session = paths.resolveSessionDataPath("user-1", "sess-review");
            Files.createDirectories(session.resolve("agents"));
            Map<String, String> before = handoff.snapshotWorkspace("user-1", "sess-review");

            Files.writeString(report, "# report\n");
            Files.writeString(unreferenced, "other agent\n");
            Files.writeString(
                    session.resolve("agents").resolve("s.jsonl"),
                    "{\"command\":\"cat "
                            + report
                            + "\"}\n"
                            + "{\"command\":\"cat "
                            + stale
                            + "\"}\n");

            List<String> up =
                    handoff.collectAndUploadArtifacts(
                            "dlg_t", "dls_t", "user-1", "sess-review", before);
            assertFalse(up.contains("deliverables/" + tag + "-report.md"), up.toString());
            assertFalse(up.contains("deliverables/" + tag + "-stale.md"), up.toString());
            assertFalse(up.contains("deliverables/" + tag + "-unreferenced.md"), up.toString());
            assertTrue(up.stream().noneMatch(x -> x.contains(tag)), up.toString());
        } finally {
            Files.deleteIfExists(report);
            Files.deleteIfExists(stale);
            Files.deleteIfExists(unreferenced);
        }
    }

    @Test
    void collectsMultiStepSubdirectoryDeliverablesWrittenOutsideSessionWorkspace(
            @TempDir Path tempDir) throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        List<Map<String, Object>> stored = new ArrayList<>();
        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(
                        (method, path, body) -> {
                            try {
                                if ("POST".equals(method) && path.endsWith("/artifacts")) {
                                    @SuppressWarnings("unchecked")
                                    Map<String, Object> m = (Map<String, Object>) body;
                                    @SuppressWarnings("unchecked")
                                    List<Map<String, Object>> items =
                                            (List<Map<String, Object>>) m.get("items");
                                    stored.addAll(items);
                                    return "{\"items\":[]}";
                                }
                                if ("GET".equals(method) && path.contains("/delegation-chains/")) {
                                    return MAPPER.writeValueAsString(Map.of("items", stored));
                                }
                            } catch (Exception e) {
                                throw new RuntimeException(e);
                            }
                            return "{}";
                        },
                        paths);

        // Pre-existing file in the shared workspace root must not be collected.
        Path sharedDir = Files.createDirectories(tempDir.resolve("shared_project"));
        Files.writeString(sharedDir.resolve("old.txt"), "old\n");
        // Another session's private file must never leak.
        Path otherSession = paths.resolveSessionDataPath("user-1", "sess-other");
        Files.createDirectories(otherSession);

        // Step 1 (dev): writes into the shared workspace root with subdirectories, plus a file in
        // its own session workspace whose basename collides with a shared-root file.
        Path devRoot = paths.resolveSessionDataPath("user-1", "sess-dev");
        Files.createDirectories(devRoot);
        Map<String, String> before1 = handoff.snapshotWorkspace("user-1", "sess-dev");
        Path proj = Files.createDirectories(tempDir.resolve("proj"));
        Files.createDirectories(proj.resolve("tests"));
        Files.writeString(proj.resolve("text_stats.py"), "dev-code\n");
        Files.writeString(proj.resolve("tests").resolve("test_text_stats.py"), "dev-test\n");
        Files.writeString(proj.resolve("sample.txt"), "sample\n");
        Files.createDirectories(proj.resolve("__pycache__"));
        Files.writeString(proj.resolve("__pycache__").resolve("x.pyc"), "cache");
        Files.writeString(devRoot.resolve("text_stats.py"), "session-copy\n");
        Files.writeString(otherSession.resolve("leak.txt"), "other-session\n");
        List<String> up1 =
                handoff.collectAndUploadArtifacts("dlg_1", "dls_1", "user-1", "sess-dev", before1);

        // Step 2 (reviewer): relative write inside its session workspace subdir + report.
        Path qaRoot = paths.resolveSessionDataPath("user-1", "sess-qa");
        Files.createDirectories(qaRoot.resolve("proj"));
        Map<String, String> before2 = handoff.snapshotWorkspace("user-1", "sess-qa");
        Files.writeString(qaRoot.resolve("proj").resolve("verify.py"), "verify\n");
        Files.writeString(qaRoot.resolve("verify_report.md"), "# report\n");
        List<String> up2 =
                handoff.collectAndUploadArtifacts("dlg_1", "dls_2", "user-1", "sess-qa", before2);

        assertTrue(up1.contains("text_stats.py"), up1.toString());
        assertFalse(up1.contains("deliverables/proj/text_stats.py"), up1.toString());
        assertFalse(up1.contains("deliverables/proj/tests/test_text_stats.py"), up1.toString());
        assertFalse(up1.contains("deliverables/proj/sample.txt"), up1.toString());
        assertFalse(up1.contains("deliverables/shared_project/old.txt"), up1.toString());
        assertTrue(up1.stream().noneMatch(p -> p.contains("__pycache__")), up1.toString());
        assertTrue(up1.stream().noneMatch(p -> p.contains("leak.txt")), up1.toString());
        assertTrue(up2.contains("proj/verify.py"), up2.toString());
        assertTrue(up2.contains("verify_report.md"), up2.toString());

        // Coordinator wake sync keeps every step's files with relative paths.
        List<String> synced =
                handoff.materializeChainArtifacts("chain_1", "user-1", "sess-coord", false);
        Path coord = paths.resolveSessionDataPath("user-1", "sess-coord");
        assertEquals("session-copy\n", Files.readString(coord.resolve("text_stats.py")));
        assertFalse(Files.exists(coord.resolve("deliverables/proj/text_stats.py")));
        assertFalse(Files.exists(coord.resolve("deliverables/proj/tests/test_text_stats.py")));
        assertFalse(Files.exists(coord.resolve("deliverables/proj/sample.txt")));
        assertEquals("verify\n", Files.readString(coord.resolve("proj/verify.py")));
        assertEquals("# report\n", Files.readString(coord.resolve("verify_report.md")));
        assertTrue(synced.size() >= 3, synced.toString());
    }

    @Test
    void doesNotCollectConcurrentFileFromAnotherSessionOrSharedRoot(@TempDir Path tempDir)
            throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        List<Map<String, Object>> stored = new ArrayList<>();
        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(
                        (method, path, body) -> {
                            if ("POST".equals(method) && path.endsWith("/artifacts")) {
                                @SuppressWarnings("unchecked")
                                Map<String, Object> m = (Map<String, Object>) body;
                                @SuppressWarnings("unchecked")
                                List<Map<String, Object>> items =
                                        (List<Map<String, Object>>) m.get("items");
                                stored.addAll(items);
                            }
                            return "{\"items\":[]}";
                        },
                        paths);
        Path mine = paths.resolveSessionDataPath("user-1", "sess-mine");
        Path other = paths.resolveSessionDataPath("user-2", "sess-other");
        Files.createDirectories(mine);
        Files.createDirectories(other);
        Map<String, String> before = handoff.snapshotWorkspace("user-1", "sess-mine");
        Files.writeString(mine.resolve("mine.py"), "mine\n");
        Files.createDirectories(mine.resolve("tests"));
        Files.writeString(mine.resolve("tests").resolve("test_mine.py"), "test\n");
        Files.writeString(other.resolve("foreign.py"), "foreign\n");
        Files.writeString(tempDir.resolve("shared-concurrent.txt"), "shared\n");
        List<String> up =
                handoff.collectAndUploadArtifacts(
                        "dlg_iso", "dls_iso", "user-1", "sess-mine", before);
        assertTrue(up.contains("mine.py"), up.toString());
        assertTrue(up.contains("tests/test_mine.py"), up.toString());
        assertTrue(up.stream().noneMatch(x -> x.contains("foreign")), up.toString());
        assertTrue(up.stream().noneMatch(x -> x.contains("shared-concurrent")), up.toString());
    }

    @Test
    void collectsConfiguredExtraRootChangesButNotUnchangedOrForeignFiles(@TempDir Path tempDir)
            throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        Path extra = Files.createDirectories(tempDir.resolve("repos/app"));
        Path otherRepo = Files.createDirectories(tempDir.resolve("repos/other"));
        Files.writeString(extra.resolve("keep.java"), "old\n");
        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(
                        (method, path, body) -> "{\"items\":[]}", paths);
        handoff.setExtraWorkRoots(extra.toString(), "bot-dev=" + extra);
        Path mine = paths.resolveSessionDataPath("user-1", "sess-mine");
        Files.createDirectories(mine);
        Map<String, String> before = handoff.snapshotWorkspace("user-1", "sess-mine", "bot-dev");
        Files.writeString(mine.resolve("main.py"), "main\n");
        Files.createDirectories(mine.resolve("tests"));
        Files.writeString(mine.resolve("tests/test_main.py"), "test\n");
        Files.writeString(extra.resolve("changed.java"), "new\n");
        Files.writeString(otherRepo.resolve("foreign.java"), "foreign\n");
        Files.writeString(tempDir.resolve("shared-concurrent.txt"), "shared\n");
        List<String> uploaded =
                handoff.collectAndUploadArtifacts(
                        "dlg_extra", "step_extra", "user-1", "sess-mine", before, "bot-dev");
        assertTrue(uploaded.contains("main.py"), uploaded.toString());
        assertTrue(uploaded.contains("tests/test_main.py"), uploaded.toString());
        assertTrue(
                uploaded.stream().anyMatch(x -> x.endsWith("changed.java")), uploaded.toString());
        assertTrue(uploaded.stream().noneMatch(x -> x.contains("keep.java")), uploaded.toString());
        assertTrue(
                uploaded.stream().noneMatch(x -> x.contains("foreign.java")), uploaded.toString());
        assertTrue(
                uploaded.stream().noneMatch(x -> x.contains("shared-concurrent")),
                uploaded.toString());

        DelegationArtifactHandoffService none =
                new DelegationArtifactHandoffService(
                        (method, path, body) -> "{\"items\":[]}", paths);
        Map<String, String> beforeNone = none.snapshotWorkspace("user-1", "sess-mine");
        Files.writeString(extra.resolve("later.java"), "later\n");
        List<String> without =
                none.collectAndUploadArtifacts(
                        "dlg_none", "step_none", "user-1", "sess-mine", beforeNone);
        assertTrue(without.stream().noneMatch(x -> x.contains("later.java")), without.toString());
    }

    @Test
    void inactivityAndAbsoluteStepTimeoutsAreIndependent() throws Exception {
        DelegationTimeoutProperties props =
                new DelegationTimeoutProperties(
                        250L,
                        5_000L,
                        Map.of(
                                "bot-long",
                                new DelegationTimeoutProperties.Limits(
                                        Duration.ofMillis(400), Duration.ofSeconds(8))));
        assertEquals(Duration.ofMillis(250), props.inactivityTimeout());
        assertEquals(Duration.ofMillis(400), props.limitsFor("bot-long").inactivity());

        SessionEventLog silentLog = org.mockito.Mockito.mock(SessionEventLog.class);
        org.mockito.Mockito.when(silentLog.list("sess-silent", null)).thenReturn(List.of());
        DataplaneBotTurnBridge silent =
                new DataplaneBotTurnBridge(
                        org.mockito.Mockito.mock(DataSessionService.class), silentLog);
        silent.setTimeoutProperties(props);
        long silentStart = System.nanoTime();
        DataplaneBotTurnBridge.BotTurnTimeoutException silentEx =
                assertThrows(
                        DataplaneBotTurnBridge.BotTurnTimeoutException.class,
                        () ->
                                silent.awaitExistingTurnCompletion(
                                        "sess-silent", 0L, Duration.ofSeconds(5)));
        long silentMs = (System.nanoTime() - silentStart) / 1_000_000L;
        assertTrue(silentEx.getMessage().contains("无新事件"), silentEx.getMessage());
        assertTrue(silentMs < 2_000L, "silent took " + silentMs);

        java.util.concurrent.atomic.AtomicLong seq = new java.util.concurrent.atomic.AtomicLong(1);
        long activeStart = System.currentTimeMillis();
        SessionEventLog activeLog = org.mockito.Mockito.mock(SessionEventLog.class);
        org.mockito.Mockito.when(activeLog.list("sess-active", null))
                .thenAnswer(
                        inv -> {
                            long elapsed = System.currentTimeMillis() - activeStart;
                            List<SessionEventDto> events = new ArrayList<>();
                            long n = Math.max(1L, elapsed / 80L);
                            for (long i = 1; i <= n; i++) {
                                events.add(
                                        new SessionEventDto(
                                                "e" + i,
                                                "sess-active",
                                                i,
                                                "agent.delta",
                                                Map.of("text", "tick"),
                                                null,
                                                System.currentTimeMillis()));
                            }
                            if (elapsed > 700L) {
                                events.add(
                                        new SessionEventDto(
                                                "done",
                                                "sess-active",
                                                n + 1,
                                                io.agentscope.builder.web.managed.SessionEventTypes
                                                        .SESSION_STATUS_IDLE,
                                                Map.of(),
                                                null,
                                                System.currentTimeMillis()));
                            }
                            seq.set(n);
                            return events;
                        });
        DataplaneBotTurnBridge active =
                new DataplaneBotTurnBridge(
                        org.mockito.Mockito.mock(DataSessionService.class), activeLog);
        active.setTimeoutProperties(props);
        String reply = active.awaitExistingTurnCompletion("sess-active", 0L, Duration.ofSeconds(5));
        assertTrue(System.currentTimeMillis() - activeStart > 250L);
        assertEquals("", reply);

        long capStart = System.currentTimeMillis();
        SessionEventLog capLog = org.mockito.Mockito.mock(SessionEventLog.class);
        org.mockito.Mockito.when(capLog.list("sess-cap", null))
                .thenAnswer(
                        inv -> {
                            long n = Math.max(1L, (System.currentTimeMillis() - capStart) / 40L);
                            return List.of(
                                    new SessionEventDto(
                                            "e" + n,
                                            "sess-cap",
                                            n,
                                            "agent.delta",
                                            Map.of("text", "tick"),
                                            null,
                                            System.currentTimeMillis()));
                        });
        DelegationTimeoutProperties capProps =
                new DelegationTimeoutProperties(2_000L, 400L, Map.of());
        DataplaneBotTurnBridge cap =
                new DataplaneBotTurnBridge(
                        org.mockito.Mockito.mock(DataSessionService.class), capLog);
        cap.setTimeoutProperties(capProps);
        DataplaneBotTurnBridge.BotTurnTimeoutException capEx =
                assertThrows(
                        DataplaneBotTurnBridge.BotTurnTimeoutException.class,
                        () ->
                                cap.awaitExistingTurnCompletion(
                                        "sess-cap", 0L, Duration.ofMillis(400)));
        assertTrue(capEx.getMessage().contains("绝对上限"), capEx.getMessage());
    }

    @Test
    void legacyStepTimeoutKeyMapsToAbsoluteCap() {
        org.springframework.mock.env.MockEnvironment env =
                new org.springframework.mock.env.MockEnvironment();
        env.setProperty("builder.delegation.step-timeout-ms", "420000");
        DelegationTimeoutProperties props = new DelegationTimeoutProperties(env);
        assertEquals(420_000L, props.stepTimeoutMs());
        assertEquals(600_000L, props.inactivityTimeout().toMillis());
        env.setProperty("builder.delegation.step-absolute-timeout-ms", "3600000");
        DelegationTimeoutProperties overridden = new DelegationTimeoutProperties(env);
        assertEquals(3_600_000L, overridden.stepTimeoutMs());
    }

    @Test
    void collectsNestedMirrorOfAbsoluteSessionPathWrites(@TempDir Path tempDir) throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(
                        (method, path, body) -> "{\"items\":[]}", paths);
        Path root = paths.resolveSessionDataPath("user-1", "sess-mine");
        Files.createDirectories(root);
        Map<String, String> before = handoff.snapshotWorkspace("user-1", "sess-mine");
        Path mirrored =
                root.resolve("sess-mine")
                        .resolve(tempDir.relativize(root))
                        .resolve("sess-mine")
                        .resolve("reports");
        Files.createDirectories(mirrored);
        Files.writeString(mirrored.resolve("smoke_output.txt"), "smoke\n");
        List<String> uploaded =
                handoff.collectAndUploadArtifacts("dlg_m", "step_m", "user-1", "sess-mine", before);
        assertTrue(uploaded.contains("reports/smoke_output.txt"), uploaded.toString());
    }
}
