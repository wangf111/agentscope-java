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

import io.agentscope.builder.runtime.config.ChannelConfigEntry;
import io.agentscope.builder.web.config.ChannelRuntimeCatalog;
import io.agentscope.core.message.Msg;
import io.agentscope.harness.agent.gateway.ChannelManager;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import io.agentscope.harness.agent.gateway.channel.PeerKind;
import java.time.Clock;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;

/**
 * Coordinates single-card true-streaming progress feedback on DingTalk:
 *
 * <ul>
 *   <li>When {@code mode=CARD} and AI Card template + credentials are configured, creates a single
 *       AI card on turn acceptance and streams thinking/tool/answer deltas in place (throttled to
 *       350–500ms, default 400ms), then finalizes with {@code isFinalize=true} + {@code
 *       flowStatus="3"} (or {@code isError=true} + {@code flowStatus="5"} on error).
 *   <li>When template/credentials are missing, create fails (e.g. 403), or legacy {@code receipt}
 *       mode is set, silently degrades to sending ONLY the final answer bubble (never sends a
 *       separate "已收到，正在思考…" receipt bubble).
 * </ul>
 */
@Component
public class ChannelProgressNotifier {

    private static final Logger log = LoggerFactory.getLogger(ChannelProgressNotifier.class);
    public static final long DEFAULT_CARD_UPDATE_MIN_INTERVAL_MS = 400L;

    private final ChannelManager channels;
    private final ChannelRuntimeCatalog catalog;
    private final DingTalkAiCardClient aiCardClient;
    private final long cardUpdateMinIntervalMs;
    private final Clock clock;

    @Autowired
    public ChannelProgressNotifier(
            ChannelManager channels,
            ChannelRuntimeCatalog catalog,
            DingTalkAiCardClient aiCardClient) {
        this(
                channels,
                catalog,
                aiCardClient,
                DEFAULT_CARD_UPDATE_MIN_INTERVAL_MS,
                Clock.systemUTC());
    }

    public ChannelProgressNotifier(
            ChannelManager channels,
            ChannelRuntimeCatalog catalog,
            DingTalkAiCardClient aiCardClient,
            long cardUpdateMinIntervalMs,
            Clock clock) {
        this.channels = channels;
        this.catalog = catalog;
        this.aiCardClient = aiCardClient;
        this.cardUpdateMinIntervalMs = Math.max(0L, cardUpdateMinIntervalMs);
        this.clock = clock == null ? Clock.systemUTC() : clock;
    }

    public ProgressSession startTurn(InboundMessage inbound) {
        if (inbound == null || inbound.channelId() == null) {
            return ProgressSession.noop();
        }
        ChannelConfigEntry entry = catalog != null ? catalog.get(inbound.channelId()) : null;
        ChannelProgressConfig config = ChannelProgressConfig.from(entry);
        if (config.mode() == ChannelProgressConfig.Mode.OFF) {
            return ProgressSession.noop();
        }
        // Group answers are delivered as a quoted Markdown reply on the original message. An AI
        // card would appear as a separate bubble and break that association.
        if (inbound.peer() != null && inbound.peer().kind() == PeerKind.GROUP) {
            return ProgressSession.noop();
        }
        OutboundAddress address = buildOutboundAddress(inbound);
        return new ProgressSession(
                config, inbound.channelId(), address, aiCardClient, cardUpdateMinIntervalMs, clock);
    }

    /**
     * Builds the outbound address for DingTalk AI Card delivery. For direct chats, prefers {@code
     * senderStaffId} metadata when available so {@code openSpaceId} resolves to {@code
     * dtv1.card//IM_ROBOT.<staffId>}.
     */
    public static OutboundAddress buildOutboundAddress(InboundMessage inbound) {
        String threadId = null;
        String senderStaffId = null;
        if (inbound.messages() != null) {
            for (Msg msg : inbound.messages()) {
                if (msg != null && msg.getMetadata() != null) {
                    Object rawThread = msg.getMetadata().get("channelThreadId");
                    if (rawThread != null && !String.valueOf(rawThread).isBlank()) {
                        threadId = String.valueOf(rawThread).trim();
                    }
                    Object rawStaff = msg.getMetadata().get("senderStaffId");
                    if (rawStaff != null && !String.valueOf(rawStaff).isBlank()) {
                        senderStaffId = String.valueOf(rawStaff).trim();
                    }
                }
            }
        }
        String peerId = inbound.peer().id();
        if (inbound.peer().kind() == PeerKind.DIRECT
                && senderStaffId != null
                && !senderStaffId.isBlank()) {
            peerId = senderStaffId;
        }
        String to = inbound.channelId() + ":" + inbound.peer().kind().name() + ":" + peerId;
        return new OutboundAddress(inbound.channelId(), inbound.accountId(), to, threadId);
    }

