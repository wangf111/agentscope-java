package io.agentscope.builder.web.a2a;

import io.a2a.client.config.ClientConfig;
import io.a2a.client.transport.jsonrpc.JSONRPCTransport;
import io.a2a.client.transport.jsonrpc.JSONRPCTransportConfig;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.core.a2a.agent.A2aAgent;
import io.agentscope.core.a2a.agent.A2aAgentConfig;
import io.agentscope.core.a2a.agent.card.WellKnownAgentCardResolver;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import java.net.ConnectException;
import java.net.NoRouteToHostException;
import java.net.UnknownHostException;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Locale;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

/**
 * Invokes target Bots via upstream {@code agentscope-extensions-a2a-client} ({@link A2aAgent}).
 *
 * <p>Duplicate-execution guard: falls back to direct dataplane turn ONLY when the request is
 * confirmed NOT delivered (e.g. A2A URL unconfigured, AgentCard fetch unreachable, or TCP
 * connection refused before dispatch). Once {@code message/send} has been delivered, a read timeout
 * or parse error NEVER re-runs the turn; it observes the already-running session's real completion
 * status or propagates failure.
 */
@Service
public class A2aBotClientService {

    private static final Logger log = LoggerFactory.getLogger(A2aBotClientService.class);

    public record InvocationResult(
            String replyText, String a2aTaskId, String a2aContextId, boolean usedA2a) {}

    private static final class PreDeliveryUnavailableException extends RuntimeException {
        PreDeliveryUnavailableException(String message, Throwable cause) {
            super(message, cause);
        }
    }

    private final DataplaneBotTurnBridge turnBridge;
    private final String a2aBaseUrl;
    private final String internalToken;

    @Autowired
    public A2aBotClientService(
            DataplaneBotTurnBridge turnBridge,
            @Value("${builder.a2a.base-url:http://127.0.0.1:${server.port:8082}}")
                    String a2aBaseUrl,
            @Value("${builder.internal-token:${BUILDER_INTERNAL_TOKEN:}}") String internalToken) {
        this.turnBridge = turnBridge;
        this.a2aBaseUrl = a2aBaseUrl == null ? "" : a2aBaseUrl.trim().replaceAll("/+$", "");
        this.internalToken = internalToken == null ? "" : internalToken.trim();
    }

    public InvocationResult invokeTargetBot(
            String targetBotId,
            String ownerId,
            String scopeSessionId,
            String originatingUserId,
            String taskPrompt,
            Duration timeout) {
        long beforeSeq = turnBridge != null ? turnBridge.latestSeq(scopeSessionId) : 0L;
        try {
            return invokeViaA2a(
                    targetBotId,
                    ownerId,
                    scopeSessionId,
                    originatingUserId,
                    taskPrompt,
                    timeout,
                    beforeSeq);
        } catch (PreDeliveryUnavailableException pre) {
            log.warn(
                    "A2A unreachable before delivery for targetBotId={}, falling back to direct"
                            + " dataplane turn: {}",
                    targetBotId,
                    pre.getMessage());
            String reply =
                    turnBridge.runTurnAndAwaitReply(
                            ownerId, scopeSessionId, originatingUserId, taskPrompt, timeout);
            return new InvocationResult(reply, "", "", false);
        } catch (DataplaneBotTurnBridge.BotTurnFailureException failure) {
            throw failure;
        } catch (Exception postDeliveryEx) {
            // Post-delivery failure (read timeout / parse failure / server error after dispatch):
            // NEVER re-trigger runTurn! Check if the already-delivered session turn finished or
            // failed.
            if (isConfirmedConnectFailure(postDeliveryEx)) {
                log.warn(
                        "A2A TCP connect failed before delivery for targetBotId={}, falling back to"
                                + " direct dataplane turn: {}",
                        targetBotId,
                        postDeliveryEx.getMessage());
                String reply =
                        turnBridge.runTurnAndAwaitReply(
                                ownerId, scopeSessionId, originatingUserId, taskPrompt, timeout);
                return new InvocationResult(reply, "", "", false);
            }
            log.warn(
                    "A2A post-delivery error for targetBotId={} (no duplicate re-run): {}",
                    targetBotId,
                    postDeliveryEx.getMessage());
            if (turnBridge != null && scopeSessionId != null && !scopeSessionId.isBlank()) {
                long currentSeq = turnBridge.latestSeq(scopeSessionId);
                if (currentSeq > beforeSeq) {
                    String observed =
                            turnBridge.awaitExistingTurnCompletion(
                                    scopeSessionId, beforeSeq, Duration.ofSeconds(15));
                    return new InvocationResult(observed, "", "", true);
                }
            }
            throw new DataplaneBotTurnBridge.BotTurnFailureException(
                    "A2A 派发后执行异常（已禁止重复派发）："
                            + (postDeliveryEx.getMessage() == null
                                    ? postDeliveryEx.getClass().getSimpleName()
                                    : postDeliveryEx.getMessage()));
        }
    }

