package io.agentscope.builder.web.a2a;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.a2a.spec.AgentCard;
import io.a2a.spec.JSONRPCResponse;
import io.a2a.spec.TransportProtocol;
import io.a2a.util.Utils;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.core.a2a.server.AgentScopeA2aServer;
import io.agentscope.core.a2a.server.card.ConfigurableAgentCard;
import io.agentscope.core.a2a.server.transport.TransportProperties;
import io.agentscope.core.a2a.server.transport.jsonrpc.JsonRpcTransportWrapper;
import java.net.InetAddress;
import java.net.URI;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.http.codec.ServerSentEvent;
import org.springframework.http.server.reactive.ServerHttpRequest;
import org.springframework.security.core.Authentication;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/**
 * Intranet-only A2A server adapter exposing Plaza Bots via upstream {@code
 * agentscope-extensions-a2a-server}. Protected by {@link InternalTokenAuthFilter} ({@code
 * /api/internal/**}) and gateway edge rejection, plus per-request target-Bot visibility validation
 * for the originating user. Never logs credentials.
 */
@RestController
@RequestMapping("/api/internal/a2a/bots")
public class A2aBotServerController {

    private static final Logger log = LoggerFactory.getLogger(A2aBotServerController.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    @FunctionalInterface
    interface BotCardLookup {
        BotCardMeta lookupVisibleBot(String botId, String callerUserId);
    }

    record BotCardMeta(String botId, String name, String description) {}

    private final BotCardLookup botCardLookup;
    private final DataplaneBotAgentRunner.TurnExecutor turnExecutor;
    private final DataplaneBotTurnBridge turnBridge;
    private final String advertisedBaseUrl;
    private final int serverPort;
    private final Duration turnTimeout;
    private final ConcurrentHashMap<String, AgentScopeA2aServer> serverCache =
            new ConcurrentHashMap<>();

    @Autowired
    public A2aBotServerController(
            ControlPlaneClient controlPlaneClient,
            DataplaneBotTurnBridge turnBridge,
            @Value("${builder.a2a.base-url:${BUILDER_A2A_BASE_URL:}}") String advertisedBaseUrl,
            @Value("${server.port:0}") int serverPort,
            DelegationTimeoutProperties timeoutProperties) {
        this(
                (botId, callerUserId) ->
                        lookupViaControlPlane(controlPlaneClient, botId, callerUserId),
                turnBridge::runTurnAndAwaitReply,
                advertisedBaseUrl,
                serverPort,
                timeoutProperties.stepTimeout(),
                turnBridge);
    }

    A2aBotServerController(
            BotCardLookup botCardLookup,
            DataplaneBotAgentRunner.TurnExecutor turnExecutor,
            int serverPort,
            Duration turnTimeout) {
        this(botCardLookup, turnExecutor, "", serverPort, turnTimeout, null);
    }

    A2aBotServerController(
            BotCardLookup botCardLookup,
            DataplaneBotAgentRunner.TurnExecutor turnExecutor,
            String advertisedBaseUrl,
            int serverPort,
            Duration turnTimeout) {
        this(botCardLookup, turnExecutor, advertisedBaseUrl, serverPort, turnTimeout, null);
    }

    A2aBotServerController(
            BotCardLookup botCardLookup,
            DataplaneBotAgentRunner.TurnExecutor turnExecutor,
            String advertisedBaseUrl,
            int serverPort,
            Duration turnTimeout,
            DataplaneBotTurnBridge turnBridge) {
        this.botCardLookup = botCardLookup;
        this.turnExecutor = turnExecutor;
        this.turnBridge = turnBridge;
        this.advertisedBaseUrl =
                advertisedBaseUrl == null ? "" : advertisedBaseUrl.trim().replaceAll("/+$", "");
        this.serverPort = serverPort;
        this.turnTimeout = DelegationTimeoutProperties.resolveOrDefault(turnTimeout);
    }

    @GetMapping(
            value = "/{botId}/.well-known/agent-card.json",
            produces = MediaType.APPLICATION_JSON_VALUE)
    public Mono<AgentCard> getAgentCard(
            @PathVariable("botId") String botId,
            @RequestHeader(value = ControlPlaneClient.CALLER_USER_HEADER, required = false)
                    String callerUserId,
            ServerHttpRequest request,
            Authentication auth) {
        requireInternal(auth);
        return Mono.fromCallable(
                        () -> {
                            BotCardMeta meta = requireVisibleBot(botId, callerUserId);
                            String baseUrl = resolveEndpointUrl(request, botId);
                            return getOrBuildServer(meta, baseUrl).getAgentCard();
                        })
                .subscribeOn(Schedulers.boundedElastic());
    }

    @PostMapping(
            value = "/{botId}",
            consumes = MediaType.APPLICATION_JSON_VALUE,
            produces = {MediaType.APPLICATION_JSON_VALUE, MediaType.TEXT_EVENT_STREAM_VALUE})
    public Mono<Object> handleJsonRpc(
            @PathVariable("botId") String botId,
            @RequestBody String body,
            @RequestHeader Map<String, String> headers,
            ServerHttpRequest request,
            Authentication auth) {
        requireInternal(auth);
        String callerUserId = headerIgnoreCase(headers, ControlPlaneClient.CALLER_USER_HEADER);
        return Mono.fromCallable(
                        () -> {
                            BotCardMeta meta = requireVisibleBot(botId, callerUserId);
                            String baseUrl = resolveEndpointUrl(request, botId);
                            AgentScopeA2aServer server = getOrBuildServer(meta, baseUrl);
                            JsonRpcTransportWrapper wrapper =
                                    server.getTransportWrapper(
                                            TransportProtocol.JSONRPC.asString(),
                                            JsonRpcTransportWrapper.class);
                            Map<String, String> sanitizedHeaders = sanitizeHeaders(headers);
                            log.info("A2A message/send dispatch for botId={}", botId);
                            Object result = wrapper.handleRequest(body, sanitizedHeaders, Map.of());
                            if (result instanceof Flux<?> fluxResult) {
                                return fluxResult
                                        .filter(each -> each instanceof JSONRPCResponse)
                                        .map(each -> (JSONRPCResponse<?>) each)
                                        .map(this::convertToSse);
                            }
                            return result;
                        })
                .subscribeOn(Schedulers.boundedElastic());
    }

    AgentScopeA2aServer getOrBuildServer(BotCardMeta meta, String endpointUrl) {
        String key = meta.botId() + "|" + endpointUrl;
        return serverCache.computeIfAbsent(
                key,
                ignored -> {
                    DataplaneBotAgentRunner runner =
                            new DataplaneBotAgentRunner(
                                    meta.botId(),
                                    meta.name(),
                                    meta.description(),
                                    (ownerId, sessionId, callerUserId, prompt, timeout) -> {
                                        if (turnBridge != null) {
                                            turnBridge.bindBotId(meta.botId());
                                        }
                                        try {
                                            return turnExecutor.execute(
                                                    ownerId,
                                                    sessionId,
                                                    callerUserId,
                                                    prompt,
                                                    timeout);
                                        } finally {
                                            if (turnBridge != null) {
                                                turnBridge.clearBotId();
                                            }
                                        }
                                    },
                                    turnTimeout);
                    ConfigurableAgentCard card =
                            new ConfigurableAgentCard.Builder()
                                    .name(meta.name())
                                    .description(meta.description())
                                    .url(endpointUrl)
                                    .build();
                    URI uri = URI.create(endpointUrl);
                    String host =
                            uri.getHost() != null
                                    ? uri.getHost()
                                    : InetAddress.getLoopbackAddress().getHostAddress();
                    int port =
                            uri.getPort() > 0
                                    ? uri.getPort()
                                    : ("https".equalsIgnoreCase(uri.getScheme()) ? 443 : 80);
                    TransportProperties jsonRpcProps =
                            TransportProperties.builder(TransportProtocol.JSONRPC.asString())
                                    .host(host)
                                    .port(port)
                                    .path("/api/internal/a2a/bots/" + meta.botId())
                                    .build();
                    return AgentScopeA2aServer.builder(runner)
                            .agentCard(card)
                            .withTransport(jsonRpcProps)
                            .build();
                });
    }

    String resolveEndpointUrl(ServerHttpRequest request, String botId) {
        if (request != null && request.getURI() != null && request.getURI().getHost() != null) {
            String scheme =
                    request.getURI().getScheme() == null ? "http" : request.getURI().getScheme();
            String host = request.getURI().getHost();
            int port = request.getURI().getPort();
            String portPart = port > 0 ? ":" + port : "";
            return scheme + "://" + host + portPart + "/api/internal/a2a/bots/" + botId;
        }
        if (!advertisedBaseUrl.isBlank()) {
            return advertisedBaseUrl + "/api/internal/a2a/bots/" + botId;
        }
        String host = InetAddress.getLoopbackAddress().getHostAddress();
        if (host.contains(":") && !host.startsWith("[")) {
            host = "[" + host + "]";
        }
        return "http://" + host + ":" + serverPort + "/api/internal/a2a/bots/" + botId;
    }

    private BotCardMeta requireVisibleBot(String botId, String callerUserId) {
        if (callerUserId == null || callerUserId.isBlank()) {
            throw new ResponseStatusException(HttpStatus.FORBIDDEN, "缺少发起用户身份");
        }
        BotCardMeta meta = botCardLookup.lookupVisibleBot(botId, callerUserId.trim());
        if (meta == null) {
            throw new ResponseStatusException(HttpStatus.FORBIDDEN, "目标 Bot 不可见或无访问权限");
        }
        return meta;
    }

    private static BotCardMeta lookupViaControlPlane(
            ControlPlaneClient controlPlaneClient, String botId, String callerUserId) {
        if (controlPlaneClient == null) {
            return null;
        }
        String encodedUser = URLEncoder.encode(callerUserId, StandardCharsets.UTF_8);
        String raw =
                controlPlaneClient.callDelegationApi(
                        "GET",
                        "/api/internal/plaza/bots/" + botId + "/a2a-card?userId=" + encodedUser,
                        null);
        try {
            JsonNode node = MAPPER.readTree(raw);
            if (!node.path("visible").asBoolean(false)) {
                return null;
            }
            return new BotCardMeta(
                    node.path("botId").asText(botId),
                    node.path("name").asText(botId),
                    node.path("description").asText(""));
        } catch (Exception ex) {
            return null;
        }
    }

    private static void requireInternal(Authentication auth) {
        if (auth == null
                || auth.getAuthorities().stream()
                        .noneMatch(
                                a ->
                                        InternalTokenAuthFilter.ROLE_INTERNAL.equals(
                                                a.getAuthority()))) {
            throw new ResponseStatusException(HttpStatus.FORBIDDEN, "internal token required");
        }
    }

    private static Map<String, String> sanitizeHeaders(Map<String, String> headers) {
        Map<String, String> safe = new LinkedHashMap<>();
        if (headers == null) return safe;
        for (Map.Entry<String, String> e : headers.entrySet()) {
            String k = e.getKey();
            if (k == null) continue;
            String lower = k.toLowerCase();
            if (lower.contains("token")
                    || lower.contains("authorization")
                    || lower.contains("cookie")) {
                continue;
            }
            safe.put(k, e.getValue());
        }
        return safe;
    }

    private static String headerIgnoreCase(Map<String, String> headers, String name) {
        if (headers == null || name == null) return "";
        for (Map.Entry<String, String> e : headers.entrySet()) {
            if (name.equalsIgnoreCase(e.getKey()) && e.getValue() != null) {
                return e.getValue().trim();
            }
        }
        return "";
    }

    private ServerSentEvent<String> convertToSse(JSONRPCResponse<?> response) {
        try {
            String data = Utils.OBJECT_MAPPER.writeValueAsString(response);
            ServerSentEvent.Builder<String> builder =
                    ServerSentEvent.<String>builder().data(data).event("jsonrpc");
            if (response.getId() != null) {
                builder.id(response.getId().toString());
            }
            return builder.build();
        } catch (Exception e) {
            log.warn("Failed to serialize A2A SSE response: {}", e.getMessage());
            return ServerSentEvent.<String>builder()
                    .data("{\"error\":\"Internal conversion error\"}")
                    .event("error")
                    .build();
        }
    }
}
