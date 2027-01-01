/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package io.agentscope.builder.web.managed;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import java.time.Clock;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.ConcurrentHashMap;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.http.MediaType;
import org.springframework.stereotype.Component;
import org.springframework.web.reactive.function.client.WebClient;
import org.springframework.web.reactive.function.client.WebClientResponseException;

/**
 * Standalone client for DingTalk Template AI Card streaming OpenAPI:
 *
 * <ul>
 *   <li>{@code POST /v1.0/oauth2/accessToken} (cached per {@code apiBase + appKey}, refreshed 120s
 *       before expiry)
 *   <li>{@code POST /v1.0/card/instances/createAndDeliver} (initial {@code flowStatus="1"})
 *   <li>{@code PUT /v1.0/card/streaming} ({@code isFull=true}, guaranteed non-empty {@code content})
 *   <li>{@code PUT /v1.0/card/instances} (best-effort terminal {@code flowStatus="3"/"5"} patch
 *       after finalize/error)
 * </ul>
 *
 * <p>Any non-2xx status (such as {@code 403} missing card permission) or network failure during
 * create/stream raises {@link AiCardException} so {@link ChannelProgressNotifier} can degrade
 * silently to a single final reply message.
 */
@Component
public class DingTalkAiCardClient {

    private static final Logger log = LoggerFactory.getLogger(DingTalkAiCardClient.class);
    private static final Duration TIMEOUT = Duration.ofSeconds(8);
    private static final long DEFAULT_TOKEN_TTL_SECONDS = 7200L;
    private static final long TOKEN_REFRESH_LEAD_MS = 120_000L;

    public static final String FLOW_STATUS_PROCESSING = "1";
    public static final String FLOW_STATUS_INPUTING = "2";
    public static final String FLOW_STATUS_FINISHED = "3";
    public static final String FLOW_STATUS_FAILED = "5";

    private final WebClient.Builder webClientBuilder;
    private final ObjectMapper objectMapper;
    private final Clock clock;
    private final ConcurrentHashMap<String, CachedToken> tokenCache = new ConcurrentHashMap<>();

    @Autowired
    public DingTalkAiCardClient(ObjectMapper objectMapper) {
        this(WebClient.builder(), objectMapper, Clock.systemUTC());
    }

    public DingTalkAiCardClient(WebClient.Builder webClientBuilder, ObjectMapper objectMapper) {
        this(webClientBuilder, objectMapper, Clock.systemUTC());
    }

    public DingTalkAiCardClient(
            WebClient.Builder webClientBuilder, ObjectMapper objectMapper, Clock clock) {
        this.webClientBuilder = webClientBuilder;
        this.objectMapper = objectMapper;
        this.clock = clock == null ? Clock.systemUTC() : clock;
    }

    public record CardHandle(String outTrackId, String accessToken) {}

    private record CachedToken(String token, long expiresAtMs) {}

    public static class AiCardException extends RuntimeException {
        private final int statusCode;

        public AiCardException(String message, int statusCode) {
            super(message);
            this.statusCode = statusCode;
        }

        public AiCardException(String message, int statusCode, Throwable cause) {
            super(message, cause);
            this.statusCode = statusCode;
        }

        public int getStatusCode() {
            return statusCode;
        }
    }

