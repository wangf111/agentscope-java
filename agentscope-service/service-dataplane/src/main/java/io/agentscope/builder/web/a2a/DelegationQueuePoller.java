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
import java.util.concurrent.ConcurrentHashMap;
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
 * Backend delegation queue executor in dataplane. Periodically batch-claims {@code delegation_step}
 * and {@code delegation_wake} items from control plane's atomic {@code POST
 * /api/internal/plaza/queue/claim} API (safe across multiple dataplane instances via advisory lock
 * + short renewable lease + heartbeat), invokes target Bots via {@link A2aBotClientService}, hands
 * off workspace artifacts via {@link DelegationArtifactHandoffService} (isolating multi-step
 * deliverables under {@code s<seq>/}), supports bounded checkpoint resume along the original {@code
 * scope_session_id}, and wakes the originating session strictly after verifying originating-user
 * access via control plane's {@code authorize-wake} API.
 */
@Component
public class DelegationQueuePoller {

    private static final Logger log = LoggerFactory.getLogger(DelegationQueuePoller.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    public static final String WAKE_PREFIX = "[DELEGATION_WAKE]";
    public static final int DEFAULT_CONCURRENCY = 8;
    public static final long DEFAULT_HEARTBEAT_LEASE_MS = 120_000L;
    public static final long DEFAULT_HEARTBEAT_INTERVAL_MS = 30_000L;
    private static final long ORPHAN_SWEEP_INTERVAL_MS = 60_000L;

    @FunctionalInterface
    interface ControlPlaneApi {
        String call(String method, String path, Object body);
    }

    @FunctionalInterface
    interface WakeSender {
        void sendWake(
                String ownerId, String originSessionId, String originatingUserId, String message);
    }

    private record InFlightItem(
            String queueId,
            String executionToken,
            String kind,
            String delegationId,
            String stepId) {}

    private final ControlPlaneApi api;
    private final A2aBotClientService a2aClient;
    private final DelegationArtifactHandoffService artifactHandoff;
    private final WakeSender wakeSender;
    private final boolean enabled;
    private final long pollIntervalMs;
    private final long leaseMs;
    private final long heartbeatIntervalMs;
    private final int concurrency;
    private final Duration stepTimeout;

    private final AtomicBoolean running = new AtomicBoolean(false);
    private final ConcurrentHashMap<String, InFlightItem> inFlight = new ConcurrentHashMap<>();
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
            @Value(
                            "${builder.delegation.poller.concurrency:${BUILDER_DELEGATION_POLLER_CONCURRENCY:8}}")
                    int concurrency,
            @Value(
                            "${builder.delegation.poller.lease-ms:${BUILDER_DELEGATION_POLLER_LEASE_MS:120000}}")
                    long pollerLeaseMs,
            @Value(
                            "${builder.delegation.poller.heartbeat-interval-ms:${BUILDER_DELEGATION_POLLER_HEARTBEAT_INTERVAL_MS:30000}}")
                    long heartbeatIntervalMs,
            DelegationTimeoutProperties timeoutProperties) {
        this(
                controlPlaneClient == null ? null : controlPlaneClient::callDelegationApi,
                a2aClient,
                artifactHandoff,
                turnBridge::triggerTurnAsync,
                enabled && controlPlaneClient != null,
                Math.max(200L, pollIntervalMs),
                Math.max(15_000L, pollerLeaseMs),
                timeoutProperties.stepTimeout(),
                clampConcurrency(concurrency),
                resolveHeartbeatInterval(pollerLeaseMs, heartbeatIntervalMs));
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
        this(
                api,
                a2aClient,
                artifactHandoff,
                wakeSender,
                enabled,
                pollIntervalMs,
                leaseMs,
                stepTimeout,
                DEFAULT_CONCURRENCY,
                resolveHeartbeatInterval(leaseMs, DEFAULT_HEARTBEAT_INTERVAL_MS));
    }

