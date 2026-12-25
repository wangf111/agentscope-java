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
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.UUID;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.http.MediaType;
import org.springframework.stereotype.Component;
import org.springframework.web.reactive.function.client.WebClient;
import org.springframework.web.reactive.function.client.WebClientResponseException;

/**
 * Standalone client for DingTalk AI Card streaming OpenAPI:
 *
 * <ul>
 *   <li>{@code POST /v1.0/oauth2/accessToken}
 *   <li>{@code POST /v1.0/card/ai/instances/createAndDeliver}
 *   <li>{@code PUT /v1.0/card/streaming}
 * </ul>
 *
 * <p>Any non-2xx status (such as {@code 403} missing card permission) or network failure raises
 * {@link AiCardException} so {@link ChannelProgressNotifier} can degrade seamlessly to {@code
 * receipt} mode.
 */
@Component
public class DingTalkAiCardClient {

    private static final Duration TIMEOUT = Duration.ofSeconds(8);

    private final WebClient.Builder webClientBuilder;
    private final ObjectMapper objectMapper;

    @Autowired
    public DingTalkAiCardClient(ObjectMapper objectMapper) {
        this(WebClient.builder(), objectMapper);
    }

    public DingTalkAiCardClient(WebClient.Builder webClientBuilder, ObjectMapper objectMapper) {
        this.webClientBuilder = webClientBuilder;
        this.objectMapper = objectMapper;
    }

    public record CardHandle(String outTrackId, String accessToken) {}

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
        String token = fetchAccessToken(client, config.appKey(), config.appSecret());
        PeerInfo peer = parsePeer(address);
        String outTrackId = "as_card_" + UUID.randomUUID().toString().replace("-", "");

        Map<String, Object> cardParamMap = new LinkedHashMap<>();
        cardParamMap.put(config.aiCardContentKey(), initialContent == null ? "" : initialContent);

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
                    .uri("/v1.0/card/ai/instances/createAndDeliver")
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

    public void streamUpdate(
            ChannelProgressConfig config, CardHandle handle, String content, boolean isFinalize) {
        if (config == null || handle == null) {
            throw new AiCardException("Missing AI Card handle", 400);
        }
        WebClient client = webClientBuilder.baseUrl(config.apiBase()).build();
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("outTrackId", handle.outTrackId());
        body.put("guid", UUID.randomUUID().toString());
        body.put("key", config.aiCardContentKey());
        body.put("content", content == null ? "" : content);
        body.put("isFull", true);
        body.put("isFinalize", isFinalize);
        body.put("isError", false);

        try {
            client.put()
                    .uri("/v1.0/card/streaming")
                    .header("x-acs-dingtalk-access-token", handle.accessToken())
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
    }

    private String fetchAccessToken(WebClient client, String appKey, String appSecret) {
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
            return token;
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
