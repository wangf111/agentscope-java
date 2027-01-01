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
                            Duration.ofSeconds(30));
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
        pollerBad.handleWake(payloadBad);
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
        assertEquals(List.of("usr-real:sess_orig:usr-real"), wakes);
        assertTrue(
                apiCalls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith("PATCH /api/internal/plaza/delegations/dlg_ok")
                                                && c.contains("completed")));
    }
}