    public CardHandle createAndDeliver(
            ChannelProgressConfig config, OutboundAddress address, String initialContent) {
        if (config == null || !config.hasAiCardCredentials()) {
            throw new AiCardException("DingTalk AI Card config incomplete", 400);
        }
        WebClient client = webClientBuilder.baseUrl(config.apiBase()).build();
        String token = getAccessToken(client, config);
        PeerInfo peer = parsePeer(address);
        String outTrackId = "as_card_" + UUID.randomUUID().toString().replace("-", "");

        String safeInitial =
                (initialContent == null || initialContent.isBlank())
                        ? ChannelProgressFormatter.INITIAL_CARD_TEXT
                        : initialContent;

        Map<String, Object> cardParamMap = new LinkedHashMap<>();
        cardParamMap.put(config.aiCardContentKey(), safeInitial);
        cardParamMap.put("flowStatus", FLOW_STATUS_PROCESSING);

        Map<String, Object> body = new LinkedHashMap<>();
        body.put("cardTemplateId", config.aiCardTemplateId());
        body.put("outTrackId", outTrackId);
        body.put("callbackType", "STREAM");
        body.put("cardData", Map.of("cardParamMap", cardParamMap));

        if (peer.isGroup()) {
            body.put("openSpaceId", "dtv1.card//IM_GROUP." + peer.peerId());
            body.put("imGroupOpenSpaceModel", Map.of("supportForward", true));
            body.put("imGroupOpenDeliverModel", Map.of("robotCode", config.robotCode()));
        } else {
            body.put("openSpaceId", "dtv1.card//IM_ROBOT." + peer.peerId());
            body.put("imRobotOpenSpaceModel", Map.of("supportForward", true));
            body.put("imRobotOpenDeliverModel", Map.of("spaceType", "IM_ROBOT"));
        }

        try {
            client.post()
                    .uri("/v1.0/card/instances/createAndDeliver")
                    .header("x-acs-dingtalk-access-token", token)
                    .contentType(MediaType.APPLICATION_JSON)
                    .bodyValue(body)
                    .retrieve()
                    .bodyToMono(String.class)
                    .timeout(TIMEOUT)
                    .block(TIMEOUT);
            return new CardHandle(outTrackId, token);
        } catch (WebClientResponseException ex) {
            throw new AiCardException(
                    "DingTalk AI Card createAndDeliver failed: HTTP " + ex.getStatusCode().value(),
                    ex.getStatusCode().value(),
                    ex);
        } catch (Exception ex) {
            throw new AiCardException(
                    "DingTalk AI Card createAndDeliver error: " + ex.getMessage(), 0, ex);
        }
    }

    /**
     * Creates, delivers, and immediately finalizes a one-shot DingTalk group AI card with real
     * message-level and card-level @ mention for {@code mentionUserId}. Used by unmentioned
     * knowledge auto-answer where no {@code sessionWebhook} exists.
     */
    public CardHandle sendOneShotGroupAnswerCard(
            ChannelProgressConfig config,
            OutboundAddress address,
            String mentionUserId,
            String displayName,
            String content) {
        if (config == null || !config.hasAiCardCredentials()) {
            throw new AiCardException("DingTalk AI Card config incomplete", 400);
        }
        if (mentionUserId == null || mentionUserId.isBlank()) {
            throw new AiCardException("Missing mentionUserId for group answer card", 400);
        }
        PeerInfo peer = parsePeer(address);
        if (!peer.isGroup() || peer.peerId().isBlank()) {
            throw new AiCardException("One-shot answer card requires GROUP outbound address", 400);
        }
        WebClient client = webClientBuilder.baseUrl(config.apiBase()).build();
        String token = getAccessToken(client, config);
        String outTrackId = "as_card_" + UUID.randomUUID().toString().replace("-", "");
        String safeMentionId = mentionUserId.trim();
        String safeDisplayName =
                (displayName == null || displayName.isBlank()) ? safeMentionId : displayName.trim();
        String safeContent =
                truncateToMaxChars(
                        nonEmptyStreamingContent(content, false), config.aiCardMaxChars());

        Map<String, Object> cardParamMap = new LinkedHashMap<>();
        cardParamMap.put(config.aiCardContentKey(), safeContent);
        cardParamMap.put("flowStatus", FLOW_STATUS_PROCESSING);

        Map<String, Object> deliverModel = new LinkedHashMap<>();
        deliverModel.put("robotCode", config.robotCode());
        deliverModel.put("atUserIds", Map.of(safeMentionId, safeDisplayName));

        Map<String, Object> body = new LinkedHashMap<>();
        body.put("cardTemplateId", config.aiCardTemplateId());
        body.put("outTrackId", outTrackId);
        body.put("callbackType", "STREAM");
        body.put("userIdType", 1);
        body.put("cardAtUserIds", java.util.List.of(safeMentionId));
        body.put("cardData", Map.of("cardParamMap", cardParamMap));
        body.put("openSpaceId", "dtv1.card//IM_GROUP." + peer.peerId());
        body.put("imGroupOpenSpaceModel", Map.of("supportForward", true));
        body.put("imGroupOpenDeliverModel", deliverModel);

        try {
            client.post()
                    .uri("/v1.0/card/instances/createAndDeliver")
                    .header("x-acs-dingtalk-access-token", token)
                    .contentType(MediaType.APPLICATION_JSON)
                    .bodyValue(body)
                    .retrieve()
                    .bodyToMono(String.class)
                    .timeout(TIMEOUT)
                    .block(TIMEOUT);
        } catch (WebClientResponseException ex) {
            throw new AiCardException(
                    "DingTalk AI Card createAndDeliver failed: HTTP " + ex.getStatusCode().value(),
                    ex.getStatusCode().value(),
                    ex);
        } catch (Exception ex) {
            throw new AiCardException(
                    "DingTalk AI Card createAndDeliver error: " + ex.getMessage(), 0, ex);
        }

        CardHandle handle = new CardHandle(outTrackId, token);
        streamUpdate(config, handle, safeContent, true, false);
        return handle;
    }

