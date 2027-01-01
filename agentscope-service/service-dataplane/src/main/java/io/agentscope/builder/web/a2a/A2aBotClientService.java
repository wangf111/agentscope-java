package io.agentscope.builder.web.a2a;

import io.a2a.client.config.ClientConfig;
import io.a2a.client.transport.jsonrpc.JSONRPCTransport;
import io.a2a.client.transport.jsonrpc.JSONRPCTransportConfig;
import io.a2a.spec.AgentCard;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.core.a2a.agent.A2aAgent;
import io.agentscope.core.a2a.agent.A2aAgentConfig;
import io.agentscope.core.a2a.agent.card.AgentCardResolver;
import io.agentscope.core.a2a.agent.card.WellKnownAgentCardResolver;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import java.net.ConnectException;
import java.net.InetAddress;
import java.net.NoRouteToHostException;
import java.net.UnknownHostException;
import java.time.Duration;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Locale;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

/**
 * Invokes target Bots via upstream {@code agentscope-extensions-a2a-client} ({@link A2aAgent})
 * using Agent Card discovery ({@link AgentCardResolver} / {@link WellKnownAgentCardResolver}).
 *
 * <p>Target resolution order:
 * <ol>
 *   <li>Optional Spring {@link AgentCardResolver} bean (e.g. Nacos A2A discovery when enabled).
 *   <li>Per-Bot base URL map ({@code builder.a2a.bot-base-urls} / {@code BUILDER_A2A_BOT_BASE_URLS})
 *       for multi-instance or cross-server routing.
 *   <li>Configured default base URL ({@code builder.a2a.base-url} / {@code BUILDER_A2A_BASE_URL}).
 *   <li>Single-host fallback derived from runtime {@code server.address} / loopback address and
 *       {@code server.port}.
 * </ol>
 *
 * <p>Duplicate-execution guard: falls back to direct dataplane turn ONLY when the request is
 * confirmed NOT delivered. Once {@code message/send} has been delivered, a read timeout or parse
 * error NEVER re-runs the turn.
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
    private final Map<String, String> botBaseUrls;
    private final String internalToken;
    private final AgentCardResolver externalAgentCardResolver;
    private DelegationTimeoutProperties timeoutProperties;

    @Autowired(required = false)
    public void setTimeoutProperties(DelegationTimeoutProperties timeoutProperties) {
        this.timeoutProperties = timeoutProperties;
    }

    @Autowired
    public A2aBotClientService(
            DataplaneBotTurnBridge turnBridge,
            @Value("${builder.a2a.base-url:${BUILDER_A2A_BASE_URL:}}") String configuredBaseUrl,
            @Value("${builder.a2a.bot-base-urls:${BUILDER_A2A_BOT_BASE_URLS:}}")
                    String configuredBotBaseUrls,
            @Value("${server.address:}") String serverAddress,
            @Value("${server.port:0}") int serverPort,
            @Value("${builder.internal-token:${BUILDER_INTERNAL_TOKEN:}}") String internalToken,
            @Autowired(required = false) AgentCardResolver externalAgentCardResolver) {
        this(
                turnBridge,
                resolveDefaultBaseUrl(configuredBaseUrl, serverAddress, serverPort),
                parseBotBaseUrls(configuredBotBaseUrls),
                internalToken,
                externalAgentCardResolver);
    }

    public A2aBotClientService(
            DataplaneBotTurnBridge turnBridge, String a2aBaseUrl, String internalToken) {
        this(turnBridge, a2aBaseUrl, Map.of(), internalToken, null);
    }

    A2aBotClientService(
            DataplaneBotTurnBridge turnBridge,
            String a2aBaseUrl,
            Map<String, String> botBaseUrls,
            String internalToken,
            AgentCardResolver externalAgentCardResolver) {
        this.turnBridge = turnBridge;
        this.a2aBaseUrl = normalizeBaseUrl(a2aBaseUrl);
        Map<String, String> cleaned = new LinkedHashMap<>();
        if (botBaseUrls != null) {
            botBaseUrls.forEach(
                    (k, v) -> {
                        if (k != null && !k.isBlank() && v != null && !v.isBlank()) {
                            cleaned.put(k.trim(), normalizeBaseUrl(v));
                        }
                    });
        }
        this.botBaseUrls = Collections.unmodifiableMap(cleaned);
        this.internalToken = internalToken == null ? "" : internalToken.trim();
        this.externalAgentCardResolver = externalAgentCardResolver;
    }

    String resolveTargetBaseUrl(String targetBotId) {
        if (targetBotId != null && !targetBotId.isBlank()) {
            String override = botBaseUrls.get(targetBotId.trim());
            if (override != null && !override.isBlank()) {
                return override;
            }
        }
        return a2aBaseUrl;
    }

    static String resolveDefaultBaseUrl(
            String configuredBaseUrl, String serverAddress, int serverPort) {
        String normalized = normalizeBaseUrl(configuredBaseUrl);
        if (!normalized.isBlank()) {
            return normalized;
        }
        if (serverPort <= 0) {
            return "";
        }
        String host = serverAddress == null ? "" : serverAddress.trim();
        if (host.isEmpty() || "0.0.0.0".equals(host) || "::".equals(host)) {
            host = InetAddress.getLoopbackAddress().getHostAddress();
        }
        if (host.contains(":") && !host.startsWith("[")) {
            host = "[" + host + "]";
        }
        return "http://" + host + ":" + serverPort;
    }

    static Map<String, String> parseBotBaseUrls(String raw) {
        Map<String, String> result = new LinkedHashMap<>();
        if (raw == null || raw.isBlank()) {
            return result;
        }
        for (String entry : raw.split("[,;]+")) {
            String trimmed = entry.trim();
            int eq = trimmed.indexOf('=');
            if (eq <= 0 || eq >= trimmed.length() - 1) {
                continue;
            }
            String key = trimmed.substring(0, eq).trim();
            String url = normalizeBaseUrl(trimmed.substring(eq + 1));
            if (!key.isEmpty() && !url.isEmpty()) {
                result.put(key, url);
            }
        }
        return result;
    }

    private static String normalizeBaseUrl(String raw) {
        return raw == null ? "" : raw.trim().replaceAll("/+$", "");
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
        Map<String, String> headers = new LinkedHashMap<>();
        if (!internalToken.isBlank()) {
            headers.put(InternalTokenAuthFilter.INTERNAL_TOKEN_HEADER, internalToken);
        }
        if (originatingUserId != null && !originatingUserId.isBlank()) {
            headers.put(ControlPlaneClient.CALLER_USER_HEADER, originatingUserId.trim());
        }

        AgentCardResolver resolver = resolveAgentCardResolver(targetBotId, headers);

        // Phase 1: Discover and validate target AgentCard BEFORE delivery.
        AgentCard discoveredCard;
        try {
            discoveredCard = resolver.getAgentCard(targetBotId);
        } catch (Exception cardEx) {
            if (isConfirmedPreDeliveryCardFailure(cardEx)) {
                throw new PreDeliveryUnavailableException(
                        "Failed to obtain agent card: " + cardEx.getMessage(), cardEx);
            }
            throw new DataplaneBotTurnBridge.BotTurnFailureException(
                    "目标 Bot A2A Card 校验失败：" + cardEx.getMessage());
        }
        if (discoveredCard == null) {
            throw new PreDeliveryUnavailableException(
                    "Agent card discovery returned null for targetBotId=" + targetBotId, null);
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
                        .agentCard(discoveredCard)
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
        if (timeoutProperties != null
                && timeoutProperties.maxAbsoluteTimeout().compareTo(wait) > 0) {
            wait = timeoutProperties.maxAbsoluteTimeout();
        }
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

    private AgentCardResolver resolveAgentCardResolver(
            String targetBotId, Map<String, String> headers) {
        if (externalAgentCardResolver != null) {
            return externalAgentCardResolver;
        }
        String targetBaseUrl = resolveTargetBaseUrl(targetBotId);
        if (targetBaseUrl.isBlank()) {
            throw new PreDeliveryUnavailableException("A2A base URL is not configured", null);
        }
        String cardPath = "/api/internal/a2a/bots/" + targetBotId + "/.well-known/agent-card.json";
        return WellKnownAgentCardResolver.builder()
                .baseUrl(targetBaseUrl)
                .relativeCardPath(cardPath)
                .authHeaders(headers)
                .build();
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