    public static final class ProgressSession {
        private final ChannelProgressConfig config;
        private final String channelId;
        private final OutboundAddress address;
        private final DingTalkAiCardClient aiCardClient;
        private final long cardUpdateMinIntervalMs;
        private final Clock clock;

        private final StringBuilder completedThinking = new StringBuilder();
        private final StringBuilder streamingThinking = new StringBuilder();
        private final StringBuilder streamingAnswer = new StringBuilder();
        private String completedAnswer = "";
        private final Map<String, ChannelProgressFormatter.ToolStep> toolSteps =
                new LinkedHashMap<>();
        private int syntheticToolSeq = 0;
        private boolean activeToolPending = false;
        private boolean turnError = false;
        private String turnErrorReason = "";

        private DingTalkAiCardClient.CardHandle cardHandle;
        private boolean cardActive = false;
        private boolean degradedToSingleReply = false;
        private long lastCardStreamAtMs = 0L;
        private String lastStreamedMarkdown = "";

        private ProgressSession(
                ChannelProgressConfig config,
                String channelId,
                OutboundAddress address,
                DingTalkAiCardClient aiCardClient,
                long cardUpdateMinIntervalMs,
                Clock clock) {
            this.config = config;
            this.channelId = channelId;
            this.address = address;
            this.aiCardClient = aiCardClient;
            this.cardUpdateMinIntervalMs = cardUpdateMinIntervalMs;
            this.clock = clock == null ? Clock.systemUTC() : clock;
        }

        public static ProgressSession noop() {
            return new ProgressSession(
                    ChannelProgressConfig.disabled(),
                    "",
                    null,
                    null,
                    DEFAULT_CARD_UPDATE_MIN_INTERVAL_MS,
                    Clock.systemUTC());
        }

        public synchronized void onTurnAccepted() {
            if (config.mode() == ChannelProgressConfig.Mode.OFF) {
                return;
            }
            if (config.mode() == ChannelProgressConfig.Mode.CARD) {
                if (aiCardClient != null && config.hasAiCardCredentials()) {
                    try {
                        cardHandle =
                                aiCardClient.createAndDeliver(
                                        config,
                                        address,
                                        ChannelProgressFormatter.INITIAL_CARD_TEXT);
                        cardActive = true;
                        lastCardStreamAtMs = clock.millis();
                        lastStreamedMarkdown = ChannelProgressFormatter.INITIAL_CARD_TEXT;
                        return;
                    } catch (Exception ex) {
                        log.warn(
                                "DingTalk AI Card createAndDeliver failed for channel={}, silently"
                                        + " degrading to single final reply: {}",
                                channelId,
                                ex.getMessage());
                        cardActive = false;
                        degradedToSingleReply = true;
                        return;
                    }
                }
                log.warn(
                        "DingTalk AI Card mode active without template/credentials for channel={},"
                                + " silently degrading to single final reply",
                        channelId);
                degradedToSingleReply = true;
                return;
            }
            degradedToSingleReply = true;
        }

