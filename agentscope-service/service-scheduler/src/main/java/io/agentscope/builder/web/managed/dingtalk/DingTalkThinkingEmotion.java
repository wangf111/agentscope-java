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

import io.agentscope.extensions.channel.dingtalk.DingTalkAccessTokenProvider;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.MediaType;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

/**
 * Attaches and recalls the DingTalk {@code 🤔思考中} text emotion on the original user message.
 * Failures are swallowed so a missing reaction never blocks the answer.
 */
public final class DingTalkThinkingEmotion {

    private static final Logger log = LoggerFactory.getLogger(DingTalkThinkingEmotion.class);
    static final String THINKING_NAME = "🤔思考中";
    static final String THINKING_EMOTION_ID = "2659900";
    static final String THINKING_BACKGROUND_ID = "im_bg_1";

    private final WebClient client;
    private final DingTalkAccessTokenProvider tokenProvider;
    private final String robotCode;

    public DingTalkThinkingEmotion(
            String apiBase, DingTalkAccessTokenProvider tokenProvider, String robotCode) {
        this.client = WebClient.builder().baseUrl(apiBase).build();
        this.tokenProvider = tokenProvider;
        this.robotCode = robotCode;
    }

    public Mono<Void> attach(String openMsgId, String openConversationId) {
        return send("/v1.0/robot/emotion/reply", openMsgId, openConversationId);
    }

    public Mono<Void> recall(String openMsgId, String openConversationId) {
        return send("/v1.0/robot/emotion/recall", openMsgId, openConversationId);
    }

    private Mono<Void> send(String path, String openMsgId, String openConversationId) {
        if (isBlank(openMsgId) || isBlank(openConversationId) || isBlank(robotCode)) {
            return Mono.empty();
        }
        Map<String, Object> textEmotion = new LinkedHashMap<>();
        textEmotion.put("emotionId", THINKING_EMOTION_ID);
        textEmotion.put("emotionName", THINKING_NAME);
        textEmotion.put("text", THINKING_NAME);
        textEmotion.put("backgroundId", THINKING_BACKGROUND_ID);
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("robotCode", robotCode);
        body.put("openMsgId", openMsgId.trim());
        body.put("openConversationId", openConversationId.trim());
        body.put("emotionType", 2);
        body.put("emotionName", THINKING_NAME);
        body.put("textEmotion", textEmotion);
        return Mono.defer(tokenProvider::token)
                .flatMap(
                        token ->
                                client.post()
                                        .uri(path)
                                        .header("x-acs-dingtalk-access-token", token)
                                        .contentType(MediaType.APPLICATION_JSON)
                                        .bodyValue(body)
                                        .retrieve()
                                        .bodyToMono(String.class)
                                        .timeout(Duration.ofSeconds(5))
                                        .then())
                .onErrorResume(
                        err -> {
                            log.warn(
                                    "DingTalk thinking emotion {} failed: {}",
                                    path,
                                    err.getClass().getSimpleName());
                            return Mono.empty();
                        });
    }

    private static boolean isBlank(String value) {
        return value == null || value.isBlank();
    }
}