    private static String truncateToMaxChars(String content, int maxChars) {
        if (content == null || maxChars <= 0 || content.length() <= maxChars) {
            return content;
        }
        return content.substring(0, Math.max(1, maxChars - 1)) + "…";
    }

    public void streamUpdate(
            ChannelProgressConfig config, CardHandle handle, String content, boolean isFinalize) {
        streamUpdate(config, handle, content, isFinalize, false);
    }

    public void streamUpdate(
            ChannelProgressConfig config,
            CardHandle handle,
            String content,
            boolean isFinalize,
            boolean isError) {
        if (config == null || handle == null) {
            throw new AiCardException("Missing AI Card handle", 400);
        }
        WebClient client = webClientBuilder.baseUrl(config.apiBase()).build();
        String token = resolveStreamingToken(client, config, handle);
        String safeContent = nonEmptyStreamingContent(content, isError);

        Map<String, Object> body = new LinkedHashMap<>();
        body.put("outTrackId", handle.outTrackId());
        body.put("guid", UUID.randomUUID().toString());
        body.put("key", config.aiCardContentKey());
        body.put("content", safeContent);
        body.put("isFull", true);
        body.put("isFinalize", isFinalize);
        body.put("isError", isError);

        try {
            client.put()
                    .uri("/v1.0/card/streaming")
                    .header("x-acs-dingtalk-access-token", token)
                    .contentType(MediaType.APPLICATION_JSON)
                    .bodyValue(body)
                    .retrieve()
                    .bodyToMono(String.class)
                    .timeout(TIMEOUT)
                    .block(TIMEOUT);
        } catch (WebClientResponseException ex) {
            throw new AiCardException(
                    "DingTalk AI Card streaming failed: HTTP " + ex.getStatusCode().value(),
                    ex.getStatusCode().value(),
                    ex);
        } catch (Exception ex) {
            throw new AiCardException(
                    "DingTalk AI Card streaming error: " + ex.getMessage(), 0, ex);
        }

        // Best-effort terminal flowStatus patch (PUT /v1.0/card/instances) so cards never stick in
        // INPUTING animation regardless of template configuration. Errors are logged and ignored.
        if (isError) {
            updateFlowStatusSafely(client, token, handle.outTrackId(), FLOW_STATUS_FAILED);
        } else if (isFinalize) {
            updateFlowStatusSafely(client, token, handle.outTrackId(), FLOW_STATUS_FINISHED);
        }
    }

    private void updateFlowStatusSafely(
            WebClient client, String token, String outTrackId, String flowStatus) {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("outTrackId", outTrackId);
        body.put("cardData", Map.of("cardParamMap", Map.of("flowStatus", flowStatus)));
        try {
            client.put()
                    .uri("/v1.0/card/instances")
                    .header("x-acs-dingtalk-access-token", token)
                    .contentType(MediaType.APPLICATION_JSON)
                    .bodyValue(body)
                    .retrieve()
                    .bodyToMono(String.class)
                    .timeout(TIMEOUT)
                    .block(TIMEOUT);
        } catch (Exception ex) {
            log.warn(
                    "DingTalk AI Card flowStatus={} patch failed for outTrackId={} (non-fatal):"
                            + " {}",
                    flowStatus,
                    outTrackId,
                    ex.getMessage());
        }
    }