    DelegationQueuePoller(
            ControlPlaneApi api,
            A2aBotClientService a2aClient,
            DelegationArtifactHandoffService artifactHandoff,
            WakeSender wakeSender,
            boolean enabled,
            long pollIntervalMs,
            long leaseMs,
            Duration stepTimeout,
            int concurrency,
            long heartbeatIntervalMs) {
        this.api = api;
        this.a2aClient = a2aClient;
        this.artifactHandoff = artifactHandoff;
        this.wakeSender = wakeSender;
        this.enabled = enabled;
        this.pollIntervalMs = pollIntervalMs;
        this.leaseMs = Math.max(1_000L, leaseMs);
        this.stepTimeout = DelegationTimeoutProperties.resolveOrDefault(stepTimeout);
        this.concurrency = clampConcurrency(concurrency);
        this.heartbeatIntervalMs = Math.max(100L, heartbeatIntervalMs);
    }

    static int clampConcurrency(int concurrency) {
        if (concurrency <= 0) return DEFAULT_CONCURRENCY;
        return Math.min(32, concurrency);
    }

    private static long resolveHeartbeatInterval(long leaseMs, long configuredMs) {
        long safeLease = Math.max(15_000L, leaseMs);
        long candidate = configuredMs > 0 ? configuredMs : safeLease / 3L;
        return Math.max(5_000L, Math.min(candidate, Math.max(5_000L, safeLease / 2L)));
    }

    public int concurrency() {
        return concurrency;
    }

    public long leaseMs() {
        return leaseMs;
    }

    @PostConstruct
    public void start() {
        if (!enabled || api == null) {
            return;
        }
        if (!running.compareAndSet(false, true)) {
            return;
        }
        this.workerPool = Executors.newFixedThreadPool(concurrency);
        this.scheduler = Executors.newScheduledThreadPool(2);
        this.scheduler.scheduleWithFixedDelay(
                this::pollOnceSafe, pollIntervalMs, pollIntervalMs, TimeUnit.MILLISECONDS);
        this.scheduler.scheduleWithFixedDelay(
                this::renewInFlightLeasesSafe,
                heartbeatIntervalMs,
                heartbeatIntervalMs,
                TimeUnit.MILLISECONDS);
        this.scheduler.scheduleWithFixedDelay(
                this::recoverOrphansSafe, 2_000L, ORPHAN_SWEEP_INTERVAL_MS, TimeUnit.MILLISECONDS);
        log.info(
                "DelegationQueuePoller started (intervalMs={}, concurrency={}, leaseMs={},"
                        + " heartbeatMs={})",
                pollIntervalMs,
                concurrency,
                leaseMs,
                heartbeatIntervalMs);
    }