        public synchronized void onEvent(String eventType, Map<String, Object> payload) {
            if (config.mode() == ChannelProgressConfig.Mode.OFF || eventType == null) {
                return;
            }
            boolean changed = false;
            boolean urgentStageTransition = false;

            if (SessionEventTypes.EVENT_START.equals(eventType)) {
                String targetType = payloadString(payload, "type");
                if (SessionEventTypes.AGENT_TOOL_USE.equals(targetType)) {
                    activeToolPending = true;
                    changed = true;
                    urgentStageTransition = true;
                }
            } else if (SessionEventTypes.EVENT_DELTA.equals(eventType)) {
                String targetType = payloadString(payload, "type");
                if (SessionEventTypes.AGENT_THINKING.equals(targetType)) {
                    String delta = payloadString(payload, "delta");
                    if (!delta.isEmpty()) {
                        streamingThinking.append(delta);
                        changed = true;
                    }
                } else if (SessionEventTypes.AGENT_MESSAGE.equals(targetType)) {
                    String delta = payloadString(payload, "delta");
                    if (!delta.isEmpty()) {
                        streamingAnswer.append(delta);
                        changed = true;
                    }
                }
                // Security invariant: NEVER read or surface event_delta for agent.tool_use (tool
                // arguments/inputs).
            } else if (SessionEventTypes.AGENT_THINKING.equals(eventType)) {
                String text = payloadText(payload);
                streamingThinking.setLength(0);
                if (!text.isBlank()) {
                    if (completedThinking.length() > 0) {
                        completedThinking.append("\n");
                    }
                    completedThinking.append(text.trim());
                    changed = true;
                }
            } else if (SessionEventTypes.AGENT_TOOL_USE.equals(eventType)
                    || SessionEventTypes.AGENT_MCP_TOOL_USE.equals(eventType)
                    || SessionEventTypes.AGENT_CUSTOM_TOOL_USE.equals(eventType)) {
                activeToolPending = false;
                String id = ChannelProgressFormatter.extractToolCallId(payload);
                String name = ChannelProgressFormatter.extractToolName(payload);
                String key = id.isEmpty() ? ("tool-" + (++syntheticToolSeq)) : id;
                toolSteps.put(
                        key,
                        new ChannelProgressFormatter.ToolStep(
                                key, name, ChannelProgressFormatter.ToolStatus.RUNNING));
                changed = true;
                urgentStageTransition = true;
            } else if (SessionEventTypes.AGENT_TOOL_RESULT.equals(eventType)
                    || SessionEventTypes.AGENT_MCP_TOOL_RESULT.equals(eventType)) {
                String id = ChannelProgressFormatter.extractToolCallId(payload);
                String name = ChannelProgressFormatter.extractToolName(payload);
                ChannelProgressFormatter.ToolStatus status =
                        ChannelProgressFormatter.extractToolResultStatus(payload);
                String key = id.isEmpty() ? findLastRunningKeyByName(name) : id;
                if (key != null && toolSteps.containsKey(key)) {
                    toolSteps.put(key, toolSteps.get(key).withStatus(status));
                } else {
                    String fallbackKey = id.isEmpty() ? ("tool-" + (++syntheticToolSeq)) : id;
                    toolSteps.put(
                            fallbackKey,
                            new ChannelProgressFormatter.ToolStep(fallbackKey, name, status));
                }
                changed = true;
            } else if (SessionEventTypes.AGENT_MESSAGE.equals(eventType)) {
                String text = payloadText(payload);
                streamingAnswer.setLength(0);
                if (!text.isBlank()) {
                    completedAnswer = text;
                    changed = true;
                }
            } else if (SessionEventTypes.SESSION_ERROR.equals(eventType)) {
                turnError = true;
                String msg = payloadString(payload, "message");
                if (msg.isBlank()) {
                    msg = payloadString(payload, "error");
                }
                turnErrorReason = msg;
            }

            if (changed && cardActive && cardHandle != null && aiCardClient != null) {
                long now = clock.millis();
                if (now - lastCardStreamAtMs >= cardUpdateMinIntervalMs
                        || (urgentStageTransition
                                && now - lastCardStreamAtMs >= cardUpdateMinIntervalMs / 2)) {
                    String markdown =
                            ChannelProgressFormatter.formatCardMarkdown(
                                    effectiveThinking(),
                                    new ArrayList<>(toolSteps.values()),
                                    activeToolPending,
                                    effectiveAnswer(),
                                    false,
                                    config.showThinkingSummary(),
                                    config.thinkingSummaryMaxChars(),
                                    config.aiCardMaxChars());
                    if (!markdown.equals(lastStreamedMarkdown)) {
                        try {
                            aiCardClient.streamUpdate(config, cardHandle, markdown, false, false);
                            lastCardStreamAtMs = now;
                            lastStreamedMarkdown = markdown;
                        } catch (Exception ex) {
                            log.warn(
                                    "DingTalk AI Card streaming update failed for channel={},"
                                            + " silently degrading to single final reply: {}",
                                    channelId,
                                    ex.getMessage());
                            cardActive = false;
                            degradedToSingleReply = true;
                        }
                    }
                }
            }
        }