    InvocationResult invokeViaA2a(
            String targetBotId,
            String ownerId,
            String scopeSessionId,
            String originatingUserId,
            String taskPrompt,
            Duration timeout,
            long beforeSeq) {
        if (a2aBaseUrl.isBlank()) {
            throw new PreDeliveryUnavailableException("A2A base URL is not configured", null);
        }
        Map<String, String> headers = new LinkedHashMap<>();
        if (!internalToken.isBlank()) {
            headers.put(InternalTokenAuthFilter.INTERNAL_TOKEN_HEADER, internalToken);
        }
        if (originatingUserId != null && !originatingUserId.isBlank()) {
            headers.put(ControlPlaneClient.CALLER_USER_HEADER, originatingUserId.trim());
        }

        String cardPath = "/api/internal/a2a/bots/" + targetBotId + "/.well-known/agent-card.json";
        WellKnownAgentCardResolver resolver =
                WellKnownAgentCardResolver.builder()
                        .baseUrl(a2aBaseUrl)
                        .relativeCardPath(cardPath)
                        .authHeaders(headers)
                        .build();

        // Phase 1: Confirm AgentCard is reachable BEFORE delivery.
        try {
            resolver.getAgentCard(targetBotId);
        } catch (Exception cardEx) {
            if (isConfirmedPreDeliveryCardFailure(cardEx)) {
                throw new PreDeliveryUnavailableException(
                        "Failed to obtain agent card: " + cardEx.getMessage(), cardEx);
            }
            throw new DataplaneBotTurnBridge.BotTurnFailureException(
                    "目标 Bot A2A Card 校验失败：" + cardEx.getMessage());
        }

        HeaderInjectingA2AHttpClient httpClient =
                new HeaderInjectingA2AHttpClient(
                        new io.a2a.client.http.JdkA2AHttpClient(), headers);
        A2aAgentConfig config =
                A2aAgentConfig.builder()
                        .clientConfig(new ClientConfig.Builder().setStreaming(false).build())
                        .withTransport(
                                JSONRPCTransport.class, new JSONRPCTransportConfig(httpClient))
                        .build();

        A2aAgent remote =
                A2aAgent.builder()
                        .name(targetBotId)
                        .agentCardResolver(resolver)
                        .a2aAgentConfig(config)
                        .build();

        Map<String, Object> metadata = new LinkedHashMap<>();
        metadata.put("sessionId", scopeSessionId);
        metadata.put("ownerId", ownerId);
        metadata.put("userId", originatingUserId);

        Msg input =
                Msg.builder()
                        .name(originatingUserId == null ? "delegator" : originatingUserId)
                        .role(MsgRole.USER)
                        .textContent(taskPrompt == null ? "" : taskPrompt)
                        .metadata(metadata)
                        .build();

        Duration wait = DelegationTimeoutProperties.resolveOrDefault(timeout);
        Msg result = remote.call(input).block(wait);
        if (result == null) {
            throw new DataplaneBotTurnBridge.BotTurnFailureException("A2A 未返回有效结果");
        }
        String text = result.getTextContent() == null ? "" : result.getTextContent().trim();
        String taskId = "";
        String contextId = "";
        String taskStatus = "";
        if (result.getMetadata() != null) {
            Object tid = result.getMetadata().get("_agentscope_a2a_task_id");
            if (tid != null) taskId = String.valueOf(tid);
            Object cid = result.getMetadata().get("contextId");
            if (cid != null) contextId = String.valueOf(cid);
            Object st = result.getMetadata().get("_agentscope_a2a_task_status");
            if (st != null) taskStatus = String.valueOf(st).toUpperCase(Locale.ROOT);
        }
        if ("FAILED".equals(taskStatus)
                || "REJECTED".equals(taskStatus)
                || "CANCELED".equals(taskStatus)
                || looksLikeTurnFailureText(text)) {
            throw new DataplaneBotTurnBridge.BotTurnFailureException(
                    text.isBlank() ? "A2A 任务执行失败 (" + taskStatus + ")" : text);
        }
        return new InvocationResult(text, taskId, contextId, true);
    }

    static boolean isConfirmedConnectFailure(Throwable ex) {
        Throwable cur = ex;
        while (cur != null) {
            if (cur instanceof ConnectException
                    || cur instanceof UnknownHostException
                    || cur instanceof NoRouteToHostException) {
                return true;
            }
            cur = cur.getCause();
        }
        return false;
    }

    private static boolean isConfirmedPreDeliveryCardFailure(Throwable ex) {
        if (isConfirmedConnectFailure(ex)) {
            return true;
        }
        String msg = ex == null || ex.getMessage() == null ? "" : ex.getMessage();
        // Do NOT fall back on 403 visibility rejection!
        if (msg.contains("403")) {
            return false;
        }
        return msg.contains("Failed to obtain agent card")
                || msg.contains("Connection refused")
                || msg.contains("404")
                || msg.contains("503");
    }

    static boolean looksLikeTurnFailureText(String text) {
        if (text == null || text.isBlank()) return false;
        return text.contains("Handle Agent execute error")
                || text.contains("子 Bot 执行失败")
                || text.contains("子 Bot 执行超时")
                || text.contains("Timeout on blocking read for")
                || text.contains("A2A delegation requires")
                || text.contains("A2A 任务执行失败");
    }
}