    @PreDestroy
    public void stop() {
        running.set(false);
        releaseInFlightOnShutdown();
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

    private void renewInFlightLeasesSafe() {
        if (!running.get()) return;
        try {
            renewInFlightLeases();
        } catch (Exception ex) {
            log.debug("DelegationQueuePoller lease renew error: {}", ex.getMessage());
        }
    }

    private void recoverOrphansSafe() {
        if (!running.get() || api == null) return;
        try {
            api.call("POST", "/api/internal/plaza/delegations/recover-orphans", Map.of());
        } catch (Exception ex) {
            log.debug("DelegationQueuePoller orphan recovery error: {}", ex.getMessage());
        }
    }

    void renewInFlightLeases() {
        if (api == null || inFlight.isEmpty()) return;
        for (InFlightItem item : inFlight.values()) {
            if (item.queueId() == null || item.queueId().isBlank()) continue;
            Map<String, Object> body = new LinkedHashMap<>();
            body.put("lease_ms", leaseMs);
            if (!item.executionToken().isBlank()) {
                body.put("execution_token", item.executionToken());
            }
            try {
                api.call("POST", "/api/internal/plaza/queue/" + item.queueId() + "/renew", body);
            } catch (Exception ex) {
                log.debug(
                        "Failed to renew lease for queue item {}: {}",
                        item.queueId(),
                        ex.getMessage());
            }
        }
    }

    void releaseInFlightOnShutdown() {
        if (api == null || inFlight.isEmpty()) return;
        for (InFlightItem item : inFlight.values()) {
            if (item.queueId() == null || item.queueId().isBlank()) continue;
            Map<String, Object> body = new LinkedHashMap<>();
            body.put("delay_ms", 1000);
            body.put("busy", true);
            body.put("error", "dataplane_graceful_shutdown");
            if (!item.executionToken().isBlank()) {
                body.put("execution_token", item.executionToken());
            }
            try {
                api.call("POST", "/api/internal/plaza/queue/" + item.queueId() + "/retry", body);
            } catch (Exception ex) {
                log.debug(
                        "Failed to release lease on shutdown for queue item {}: {}",
                        item.queueId(),
                        ex.getMessage());
            }
        }
    }

    /**
     * Batch-claims up to the currently available worker slots so multiple parallel delegation steps
     * begin executing concurrently without waiting 1s per step.
     */
    public boolean pollOnce() {
        if (api == null) return false;
        int slots = Math.max(0, concurrency - inFlight.size());
        if (slots <= 0) return false;
        boolean claimedAny = false;
        for (int i = 0; i < slots; i++) {
            String raw =
                    api.call(
                            "POST", "/api/internal/plaza/queue/claim", Map.of("lease_ms", leaseMs));
            if (raw == null || raw.isBlank()) break;
            JsonNode item;
            try {
                JsonNode root = MAPPER.readTree(raw);
                item = root.get("item");
            } catch (Exception ex) {
                log.warn("Failed to parse claimed queue item: {}", ex.getMessage());
                break;
            }
            if (item == null || item.isNull()) break;

            String qid = item.path("id").asText("");
            String kind = item.path("kind").asText("");
            String token = item.path("execution_token").asText("");
            if (!"delegation_step".equals(kind) && !"delegation_wake".equals(kind)) {
                if (!qid.isBlank()) {
                    Map<String, Object> retryBody = new LinkedHashMap<>();
                    retryBody.put("delay_ms", 2000);
                    retryBody.put("busy", true);
                    retryBody.put("error", "not_delegation_item");
                    if (!token.isBlank()) retryBody.put("execution_token", token);
                    api.call("POST", "/api/internal/plaza/queue/" + qid + "/retry", retryBody);
                }
                continue;
            }

            claimedAny = true;
            JsonNode payload = item.path("payload");
            String trackKey = qid.isBlank() ? "anon-" + System.nanoTime() : qid;
            inFlight.put(
                    trackKey,
                    new InFlightItem(
                            qid,
                            token,
                            kind,
                            payload.path("delegation_id").asText("").trim(),
                            payload.path("step_id").asText("").trim()));
            if (workerPool != null) {
                final JsonNode claimed = item;
                final String key = trackKey;
                try {
                    workerPool.submit(
                            () -> {
                                try {
                                    processQueueItem(claimed);
                                } finally {
                                    inFlight.remove(key);
                                }
                            });
                } catch (RuntimeException submitEx) {
                    inFlight.remove(key);
                    throw submitEx;
                }
            } else {
                try {
                    processQueueItem(item);
                } finally {
                    inFlight.remove(trackKey);
                }
            }
        }
        return claimedAny;
    }

    void processQueueItem(JsonNode item) {
        String qid = item.path("id").asText("");
        String kind = item.path("kind").asText("");
        String executionToken = item.path("execution_token").asText("");
        int attempts = Math.max(1, item.path("attempts").asInt(1));
        int maxAttempts = Math.max(1, item.path("max_attempts").asInt(1));
        JsonNode payload = item.path("payload");

        String trackKey = qid.isBlank() ? null : qid;
        boolean addedLocally = false;
        if (trackKey != null && !inFlight.containsKey(trackKey)) {
            inFlight.put(
                    trackKey,
                    new InFlightItem(
                            qid,
                            executionToken,
                            kind,
                            payload.path("delegation_id").asText("").trim(),
                            payload.path("step_id").asText("").trim()));
            addedLocally = true;
        }
        try {
            if ("delegation_step".equals(kind)) {
                if (attempts > maxAttempts) {
                    String delegId = payload.path("delegation_id").asText("").trim();
                    String stepId = payload.path("step_id").asText("").trim();
                    String err = "自动续跑次数已达上限，已保留进度，可点击续跑手动继续";
                    if (!delegId.isBlank() && !stepId.isBlank()) {
                        patchStep(
                                stepId,
                                Map.of("status", "failed", "errorMessage", err, "markEnded", true));
                        api.call(
                                "POST",
                                "/api/internal/plaza/delegations/" + delegId + "/maybe-wake",
                                Map.of());
                    }
                    throw new NonRetryableDelegationException(err);
                }
                handleStep(payload, attempts, maxAttempts, executionToken);
            } else if ("delegation_wake".equals(kind)) {
                handleWake(payload);
            }
            if (!qid.isBlank()) {
                Map<String, Object> body = new LinkedHashMap<>();
                if (!executionToken.isBlank()) {
                    body.put("execution_token", executionToken);
                }
                api.call("POST", "/api/internal/plaza/queue/" + qid + "/complete", body);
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
        } catch (RetryableStepResumeException resumeLater) {
            log.warn(
                    "Delegation step queue item {} interrupted, scheduling bounded checkpoint"
                            + " resume: {}",
                    qid,
                    resumeLater.getMessage());
            if (!qid.isBlank()) {
                Map<String, Object> retryBody = new LinkedHashMap<>();
                retryBody.put("delay_ms", 3000);
                retryBody.put("error", resumeLater.getMessage());
                if (!executionToken.isBlank()) {
                    retryBody.put("execution_token", executionToken);
                }
                api.call("POST", "/api/internal/plaza/queue/" + qid + "/retry", retryBody);
            }
        } catch (RetryableBusyException busy) {
            if (!qid.isBlank()) {
                Map<String, Object> retryBody = new LinkedHashMap<>();
                retryBody.put("delay_ms", 3000);
                retryBody.put("busy", true);
                retryBody.put("error", busy.getMessage());
                if (!executionToken.isBlank()) {
                    retryBody.put("execution_token", executionToken);
                }
                api.call("POST", "/api/internal/plaza/queue/" + qid + "/retry", retryBody);
            }
        } catch (Exception ex) {
            String errMsg =
                    ex.getMessage() == null ? ex.getClass().getSimpleName() : ex.getMessage();
            log.warn("Delegation queue item {} ({}) failed: {}", qid, kind, errMsg);
            if (!qid.isBlank()) {
                Map<String, Object> retryBody = new LinkedHashMap<>();
                retryBody.put("delay_ms", 5000);
                retryBody.put("error", errMsg);
                if (!executionToken.isBlank()) {
                    retryBody.put("execution_token", executionToken);
                }
                String retryRaw =
                        api.call("POST", "/api/internal/plaza/queue/" + qid + "/retry", retryBody);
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
        } finally {
            if (addedLocally && trackKey != null) {
                inFlight.remove(trackKey);
            }
        }
    }

    void handleStep(JsonNode payload) {
        handleStep(payload, 1, 1, "");
    }

    void handleStep(JsonNode payload, int attempts, int maxAttempts, String executionToken) {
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
        String existingScopeSessionId = step.path("scopeSessionId").asText("").trim();
        boolean isResume =
                payload.path("resume").asBoolean(false)
                        || attempts > 1
                        || "running".equals(stepStatus)
                        || "interrupted".equals(stepStatus);

        int totalSteps = deleg.path("steps").isArray() ? deleg.path("steps").size() : 1;
        int stepSeq = step.path("seq").asInt(payload.path("seq").asInt(1));
        String relPathPrefix = totalSteps > 1 ? "s" + Math.max(1, stepSeq) : "";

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

        boolean useResumePrompt = isResume && !existingScopeSessionId.isBlank();
        String effectivePrompt =
                useResumePrompt
                        ? buildResumeStepPrompt(taskText, delivered)
                        : buildStepPrompt(taskText, delivered);
        long startMs = System.currentTimeMillis();
        String reply = "";
        String failed = "";
        Throwable caught = null;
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
            caught = ex;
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
                                targetBotId,
                                relPathPrefix)
                        : List.of();

        String summary = reply;
        if (!produced.isEmpty()) {
            String note = "\n[已交付文件] " + String.join(", ", produced);
            summary = summary.isBlank() ? note.trim() : summary + note;
        }
        if (summary.length() > 3500) {
            summary = summary.substring(0, 3500) + "...";
        }

        if (!failed.isBlank() && attempts < maxAttempts && isRetryableStepFailure(failed, caught)) {
            Map<String, Object> patch = new LinkedHashMap<>();
            patch.put("status", "interrupted");
            patch.put("scopeSessionId", scopeSessionId);
            if (!summary.isBlank()) patch.put("outputSummary", summary);
            patch.put(
                    "errorMessage",
                    "步骤执行中断/超时，系统将自动沿原会话续跑（第 " + attempts + "/" + maxAttempts + " 次）：" + failed);
            patch.put("durationMs", durationMs);
            if (!a2aTaskId.isBlank()) patch.put("a2aTaskId", a2aTaskId);
            if (!a2aContextId.isBlank()) patch.put("a2aContextId", a2aContextId);
            patchStep(stepId, patch);
            throw new RetryableStepResumeException(failed);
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

    static boolean isRetryableStepFailure(String failed, Throwable caught) {
        if (caught instanceof DataplaneBotTurnBridge.BotTurnTimeoutException) {
            return true;
        }
        String text = failed == null ? "" : failed;
        if (text.contains("403")
                || text.contains("不可见")
                || text.contains("无访问权限")
                || text.contains("禁止")) {
            return false;
        }
        String lower = text.toLowerCase();
        return text.contains("超时")
                || text.contains("中断")
                || lower.contains("timeout")
                || lower.contains("interrupted")
                || lower.contains("connection")
                || lower.contains("503")
                || lower.contains("502")
                || lower.contains("504");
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

        boolean hasFailedStep = false;
        JsonNode steps = deleg.path("steps");
        if (steps.isArray()) {
            for (JsonNode st : steps) {
                if ("failed".equals(st.path("status").asText(""))) {
                    hasFailedStep = true;
                    break;
                }
            }
        }
        String finalStatus = hasFailedStep ? "failed" : "completed";
        Map<String, Object> patch = new LinkedHashMap<>();
        patch.put("status", finalStatus);
        patch.put("wakeState", "done");
        patch.put("completed", true);
        if (hasFailedStep) {
            patch.put("errorMessage", "部分子任务执行失败，已保留已完成步骤，可点击续跑仅继续未完成步骤");
        }
        api.call("PATCH", "/api/internal/plaza/delegations/" + delegationId, patch);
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
        JsonNode steps = deleg.path("steps");
        int stepCount = steps.isArray() ? steps.size() : 0;
        sb.append(
                "以下是 A2A 后台协作结果。请决定继续使用原 chainId 接力派给下一环节协作"
                        + " Bot，或直接给用户一条简洁可用的最终结论。不要向用户展示本段内部标记。"
                        + "若摘要列出已交付文件，它们已交接到你的当前会话工作区，请用 read_file 或 list_files 按相对路径读取。");
        if (stepCount > 1) {
            sb.append("本次并行协作包含多个子任务，各子任务的交付文件已按 s1/、s2/ 子目录隔离落盘，请按各步骤摘要中标明的相对路径读取。");
        }
        sb.append("\n");
        if (steps.isArray()) {
            for (JsonNode st : steps) {
                String name = st.path("targetBotName").asText(st.path("targetBotId").asText(""));
                int seq = st.path("seq").asInt(0);
                sb.append("- ");
                if (stepCount > 1 && seq > 0) {
                    sb.append("[s").append(seq).append("] ");
                }
                sb.append(name)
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

    static String buildResumeStepPrompt(String taskText, List<String> deliveredFiles) {
        String resumeHeader =
                "[断点续跑] 上一次执行因超时、中断或服务重启未完成，当前已沿用你的原会话与工作区（保留了前序对话记忆与已有文件）。\n"
                        + "请先用 list_files / read_file"
                        + " 检查当前工作区中已生成的文件与前序进度，不要重复已完成的工作，直接从断点处继续完成剩余任务并交付最终结果。\n\n"
                        + "[原任务要求]\n";
        return resumeHeader + buildStepPrompt(taskText, deliveredFiles);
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

    static final class RetryableStepResumeException extends RuntimeException {
        RetryableStepResumeException(String message) {
            super(message);
        }
    }

    static final class NonRetryableDelegationException extends RuntimeException {
        NonRetryableDelegationException(String message) {
            super(message);
        }
    }
}
