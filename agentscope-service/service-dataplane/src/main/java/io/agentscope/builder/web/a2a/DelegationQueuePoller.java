package io.agentscope.builder.web.a2a;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.control.ControlPlaneClient;
import jakarta.annotation.PostConstruct;
import jakarta.annotation.PreDestroy;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Backend delegation queue executor in dataplane. Periodically claims {@code delegation_step} and
 * {@code delegation_wake} items from control plane's atomic {@code POST
 * /api/internal/plaza/queue/claim} API (safe across multiple dataplane instances via advisory lock
 * + lease), invokes target Bots via {@link A2aBotClientService}, hands off workspace artifacts via
 * {@link DelegationArtifactHandoffService}, and wakes the originating session strictly as the
 * recorded originating user.
 */
@Component
public class DelegationQueuePoller {

    private static final Logger log = LoggerFactory.getLogger(DelegationQueuePoller.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    public static final String WAKE_PREFIX = "[DELEGATION_WAKE]";

    @FunctionalInterface
    interface ControlPlaneApi {
        String call(String method, String path, Object body);
    }

    @FunctionalInterface
    interface WakeSender {
        void sendWake(
                String ownerId, String originSessionId, String originatingUserId, String message);
    }

    private final ControlPlaneApi api;
    private final A2aBotClientService a2aClient;
    private final DelegationArtifactHandoffService artifactHandoff;
    private final WakeSender wakeSender;
    private final boolean enabled;
    private final long pollIntervalMs;
    private final long leaseMs;
    private final Duration stepTimeout;

    private final AtomicBoolean running = new AtomicBoolean(false);
    private ScheduledExecutorService scheduler;
    private ExecutorService workerPool;

    @Autowired
    public DelegationQueuePoller(
            ControlPlaneClient controlPlaneClient,
            A2aBotClientService a2aClient,
            DelegationArtifactHandoffService artifactHandoff,
            DataplaneBotTurnBridge turnBridge,
            @Value("${builder.delegation.poller.enabled:true}") boolean enabled,
            @Value("${builder.delegation.poller.interval-ms:1000}") long pollIntervalMs,
            @Value("${builder.delegation.step-timeout-ms:180000}") long stepTimeoutMs) {
        this(
                controlPlaneClient == null ? null : controlPlaneClient::callDelegationApi,
                a2aClient,
                artifactHandoff,
                turnBridge::triggerTurnAsync,
                enabled && controlPlaneClient != null,
                Math.max(200L, pollIntervalMs),
                Math.max(60_000L, stepTimeoutMs + 30_000L),
                Duration.ofMillis(Math.max(10_000L, stepTimeoutMs)));
    }

    DelegationQueuePoller(
            ControlPlaneApi api,
            A2aBotClientService a2aClient,
            DelegationArtifactHandoffService artifactHandoff,
            WakeSender wakeSender,
            boolean enabled,
            long pollIntervalMs,
            long leaseMs,
            Duration stepTimeout) {
        this.api = api;
        this.a2aClient = a2aClient;
        this.artifactHandoff = artifactHandoff;
        this.wakeSender = wakeSender;
        this.enabled = enabled;
        this.pollIntervalMs = pollIntervalMs;
        this.leaseMs = leaseMs;
        this.stepTimeout = stepTimeout;
    }

    @PostConstruct
    public void start() {
        if (!enabled || api == null) {
            return;
        }
        if (!running.compareAndSet(false, true)) {
            return;
        }
        this.workerPool = Executors.newFixedThreadPool(4);
        this.scheduler = Executors.newSingleThreadScheduledExecutor();
        this.scheduler.scheduleWithFixedDelay(
                this::pollOnceSafe, pollIntervalMs, pollIntervalMs, TimeUnit.MILLISECONDS);
        log.info("DelegationQueuePoller started (intervalMs={})", pollIntervalMs);
    }

    @PreDestroy
    public void stop() {
        running.set(false);
        if (scheduler != null) {
            scheduler.shutdownNow();
        }
        if (workerPool != null) {
            workerPool.shutdownNow();
        }
    }

    private void pollOnceSafe() {
        if (!running.get()) return;
        try {
            pollOnce();
        } catch (Exception ex) {
            log.debug("DelegationQueuePoller poll tick error: {}", ex.getMessage());
        }
    }

    /** Claims at most one queue item and dispatches it if it is a delegation item. */
    public boolean pollOnce() {
        if (api == null) return false;
        String raw =
                api.call("POST", "/api/internal/plaza/queue/claim", Map.of("lease_ms", leaseMs));
        if (raw == null || raw.isBlank()) return false;
        try {
            JsonNode root = MAPPER.readTree(raw);
            JsonNode item = root.get("item");
            if (item == null || item.isNull()) return false;
            String kind = item.path("kind").asText("");
            if (!"delegation_step".equals(kind) && !"delegation_wake".equals(kind)) {
                // Release non-delegation items back to pending immediately.
                String qid = item.path("id").asText("");
                if (!qid.isBlank()) {
                    api.call(
                            "POST",
                            "/api/internal/plaza/queue/" + qid + "/retry",
                            Map.of("delay_ms", 2000, "error", "not_delegation_item"));
                }
                return false;
            }
            if (workerPool != null) {
                workerPool.submit(() -> processQueueItem(item));
            } else {
                processQueueItem(item);
            }
            return true;
        } catch (Exception ex) {
            log.warn("Failed to parse claimed queue item: {}", ex.getMessage());
            return false;
        }
    }

    void processQueueItem(JsonNode item) {
        String qid = item.path("id").asText("");
        String kind = item.path("kind").asText("");
        JsonNode payload = item.path("payload");
        try {
            if ("delegation_step".equals(kind)) {
                handleStep(payload);
            } else if ("delegation_wake".equals(kind)) {
                handleWake(payload);
            }
            if (!qid.isBlank()) {
                api.call("POST", "/api/internal/plaza/queue/" + qid + "/complete", Map.of());
            }
        } catch (RetryableBusyException busy) {
            if (!qid.isBlank()) {
                api.call(
                        "POST",
                        "/api/internal/plaza/queue/" + qid + "/retry",
                        Map.of("delay_ms", 3000, "error", busy.getMessage()));
            }
        } catch (Exception ex) {
            log.warn("Delegation queue item {} ({}) failed: {}", qid, kind, ex.getMessage());
            if (!qid.isBlank()) {
                api.call(
                        "POST",
                        "/api/internal/plaza/queue/" + qid + "/retry",
                        Map.of(
                                "delay_ms",
                                5000,
                                "error",
                                ex.getMessage() == null ? "error" : ex.getMessage()));
            }
        }
    }

    void handleStep(JsonNode payload) {
        String delegationId = payload.path("delegation_id").asText("").trim();
        String stepId = payload.path("step_id").asText("").trim();
        if (delegationId.isBlank() || stepId.isBlank()) return;

        JsonNode deleg = loadDelegation(delegationId);
        if (deleg == null) return;
        if (deleg.path("cancelRequested").asBoolean(false)
                || "cancelled".equals(deleg.path("status").asText(""))) {
            patchStep(stepId, Map.of("status", "cancelled", "markEnded", true));
            return;
        }

        String originatingUserId = deleg.path("userId").asText("").trim();
        String originSessionId = deleg.path("originSessionId").asText("").trim();
        String chainId = deleg.path("chainId").asText(delegationId).trim();
        if (originatingUserId.isBlank() || originSessionId.isBlank()) {
            failDelegation(delegationId, stepId, "派活记录缺少发起用户或原会话信息，后台派活已终止");
            return;
        }

        JsonNode step = findStep(deleg, stepId);
        if (step == null) return;
        String stepStatus = step.path("status").asText("");
        if ("completed".equals(stepStatus)
                || "failed".equals(stepStatus)
                || "cancelled".equals(stepStatus)) {
            api.call(
                    "POST",
                    "/api/internal/plaza/delegations/" + delegationId + "/maybe-wake",
                    Map.of());
            return;
        }

        String targetBotId = step.path("targetBotId").asText("").trim();
        String taskText = step.path("taskText").asText("").trim();

        // Ensure scoped runtime session for target Bot (also verifies target-Bot visibility for
        // originatingUserId).
        String sessRaw =
                api.call(
                        "POST",
                        "/api/internal/plaza/delegation-steps/" + stepId + "/ensure-session",
                        Map.of());
        JsonNode sessNode = parseJson(sessRaw);
        String scopeSessionId = sessNode.path("sessionId").asText("").trim();
        String sessionOwnerId = sessNode.path("ownerId").asText(originatingUserId).trim();
        if (scopeSessionId.isBlank()) {
            String err = sessNode.path("error").asText("无法创建子 Bot 会话或目标 Bot 不可见");
            patchStep(stepId, Map.of("status", "failed", "errorMessage", err, "markEnded", true));
            api.call(
                    "POST",
                    "/api/internal/plaza/delegations/" + delegationId + "/maybe-wake",
                    Map.of());
            return;
        }

        patchStep(
                stepId,
                Map.of("status", "running", "scopeSessionId", scopeSessionId, "markStarted", true));

        // Item C: Materialize prior chain artifacts into this Bot's scope workspace before turn.
        List<String> delivered =
                artifactHandoff != null
                        ? artifactHandoff.materializeChainArtifacts(
                                chainId, sessionOwnerId, scopeSessionId)
                        : List.of();
        Map<String, String> beforeSnap =
                artifactHandoff != null
                        ? artifactHandoff.snapshotWorkspace(sessionOwnerId, scopeSessionId)
                        : Map.of();

        String effectivePrompt = taskText;
        if (!delivered.isEmpty()) {
            StringBuilder sb = new StringBuilder(taskText);
            sb.append("\n\n[交接文件] 上一环节协作 Bot 交付的以下文件已写入你的当前工作区，可直接读取或运行：\n");
            for (String p : delivered) {
                sb.append("- ").append(p).append("\n");
            }
            effectivePrompt = sb.toString();
        }

        long started = System.currentTimeMillis();
        String reply = "";
        String a2aTaskId = "";
        String a2aContextId = "";
        String failed = "";
        try {
            A2aBotClientService.InvocationResult res =
                    a2aClient.invokeTargetBot(
                            targetBotId,
                            sessionOwnerId,
                            scopeSessionId,
                            originatingUserId,
                            effectivePrompt,
                            stepTimeout);
            reply = res.replyText() == null ? "" : res.replyText();
            a2aTaskId = res.a2aTaskId() == null ? "" : res.a2aTaskId();
            a2aContextId = res.a2aContextId() == null ? "" : res.a2aContextId();
        } catch (Exception ex) {
            failed =
                    ex.getMessage() == null || ex.getMessage().isBlank()
                            ? "子 Bot 执行失败"
                            : ex.getMessage();
        }
        long durationMs = System.currentTimeMillis() - started;

        // Item C: Collect newly created/modified deliverables and upload to
        // cp.bot_delegation_artifacts.
        List<String> uploaded =
                artifactHandoff != null
                        ? artifactHandoff.collectAndUploadArtifacts(
                                delegationId, stepId, sessionOwnerId, scopeSessionId, beforeSnap)
                        : List.of();

        String summary = summarize(reply, 1200);
        if (!uploaded.isEmpty()) {
            summary =
                    (summary.isBlank() ? "" : summary + "\n")
                            + "[已交付文件] "
                            + String.join(", ", uploaded);
        }

        Map<String, Object> patch = new LinkedHashMap<>();
        patch.put("status", failed.isBlank() ? "completed" : "failed");
        patch.put("scopeSessionId", scopeSessionId);
        patch.put("outputSummary", summary);
        patch.put("errorMessage", failed);
        patch.put("durationMs", durationMs);
        if (!a2aTaskId.isBlank()) patch.put("a2aTaskId", a2aTaskId);
        if (!a2aContextId.isBlank()) patch.put("a2aContextId", a2aContextId);
        patch.put("markEnded", true);
        patchStep(stepId, patch);

        api.call(
                "POST",
                "/api/internal/plaza/delegations/" + delegationId + "/maybe-wake",
                Map.of());
    }

    void handleWake(JsonNode payload) {
        String delegationId = payload.path("delegation_id").asText("").trim();
        if (delegationId.isBlank()) return;

        JsonNode deleg = loadDelegation(delegationId);
        if (deleg == null) return;
        if (deleg.path("cancelRequested").asBoolean(false)
                || "cancelled".equals(deleg.path("status").asText(""))) {
            api.call(
                    "PATCH",
                    "/api/internal/plaza/delegations/" + delegationId,
                    Map.of("wakeState", "skipped"));
            return;
        }
        if ("done".equals(deleg.path("wakeState").asText(""))) {
            return;
        }

        // Ruling #2: strictly use recorded originating userId and originSessionId; never guess.
        String originatingUserId = deleg.path("userId").asText("").trim();
        String originSessionId = deleg.path("originSessionId").asText("").trim();
        if (originatingUserId.isBlank() || originSessionId.isBlank()) {
            failDelegation(delegationId, "", "派活记录缺少发起用户或原会话信息，无法唤醒原会话");
            return;
        }

        String wakeMessage = buildWakeMessage(deleg);
        try {
            wakeSender.sendWake(originatingUserId, originSessionId, originatingUserId, wakeMessage);
        } catch (Exception ex) {
            String msg = String.valueOf(ex.getMessage());
            if (msg.contains("409")
                    || msg.toLowerCase().contains("busy")
                    || msg.toLowerCase().contains("conflict")) {
                throw new RetryableBusyException("origin session is busy: " + originSessionId);
            }
            throw ex;
        }

        api.call(
                "PATCH",
                "/api/internal/plaza/delegations/" + delegationId,
                Map.of("status", "completed", "wakeState", "done", "completed", true));
    }

    static String buildWakeMessage(JsonNode deleg) {
        StringBuilder sb = new StringBuilder();
        sb.append(WAKE_PREFIX).append("\n");
        sb.append("chainId=")
                .append(deleg.path("chainId").asText(""))
                .append(" round=")
                .append(deleg.path("roundNo").asInt(1))
                .append("/")
                .append(deleg.path("maxRounds").asInt(6))
                .append(" delegationId=")
                .append(deleg.path("id").asText(""))
                .append("\n");
        sb.append(
                "以下是 A2A 后台协作结果。请决定继续使用原 chainId 接力派给下一环节协作"
                        + " Bot，或直接给用户一条简洁可用的最终结论。不要向用户展示本段内部标记。\n");
        JsonNode steps = deleg.path("steps");
        if (steps.isArray()) {
            for (JsonNode st : steps) {
                String name = st.path("targetBotName").asText(st.path("targetBotId").asText(""));
                sb.append("- ")
                        .append(name)
                        .append(" [")
                        .append(st.path("role").asText("executor"))
                        .append("] 状态=")
                        .append(st.path("status").asText(""))
                        .append(" 耗时=")
                        .append(st.path("durationMs").asLong(0))
                        .append("ms\n");
                String out = st.path("outputSummary").asText("").trim();
                if (!out.isEmpty()) sb.append(out).append("\n");
                String err = st.path("errorMessage").asText("").trim();
                if (!err.isEmpty()) sb.append("错误：").append(err).append("\n");
            }
        }
        return sb.toString().trim();
    }

    private void failDelegation(String delegationId, String stepId, String reason) {
        if (stepId != null && !stepId.isBlank()) {
            patchStep(
                    stepId, Map.of("status", "failed", "errorMessage", reason, "markEnded", true));
        }
        api.call(
                "PATCH",
                "/api/internal/plaza/delegations/" + delegationId,
                Map.of(
                        "status",
                        "failed",
                        "errorMessage",
                        reason,
                        "wakeState",
                        "skipped",
                        "completed",
                        true));
    }

    private JsonNode loadDelegation(String delegationId) {
        String raw = api.call("GET", "/api/internal/plaza/delegations/" + delegationId, null);
        JsonNode root = parseJson(raw);
        JsonNode d = root.get("delegation");
        return d == null || d.isNull() ? null : d;
    }

    private static JsonNode findStep(JsonNode deleg, String stepId) {
        JsonNode steps = deleg.path("steps");
        if (!steps.isArray()) return null;
        for (JsonNode st : steps) {
            if (stepId.equals(st.path("id").asText(""))) return st;
        }
        return null;
    }

    private void patchStep(String stepId, Map<String, Object> body) {
        api.call("PATCH", "/api/internal/plaza/delegation-steps/" + stepId, body);
    }

    private static JsonNode parseJson(String raw) {
        if (raw == null || raw.isBlank()) return MAPPER.createObjectNode();
        try {
            return MAPPER.readTree(raw);
        } catch (Exception ex) {
            return MAPPER.createObjectNode();
        }
    }

    private static String summarize(String text, int max) {
        String v = text == null ? "" : text.trim();
        if (v.length() <= max) return v;
        return v.substring(0, max - 1) + "…";
    }

    static final class RetryableBusyException extends RuntimeException {
        RetryableBusyException(String message) {
            super(message);
        }
    }
}