        /**
         * Finalizes progress feedback and returns the text to send via the standard channel reply
         * path. Returns {@code ""} when the AI card finalized cleanly so the standard outbound
         * client sends ZERO duplicate messages (total bubbles = 1).
         */
        public synchronized String onFinalReply(String finalText) {
            String safeFinal = finalText == null ? "" : finalText;
            if (config.mode() == ChannelProgressConfig.Mode.OFF) {
                return safeFinal;
            }
            List<ChannelProgressFormatter.ToolStep> steps = new ArrayList<>(toolSteps.values());
            if (cardActive && cardHandle != null && aiCardClient != null) {
                if (turnError) {
                    String errorMarkdown =
                            ChannelProgressFormatter.formatErrorCardMarkdown(
                                    effectiveAnswer(),
                                    turnErrorReason.isBlank() ? safeFinal : turnErrorReason,
                                    config.aiCardMaxChars());
                    try {
                        aiCardClient.streamUpdate(config, cardHandle, errorMarkdown, true, true);
                        cardActive = false;
                        return "";
                    } catch (Exception ex) {
                        log.warn(
                                "DingTalk AI Card error finalize failed for channel={},"
                                        + " falling back to single reply: {}",
                                channelId,
                                ex.getMessage());
                        cardActive = false;
                        degradedToSingleReply = true;
                    }
                } else {
                    String answer = safeFinal.isBlank() ? effectiveAnswer() : safeFinal;
                    String markdown =
                            ChannelProgressFormatter.formatCardMarkdown(
                                    effectiveThinking(),
                                    steps,
                                    false,
                                    answer,
                                    true,
                                    config.showThinkingSummary(),
                                    config.thinkingSummaryMaxChars(),
                                    config.aiCardMaxChars());
                    try {
                        aiCardClient.streamUpdate(config, cardHandle, markdown, true, false);
                        cardActive = false;
                        return "";
                    } catch (Exception ex) {
                        log.warn(
                                "DingTalk AI Card finalize failed for channel={}, falling back to"
                                        + " single reply: {}",
                                channelId,
                                ex.getMessage());
                        cardActive = false;
                        degradedToSingleReply = true;
                    }
                }
            }
            return ChannelProgressFormatter.formatFinalReply(
                    safeFinal,
                    effectiveThinking(),
                    steps,
                    config.showThinkingSummary(),
                    config.thinkingSummaryMaxChars());
        }

        /**
         * Finalizes an active AI card with {@code isError=true} and non-empty Chinese error text
         * (+ best-effort {@code flowStatus="5"}) when the turn throws an unexpected exception.
         */
        public synchronized void onTurnError(Throwable error) {
            if (!cardActive || cardHandle == null || aiCardClient == null) {
                return;
            }
            String reason = error != null && error.getMessage() != null ? error.getMessage() : "";
            String errorMarkdown =
                    ChannelProgressFormatter.formatErrorCardMarkdown(
                            effectiveAnswer(), reason, config.aiCardMaxChars());
            try {
                aiCardClient.streamUpdate(config, cardHandle, errorMarkdown, true, true);
            } catch (Exception ex) {
                log.warn(
                        "DingTalk AI Card exception finalize failed for channel={}: {}",
                        channelId,
                        ex.getMessage());
            } finally {
                cardActive = false;
            }
        }

        public synchronized boolean isNoop() {
            return config.mode() == ChannelProgressConfig.Mode.OFF;
        }

        public synchronized boolean isCardActive() {
            return cardActive;
        }

        public synchronized boolean isDegradedToSingleReply() {
            return degradedToSingleReply;
        }

        private String effectiveThinking() {
            if (completedThinking.length() == 0) {
                return streamingThinking.toString();
            }
            if (streamingThinking.length() == 0) {
                return completedThinking.toString();
            }
            return completedThinking + "\n" + streamingThinking;
        }

        private String effectiveAnswer() {
            if (streamingAnswer.length() > 0) {
                return streamingAnswer.toString();
            }
            return completedAnswer;
        }

        private String findLastRunningKeyByName(String name) {
            String candidate = null;
            for (Map.Entry<String, ChannelProgressFormatter.ToolStep> e : toolSteps.entrySet()) {
                if (e.getValue().status() == ChannelProgressFormatter.ToolStatus.RUNNING
                        && e.getValue().name().equals(name)) {
                    candidate = e.getKey();
                }
            }
            return candidate;
        }

        private static String payloadText(Map<String, Object> payload) {
            return payloadString(payload, "text");
        }

        private static String payloadString(Map<String, Object> payload, String key) {
            if (payload == null) {
                return "";
            }
            Object v = payload.get(key);
            return v == null ? "" : String.valueOf(v);
        }
    }
}