    private String resolveStreamingToken(
            WebClient client, ChannelProgressConfig config, CardHandle handle) {
        if (!config.appKey().isBlank() && !config.appSecret().isBlank()) {
            try {
                return getAccessToken(client, config);
            } catch (Exception ex) {
                if (handle.accessToken() != null && !handle.accessToken().isBlank()) {
                    return handle.accessToken();
                }
                throw ex;
            }
        }
        return handle.accessToken();
    }

    private String getAccessToken(WebClient client, ChannelProgressConfig config) {
        String cacheKey = config.apiBase() + "|" + config.appKey();
        long now = clock.millis();
        CachedToken cached = tokenCache.get(cacheKey);
        if (cached != null && now < cached.expiresAtMs() - TOKEN_REFRESH_LEAD_MS) {
            return cached.token();
        }
        synchronized (tokenCache) {
            now = clock.millis();
            cached = tokenCache.get(cacheKey);
            if (cached != null && now < cached.expiresAtMs() - TOKEN_REFRESH_LEAD_MS) {
                return cached.token();
            }
            CachedToken fresh = fetchAccessToken(client, config.appKey(), config.appSecret(), now);
            tokenCache.put(cacheKey, fresh);
            return fresh.token();
        }
    }

    private CachedToken fetchAccessToken(
            WebClient client, String appKey, String appSecret, long nowMs) {
        try {
            String raw =
                    client.post()
                            .uri("/v1.0/oauth2/accessToken")
                            .contentType(MediaType.APPLICATION_JSON)
                            .bodyValue(Map.of("appKey", appKey, "appSecret", appSecret))
                            .retrieve()
                            .bodyToMono(String.class)
                            .timeout(TIMEOUT)
                            .block(TIMEOUT);
            if (raw == null || raw.isBlank()) {
                throw new AiCardException("Empty DingTalk accessToken response", 502);
            }
            JsonNode root = objectMapper.readTree(raw);
            String token = root.path("accessToken").asText("");
            if (token.isBlank()) {
                throw new AiCardException("Missing accessToken in DingTalk response", 502);
            }
            long expireInSec = root.path("expireIn").asLong(DEFAULT_TOKEN_TTL_SECONDS);
            if (expireInSec <= 0) {
                expireInSec = DEFAULT_TOKEN_TTL_SECONDS;
            }
            return new CachedToken(token, nowMs + expireInSec * 1000L);
        } catch (AiCardException ex) {
            throw ex;
        } catch (WebClientResponseException ex) {
            throw new AiCardException(
                    "DingTalk accessToken failed: HTTP " + ex.getStatusCode().value(),
                    ex.getStatusCode().value(),
                    ex);
        } catch (Exception ex) {
            throw new AiCardException("DingTalk accessToken error: " + ex.getMessage(), 0, ex);
        }
    }

    private static String nonEmptyStreamingContent(String content, boolean isError) {
        if (content != null && !content.isBlank()) {
            return content;
        }
        return isError
                ? ChannelProgressFormatter.ERROR_FALLBACK_TEXT
                : ChannelProgressFormatter.INITIAL_CARD_TEXT;
    }

    private static PeerInfo parsePeer(OutboundAddress address) {
        if (address == null || address.to() == null) {
            return new PeerInfo(false, "");
        }
        String to = address.to();
        int sep = to.indexOf(':');
        if (sep < 0) {
            return new PeerInfo(false, to);
        }
        String rest = to.substring(sep + 1);
        int sep2 = rest.indexOf(':');
        if (sep2 < 0) {
            return new PeerInfo(false, rest);
        }
        String kind = rest.substring(0, sep2);
        String id = rest.substring(sep2 + 1);
        return new PeerInfo("GROUP".equalsIgnoreCase(kind), id);
    }

    private record PeerInfo(boolean isGroup, String peerId) {}
}
