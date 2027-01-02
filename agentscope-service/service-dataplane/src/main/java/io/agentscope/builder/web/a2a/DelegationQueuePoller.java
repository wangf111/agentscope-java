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
 * {@link DelegationArtifactHandoffService}, and wakes the originating session strictly after
 * verifying originating-user access via control plane's {@code authorize-wake} API.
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
            DelegationTimeoutProperties timeoutProperties) {
        this(
                controlPlaneClient == null ? null : controlPlaneClient::callDelegationApi,
                a2aClient,
                artifactHandoff,
                turnBridge::triggerTurnAsync,
                enabled && controlPlaneClient != null,
                Math.max(200L, pollIntervalMs),
                timeoutProperties.leaseMs(),
                timeoutProperties.stepTimeout());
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
        this.stepTimeout = DelegationTimeoutProperties.resolveOrDefault(stepTimeout);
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
        } catch (NonRetryableDelegationException fatal) {
            log.warn(
                    "Delegation queue item {} ({}) dead-lettered (non-retryable): {}",
                    qid,
                    kind,
                    fatal.getMessage());
            if (!qid.isBlank()) {
                api.call(
                        "POST",
                        "/api/internal/plaza/queue/" + qid + "/dead-letter",
                        Map.of("error", fatal.getMessage() == null ? "fatal" : fatal.getMessage()));
            }
        } catch (RetryableBusyException busy) {
            if (!qid.isBlank()) {
                api.call(
                        "POST",
                        "/api/internal/plaza/queue/" + qid + "/retry",
                        Map.of("delay_ms", 3000, "busy", true, "error", busy.getMessage()));
            }
        } catch (Exception ex) {
            String errMsg =
                    ex.getMessage() == null ? ex.getClass().getSimpleName() : ex.getMessage();
            log.warn("Delegation queue item {} ({}) failed: {}", qid, kind, errMsg);
            if (!qid.isBlank()) {
                String retryRaw =
                        api.call(
                                "POST",
                                "/api/internal/plaza/queue/" + qid + "/retry",
                                Map.of("delay_ms", 5000, "error", errMsg));
                JsonNode retryNode = parseJson(retryRaw);
                if ("dead_letter".equals(retryNode.path("status").asText(""))) {
                    String delegId = payload.path("delegation_id").asText("").trim();
                    String stepId = payload.path("step_id").asText("").trim();
                    if (!delegId.isBlank()) {
                        failDelegation(
                                delegId,
                                "delegation_step".equals(kind) ? stepId : "",
                                "队列重试次数已达上限，任务已终止：" + errMsg);
                    }
                }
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

        List<String> delivered =
                artifactHandoff != null
                        ? artifactHandoff.materializeChainArtifacts(
                                chainId, sessionOwnerId, scopeSessionId)
                        : List.of();
        Map<String, String> beforeSnap =
                artifactHandoff != null
                        ? artifactHandoff.snapshotWorkspace(
                                sessionOwnerId, scopeSessionId, targetBotId)
                        : Map.of();

        String effectivePrompt = buildStepPrompt(taskText, delivered);
        long startMs = System.currentTimeMillis();
        String reply = "";
        String failed = "";
        String a2aTaskId = "";
        String a2aContextId = "";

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
            if (A2aBotClientService.looksLikeTurnFailureText(reply)) {
                failed = reply;
            }
            a2aTaskId = res.a2aTaskId() == null ? "" : res.a2aTaskId();
            a2aContextId = res.a2aContextId() == null ? "" : res.a2aContextId();
        } catch (Exception ex) {
            failed = ex.getMessage() == null ? ex.getClass().getSimpleName() : ex.getMessage();
        }

        long durationMs = Math.max(1L, System.currentTimeMillis() - startMs);
        List<String> produced =
                artifactHandoff != null
                        ? artifactHandoff.collectAndUploadArtifacts(
                                delegationId,
                                stepId,
                                sessionOwnerId,
                                scopeSessionId,
                                beforeSnap,
                                targetBotId)
                        : List.of();

        String summary = reply;
        if (!produced.isEmpty()) {
            String note = "\n[已交付文件] " + String.join(", ", produced);
            summary = summary.isBlank() ? note.trim() : summary + note;
        }
        if (summary.length() > 3500) {
            summary = summary.substring(0, 3500) + "...";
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
            String err = "派活记录缺少发起用户或原会话信息，无法唤醒原会话";
            failDelegation(delegationId, "", err);
            throw new NonRetryableDelegationException(err);
        }

        // Verify originating user actually has access to originSessionId (supports both direct
        // user-owned sessions and namespace-owned plaza sessions without loosening security).
        String authRaw =
                api.call(
                        "POST",
                        "/api/internal/plaza/delegations/" + delegationId + "/authorize-wake",
                        Map.of());
        JsonNode authNode = parseJson(authRaw);
        boolean authorized = authNode.path("authorized").asBoolean(false);
        String verifiedSessionOwner = authNode.path("sessionOwnerId").asText("").trim();
        if (!authorized || verifiedSessionOwner.isBlank()) {
            String err = authNode.path("error").asText("发起用户无权访问原会话，拒绝唤醒");
            failDelegation(delegationId, "", err);
            throw new NonRetryableDelegationException(err);
        }

        String chainId = deleg.path("chainId").asText(delegationId).trim();
        if (artifactHandoff != null && !chainId.isBlank()) {
            artifactHandoff.materializeChainArtifacts(
                    chainId, verifiedSessionOwner, originSessionId, false);
        }

        String wakeMessage = buildWakeMessage(deleg);
        try {
            wakeSender.sendWake(
                    verifiedSessionOwner, originSessionId, originatingUserId, wakeMessage);
        } catch (Exception ex) {
            String msg = String.valueOf(ex.getMessage());
            if (msg.contains("409")
                    || msg.toLowerCase().contains("busy")
                    || msg.toLowerCase().contains("conflict")) {
                throw new RetryableBusyException("origin session is busy: " + originSessionId);
            }
            if (msg.contains("403")
                    || msg.contains("404")
                    || msg.contains("Session access denied")) {
                failDelegation(delegationId, "", "唤醒原会话被拒绝：" + msg);
                throw new NonRetryableDelegationException(msg);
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
                        + " Bot，或直接给用户一条简洁可用的最终结论。不要向用户展示本段内部标记。"
                        + "若摘要列出已交付文件，它们已交接到你的当前会话工作区，请用 read_file 或 list_files 按相对路径读取。\n");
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
                String err = st.path("errorMessage").asText("").trim();
                if (!out.isBlank()) sb.append("  输出摘要: ").append(out).append("\n");
                if (!err.isBlank()) sb.append("  错误: ").append(err).append("\n");
            }
        }
        return sb.toString().trim();
    }

    static String buildStepPrompt(String taskText, List<String> deliveredFiles) {
        String deliverableHint =
                "\n\n[交付文件要求] 请把本任务产出的交付文件用相对路径写在当前会话工作区（文件工具的相对路径即位于该工作区），"
                        + "保留子目录结构；任务结束前确认交付文件位于当前会话工作区。系统会自动把这些文件交接给派活方。";
        if (deliveredFiles == null || deliveredFiles.isEmpty()) {
            return taskText + deliverableHint;
        }
        return taskText
                + deliverableHint
                + "\n\n[前序协作 Bot 已交付到当前工作区的文件] "
                + String.join(", ", deliveredFiles)
                + "\n请用 read_file 或 list_files 按上述相对路径读取，并基于这些文件开展工作。";
    }

    private JsonNode loadDelegation(String delegationId) {
        String raw = api.call("GET", "/api/internal/plaza/delegations/" + delegationId, null);
        JsonNode root = parseJson(raw);
        JsonNode d = root.get("delegation");
        return d == null || d.isNull() ? null : d;
    }

    private static JsonNode findStep(JsonNode deleg, String stepId) {
        JsonNode steps = deleg.get("steps");
        if (steps == null || !steps.isArray()) return null;
        for (JsonNode st : steps) {
            if (stepId.equals(st.path("id").asText(""))) return st;
        }
        return null;
    }

    private void patchStep(String stepId, Map<String, Object> body) {
        api.call("PATCH", "/api/internal/plaza/delegation-steps/" + stepId, body);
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
                        "wakeState",
                        "failed",
                        "errorMessage",
                        reason,
                        "completed",
                        true));
    }

    private static JsonNode parseJson(String raw) {
        if (raw == null || raw.isBlank()) return MAPPER.createObjectNode();
        try {
            return MAPPER.readTree(raw);
        } catch (Exception ex) {
            return MAPPER.createObjectNode();
        }
    }

    static final class RetryableBusyException extends RuntimeException {
        RetryableBusyException(String message) {
            super(message);
        }
    }

    static final class NonRetryableDelegationException extends RuntimeException {
        NonRetryableDelegationException(String message) {
            super(message);
        }
    }
}
