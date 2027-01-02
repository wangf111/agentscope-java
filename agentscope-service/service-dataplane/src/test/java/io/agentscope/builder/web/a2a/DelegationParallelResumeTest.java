package io.agentscope.builder.web.a2a;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.web.contextopt.BotDelegationGuidanceMiddleware;
import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class DelegationParallelResumeTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void batchClaimsAvailableSlotsAndExecutesParallelStepsConcurrently() throws Exception {
        AtomicInteger claimSeq = new AtomicInteger(0);
        CountDownLatch bothStarted = new CountDownLatch(2);
        CountDownLatch releaseWorkers = new CountDownLatch(1);
        CountDownLatch bothDone = new CountDownLatch(2);

        DelegationQueuePoller.ControlPlaneApi fakeApi =
                (method, path, body) -> {
                    if ("POST".equals(method) && path.endsWith("/queue/claim")) {
                        int n = claimSeq.incrementAndGet();
                        if (n <= 2) {
                            return "{\"item\":{\"id\":\"q-"
                                    + n
                                    + "\",\"kind\":\"delegation_step\",\"attempts\":1,\"max_attempts\":3,\"execution_token\":\"tok-"
                                    + n
                                    + "\",\"payload\":{\"delegation_id\":\"dlg-par\",\"step_id\":\"s-"
                                    + n
                                    + "\",\"seq\":"
                                    + n
                                    + "}}}";
                        }
                        return "{\"item\":null}";
                    }
                    if ("GET".equals(method) && path.endsWith("/delegations/dlg-par")) {
                        return "{\"delegation\":{\"id\":\"dlg-par\",\"chainId\":\"dlg-par\",\"userId\":\"u1\",\"originSessionId\":\"orig-1\",\"status\":\"running\","
                                   + "\"steps\":[{\"id\":\"s-1\",\"seq\":1,\"targetBotId\":\"bot-a\",\"targetBotName\":\"BotA\",\"status\":\"queued\",\"taskText\":\"task1\"},"
                                   + "{\"id\":\"s-2\",\"seq\":2,\"targetBotId\":\"bot-b\",\"targetBotName\":\"BotB\",\"status\":\"queued\",\"taskText\":\"task2\"}]}}";
                    }
                    if ("POST".equals(method) && path.endsWith("/ensure-session")) {
                        String sid = path.contains("s-1") ? "scope-1" : "scope-2";
                        return "{\"sessionId\":\"" + sid + "\",\"ownerId\":\"u1\"}";
                    }
                    return "{}";
                };

        A2aBotClientService fakeA2a =
                new A2aBotClientService(null, "http://127.0.0.1:1", "") {
                    @Override
                    public InvocationResult invokeTargetBot(
                            String targetBotId,
                            String ownerId,
                            String scopeSessionId,
                            String originatingUserId,
                            String taskPrompt,
                            Duration timeout) {
                        bothStarted.countDown();
                        try {
                            assertTrue(
                                    releaseWorkers.await(5, TimeUnit.SECONDS),
                                    "Both steps must run concurrently");
                        } catch (InterruptedException e) {
                            Thread.currentThread().interrupt();
                        } finally {
                            bothDone.countDown();
                        }
                        return new InvocationResult("done-" + targetBotId, "t", "c", true);
                    }
                };

        DelegationQueuePoller poller =
                new DelegationQueuePoller(
                        fakeApi,
                        fakeA2a,
                        null,
                        (o, s, u, m) -> {},
                        true,
                        60_000L,
                        120_000L,
                        Duration.ofSeconds(30),
                        4,
                        30_000L);
        assertEquals(4, poller.concurrency());
        poller.start();
        try {
            assertTrue(poller.pollOnce());
            assertTrue(
                    bothStarted.await(5, TimeUnit.SECONDS),
                    "Single pollOnce must batch-claim both parallel steps and start them together");
            releaseWorkers.countDown();
            assertTrue(bothDone.await(5, TimeUnit.SECONDS));
        } finally {
            poller.stop();
        }
    }

    @Test
    void multiStepArtifactsLandUnderStepSubdirsWhileSingleStepKeepsOriginalPath(
            @TempDir Path tempDir) throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        List<Map<String, Object>> uploaded = Collections.synchronizedList(new ArrayList<>());

        DelegationArtifactHandoffService.ControlPlaneApi fakeApi =
                (method, path, body) -> {
                    if ("POST".equals(method) && path.endsWith("/artifacts")) {
                        @SuppressWarnings("unchecked")
                        Map<String, Object> m = (Map<String, Object>) body;
                        @SuppressWarnings("unchecked")
                        List<Map<String, Object>> items =
                                (List<Map<String, Object>>) m.get("items");
                        uploaded.addAll(items);
                        return "{}";
                    }
                    if ("GET".equals(method) && path.endsWith("/artifacts")) {
                        try {
                            return MAPPER.writeValueAsString(Map.of("items", uploaded));
                        } catch (Exception e) {
                            throw new RuntimeException(e);
                        }
                    }
                    return "{}";
                };

        DelegationArtifactHandoffService handoff =
                new DelegationArtifactHandoffService(fakeApi, paths);

        // Multi-step: both child Bots write "report.md" -> land as s1/report.md and s2/report.md
        Path s1Root = paths.resolveSessionDataPath("u1", "sess-s1");
        Path s2Root = paths.resolveSessionDataPath("u1", "sess-s2");
        Files.createDirectories(s1Root);
        Files.createDirectories(s2Root);
        Files.writeString(s1Root.resolve("report.md"), "from step 1");
        Files.writeString(s2Root.resolve("report.md"), "from step 2");

        List<String> up1 =
                handoff.collectAndUploadArtifacts(
                        "dlg-m", "step-1", "u1", "sess-s1", Map.of(), "", "s1");
        List<String> up2 =
                handoff.collectAndUploadArtifacts(
                        "dlg-m", "step-2", "u1", "sess-s2", Map.of(), "", "s2");
        assertEquals(List.of("s1/report.md"), up1);
        assertEquals(List.of("s2/report.md"), up2);

        List<String> landed = handoff.materializeChainArtifacts("dlg-m", "u1", "sess-coord", false);
        assertEquals(List.of("s1/report.md", "s2/report.md"), landed);
        Path coordRoot = paths.resolveSessionDataPath("u1", "sess-coord");
        assertEquals("from step 1", Files.readString(coordRoot.resolve("s1/report.md")));
        assertEquals("from step 2", Files.readString(coordRoot.resolve("s2/report.md")));

        // Single-step: keeps original "report.md" path for 100% backward compatibility
        uploaded.clear();
        Path singleRoot = paths.resolveSessionDataPath("u1", "sess-single");
        Files.createDirectories(singleRoot);
        Files.writeString(singleRoot.resolve("report.md"), "single step");
        List<String> upSingle =
                handoff.collectAndUploadArtifacts(
                        "dlg-s", "step-s", "u1", "sess-single", Map.of(), "", "");
        assertEquals(List.of("report.md"), upSingle);

        // Wake message explicitly notes multi-step s1/s2 isolation
        String wake =
                DelegationQueuePoller.buildWakeMessage(
                        MAPPER.readTree(
                                "{\"id\":\"dlg-m\",\"chainId\":\"dlg-m\",\"roundNo\":1,\"maxRounds\":6,\"steps\":[{\"seq\":1,\"targetBotName\":\"BotA\",\"role\":\"developer\",\"status\":\"completed\",\"outputSummary\":\"[已交付文件]"
                                    + " s1/report.md\"},{\"seq\":2,\"targetBotName\":\"BotB\",\"role\":\"tester\",\"status\":\"completed\",\"outputSummary\":\"[已交付文件]"
                                    + " s2/report.md\"}]}"));
        assertTrue(wake.contains("s1/report.md"));
        assertTrue(wake.contains("s2/report.md"));
        assertTrue(wake.contains("[s1]"));
        assertTrue(wake.contains("[s2]"));
    }

    @Test
    void heartbeatRenewAndGracefulShutdownReleaseInFlightLease() throws Exception {
        List<String> calls = new CopyOnWriteArrayList<>();
        CountDownLatch inStep = new CountDownLatch(1);
        CountDownLatch allowFinish = new CountDownLatch(1);

        DelegationQueuePoller.ControlPlaneApi fakeApi =
                (method, path, body) -> {
                    calls.add(method + " " + path + " " + String.valueOf(body));
                    if ("GET".equals(method) && path.endsWith("/delegations/dlg-hb")) {
                        return "{\"delegation\":{\"id\":\"dlg-hb\",\"chainId\":\"dlg-hb\",\"userId\":\"u1\",\"originSessionId\":\"orig-1\",\"status\":\"running\","
                                   + "\"steps\":[{\"id\":\"st-hb\",\"seq\":1,\"targetBotId\":\"bot-a\",\"status\":\"queued\",\"taskText\":\"work\"}]}}";
                    }
                    if ("POST".equals(method) && path.endsWith("/ensure-session")) {
                        return "{\"sessionId\":\"scope-hb\",\"ownerId\":\"u1\"}";
                    }
                    return "{}";
                };

        A2aBotClientService fakeA2a =
                new A2aBotClientService(null, "http://127.0.0.1:1", "") {
                    @Override
                    public InvocationResult invokeTargetBot(
                            String targetBotId,
                            String ownerId,
                            String scopeSessionId,
                            String originatingUserId,
                            String taskPrompt,
                            Duration timeout) {
                        inStep.countDown();
                        try {
                            allowFinish.await(5, TimeUnit.SECONDS);
                        } catch (InterruptedException e) {
                            Thread.currentThread().interrupt();
                        }
                        return new InvocationResult("ok", "t", "c", true);
                    }
                };

        DelegationQueuePoller poller =
                new DelegationQueuePoller(
                        fakeApi,
                        fakeA2a,
                        null,
                        (o, s, u, m) -> {},
                        false,
                        1000L,
                        90_000L,
                        Duration.ofSeconds(30),
                        8,
                        30_000L);

        Thread worker =
                new Thread(
                        () -> {
                            try {
                                poller.processQueueItem(
                                        MAPPER.readTree(
                                                "{\"id\":\"q-hb\",\"kind\":\"delegation_step\",\"attempts\":1,\"max_attempts\":3,\"execution_token\":\"tok-hb\",\"payload\":{\"delegation_id\":\"dlg-hb\",\"step_id\":\"st-hb\"}}"));
                            } catch (Exception ignored) {
                            }
                        });
        worker.start();
        assertTrue(inStep.await(5, TimeUnit.SECONDS));

        poller.renewInFlightLeases();
        poller.releaseInFlightOnShutdown();
        allowFinish.countDown();
        worker.join(5000);

        assertTrue(
                calls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith("POST /api/internal/plaza/queue/q-hb/renew")
                                                && c.contains("execution_token=tok-hb")
                                                && c.contains("lease_ms=90000")),
                "Heartbeat must renew in-flight lease with execution_token: " + calls);
        assertTrue(
                calls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith("POST /api/internal/plaza/queue/q-hb/retry")
                                                && c.contains("dataplane_graceful_shutdown")
                                                && c.contains("execution_token=tok-hb")),
                "Graceful shutdown must release in-flight lease immediately: " + calls);
    }

    @Test
    void boundedAutoResumeUsesCheckpointPromptAlongOriginalScopeSession() throws Exception {
        List<String> calls = new CopyOnWriteArrayList<>();
        AtomicReference<String> capturedPrompt = new AtomicReference<>("");
        AtomicReference<String> capturedScope = new AtomicReference<>("");
        AtomicInteger invokeCount = new AtomicInteger(0);

        DelegationQueuePoller.ControlPlaneApi fakeApi =
                (method, path, body) -> {
                    calls.add(method + " " + path + " " + String.valueOf(body));
                    if ("GET".equals(method) && path.endsWith("/delegations/dlg-res")) {
                        String existingScope = invokeCount.get() == 0 ? "" : "scope-persisted-1";
                        String st = invokeCount.get() == 0 ? "queued" : "interrupted";
                        return "{\"delegation\":{\"id\":\"dlg-res\",\"chainId\":\"dlg-res\",\"userId\":\"u1\",\"originSessionId\":\"orig-1\",\"status\":\"running\","
                                   + "\"steps\":[{\"id\":\"st-res\",\"seq\":1,\"targetBotId\":\"bot-a\",\"status\":\""
                                + st
                                + "\",\"scopeSessionId\":\""
                                + existingScope
                                + "\",\"taskText\":\"生成完整报告\"}]}}";
                    }
                    if ("POST".equals(method) && path.endsWith("/ensure-session")) {
                        return "{\"sessionId\":\"scope-persisted-1\",\"ownerId\":\"u1\"}";
                    }
                    return "{}";
                };

        A2aBotClientService fakeA2a =
                new A2aBotClientService(null, "http://127.0.0.1:1", "") {
                    @Override
                    public InvocationResult invokeTargetBot(
                            String targetBotId,
                            String ownerId,
                            String scopeSessionId,
                            String originatingUserId,
                            String taskPrompt,
                            Duration timeout) {
                        capturedScope.set(scopeSessionId);
                        capturedPrompt.set(taskPrompt);
                        if (invokeCount.incrementAndGet() == 1) {
                            throw new DataplaneBotTurnBridge.BotTurnTimeoutException("子 Bot 执行超时");
                        }
                        return new InvocationResult("续跑已完成", "t2", "c2", true);
                    }
                };

        DelegationQueuePoller poller =
                new DelegationQueuePoller(
                        fakeApi,
                        fakeA2a,
                        null,
                        (o, s, u, m) -> {},
                        false,
                        1000L,
                        120_000L,
                        Duration.ofSeconds(30));

        // Attempt 1/3 hits timeout -> step marked interrupted, queue retried (no wake yet).
        poller.processQueueItem(
                MAPPER.readTree(
                        "{\"id\":\"q-res\",\"kind\":\"delegation_step\",\"attempts\":1,\"max_attempts\":3,\"execution_token\":\"tok-1\",\"payload\":{\"delegation_id\":\"dlg-res\",\"step_id\":\"st-res\"}}"));
        assertTrue(
                calls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith(
                                                        "PATCH"
                                                            + " /api/internal/plaza/delegation-steps/st-res")
                                                && c.contains("status=interrupted")));
        assertTrue(
                calls.stream()
                        .anyMatch(c -> c.startsWith("POST /api/internal/plaza/queue/q-res/retry")));
        assertFalse(
                calls.stream().anyMatch(c -> c.contains("/maybe-wake")),
                "Should not wake coordinator while automatic resume attempts remain");

        // Attempt 2/3 resumes along original scope_session_id with checkpoint-resume prompt.
        poller.processQueueItem(
                MAPPER.readTree(
                        "{\"id\":\"q-res\",\"kind\":\"delegation_step\",\"attempts\":2,\"max_attempts\":3,\"execution_token\":\"tok-2\",\"payload\":{\"delegation_id\":\"dlg-res\",\"step_id\":\"st-res\"}}"));
        assertEquals("scope-persisted-1", capturedScope.get());
        assertTrue(
                capturedPrompt.get().contains("[断点续跑]"),
                "Resumed step must receive checkpoint-resume prompt, got: " + capturedPrompt.get());
        assertTrue(
                capturedPrompt.get().contains("不要重复已完成的工作"),
                "Resume prompt must instruct not to redo completed work");
        assertTrue(
                calls.stream()
                        .anyMatch(
                                c ->
                                        c.startsWith(
                                                        "PATCH"
                                                            + " /api/internal/plaza/delegation-steps/st-res")
                                                && c.contains("status=completed")));
        assertTrue(
                calls.stream().anyMatch(c -> c.contains("/maybe-wake")),
                "Completed resumed step must trigger maybe-wake");
    }

    @Test
    void guidanceEncouragesBatchParallelTasksJson() {
        assertTrue(BotDelegationGuidanceMiddleware.GUIDANCE.contains("tasks_json"));
        assertTrue(BotDelegationGuidanceMiddleware.GUIDANCE.contains("s1/"));
    }
}
