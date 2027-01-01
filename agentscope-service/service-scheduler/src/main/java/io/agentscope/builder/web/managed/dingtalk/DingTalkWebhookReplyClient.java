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
package io.agentscope.builder.web.managed.dingtalk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.net.URI;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.springframework.http.MediaType;
import org.springframework.http.client.reactive.ReactorClientHttpConnector;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;
import reactor.netty.http.client.HttpClient;

/**
 * Sends DingTalk group replies via the inbound {@code sessionWebhook} URL with top-level {@code
 * at.atUserIds} and {@code @<senderStaffId>} in the body so DingTalk delivers a real @ mention.
 */
public final class DingTalkWebhookReplyClient {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final Duration TIMEOUT = Duration.ofSeconds(10);

    private final WebClient webClient;

    public DingTalkWebhookReplyClient() {
        this(
                WebClient.builder()
                        .clientConnector(
                                new ReactorClientHttpConnector(
                                        HttpClient.create().followRedirect(false)))
                        .build());
    }

    DingTalkWebhookReplyClient(WebClient webClient) {
        this.webClient = webClient;
    }

    public Mono<Void> sendGroupReply(
            String sessionWebhook, String staffId, String displayName, String rawText) {
        if (sessionWebhook == null
                || sessionWebhook.isBlank()
                || staffId == null
                || staffId.isBlank()
                || rawText == null
                || rawText.isBlank()) {
            return Mono.error(new IllegalArgumentException("Missing webhook reply arguments"));
        }
        Map<String, Object> body = buildPayload(staffId.trim(), displayName, rawText);
        return webClient
                .post()
                .uri(URI.create(sessionWebhook.trim()))
                .contentType(MediaType.APPLICATION_JSON)
                .bodyValue(body)
                .retrieve()
                .bodyToMono(String.class)
                .defaultIfEmpty("")
                .timeout(TIMEOUT)
                .flatMap(DingTalkWebhookReplyClient::verifyResponse);
    }

    static Map<String, Object> buildPayload(String staffId, String displayName, String rawText) {
        boolean markdown = looksLikeMarkdown(rawText);
        String formatted =
                DingTalkGroupAskerMention.formatWebhookBody(
                        staffId, displayName, rawText, markdown);
        Map<String, Object> body = new LinkedHashMap<>();
        if (markdown) {
            body.put("msgtype", "markdown");
            Map<String, Object> md = new LinkedHashMap<>();
            md.put("title", "Agent");
            md.put("text", formatted);
            body.put("markdown", md);
        } else {
            body.put("msgtype", "text");
            Map<String, Object> text = new LinkedHashMap<>();
            text.put("content", formatted);
            body.put("text", text);
        }
        Map<String, Object> at = new LinkedHashMap<>();
        at.put("atUserIds", List.of(staffId));
        at.put("isAtAll", false);
        body.put("at", at);
        return body;
    }

    private static Mono<Void> verifyResponse(String rawBody) {
        if (rawBody == null || rawBody.isBlank()) {
            return Mono.empty();
        }
        try {
            JsonNode node = MAPPER.readTree(rawBody);
            JsonNode errcode = node.get("errcode");
            if (errcode != null && errcode.isNumber() && errcode.asInt() != 0) {
                return Mono.error(
                        new IllegalStateException(
                                "DingTalk sessionWebhook rejected with errcode="
                                        + errcode.asInt()));
            }
            return Mono.empty();
        } catch (Exception ex) {
            return Mono.empty();
        }
    }

    static boolean looksLikeMarkdown(String text) {
        return text.contains("\n")
                || text.contains("**")
                || text.contains("\u0060\u0060\u0060")
                || text.contains("[");
    }
}
