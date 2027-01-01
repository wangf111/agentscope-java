package io.agentscope.builder.web.a2a;

import io.a2a.client.config.ClientConfig;
import io.a2a.client.http.JdkA2AHttpClient;
import io.a2a.client.transport.jsonrpc.JSONRPCTransport;
import io.a2a.client.transport.jsonrpc.JSONRPCTransportConfig;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.core.a2a.agent.A2aAgent;
import io.agentscope.core.a2a.agent.A2aAgentConfig;
import io.agentscope.core.a2a.agent.card.WellKnownAgentCardResolver;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

/**
 * Backend A2A client using upstream {@link A2aAgent} ({@code agentscope-extensions-a2a-client}).
 * Falls back directly to {@link DataplaneBotTurnBridge} when A2A transport is unavailable — never
 * depends on the retired Node adapter.
 */
@Service
public class A2aBotClientService {

    private static final Logger log = LoggerFactory.getLogger(A2aBotClientService.class);

    public record InvocationResult(
            String replyText, String a2aTaskId, String a2aContextId, boolean usedA2a) {}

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
        try {
            return invokeViaA2a(
                    targetBotId, ownerId, scopeSessionId, originatingUserId, taskPrompt, timeout);
        } catch (Exception ex) {
            log.warn(
                    "A2A invocation failed for targetBotId={}, falling back to direct dataplane"
                            + " turn: {}",
                    targetBotId,
                    ex.getMessage());
            String reply =
                    turnBridge.runTurnAndAwaitReply(
                            ownerId, scopeSessionId, originatingUserId, taskPrompt, timeout);
            return new InvocationResult(reply, "", "", false);
        }
    }

    InvocationResult invokeViaA2a(
            String targetBotId,
            String ownerId,
            String scopeSessionId,
            String originatingUserId,
            String taskPrompt,
            Duration timeout) {
        if (a2aBaseUrl.isBlank()) {
            throw new IllegalStateException("A2A base URL is not configured");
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

        HeaderInjectingA2AHttpClient httpClient =
                new HeaderInjectingA2AHttpClient(new JdkA2AHttpClient(), headers);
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

        Duration wait =
                timeout == null || timeout.isNegative() || timeout.isZero()
                        ? Duration.ofSeconds(180)
                        : timeout;
        Msg result = remote.call(input).block(wait);
        String text =
                result == null || result.getTextContent() == null ? "" : result.getTextContent();
        String taskId = "";
        String contextId = "";
        if (result != null && result.getMetadata() != null) {
            Object tid = result.getMetadata().get("_agentscope_a2a_task_id");
            if (tid != null) taskId = String.valueOf(tid);
            Object cid = result.getMetadata().get("contextId");
            if (cid != null) contextId = String.valueOf(cid);
        }
        return new InvocationResult(text.trim(), taskId, contextId, true);
    }
}
