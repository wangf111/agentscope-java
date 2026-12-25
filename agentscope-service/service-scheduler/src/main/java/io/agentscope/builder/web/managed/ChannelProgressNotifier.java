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
import io.agentscope.core.message.MsgRole;
import io.agentscope.harness.agent.gateway.ChannelManager;
import io.agentscope.harness.agent.gateway.channel.Channel;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.stereotype.Component;

/**
 * Coordinates per-turn progress feedback (instant receipt, thinking/tool step tracking, and
 * optional DingTalk AI Card streaming with seamless fallback to {@code receipt} mode).
 */
@Component
public class ChannelProgressNotifier {

    private static final Logger log = LoggerFactory.getLogger(ChannelProgressNotifier.class);
    private static final long CARD_UPDATE_MIN_INTERVAL_MS = 350L;

    private final ChannelManager channels;
    private final ChannelRuntimeCatalog catalog;
    private final DingTalkAiCardClient aiCardClient;

    public ChannelProgressNotifier(
            ChannelManager channels,
            ChannelRuntimeCatalog catalog,
            DingTalkAiCardClient aiCardClient) {
        this.channels = channels;
        this.catalog = catalog;
        this.aiCardClient = aiCardClient;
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
        OutboundAddress address = buildOutboundAddress(inbound);
        return new ProgressSession(config, inbound.channelId(), address, channels, aiCardClient);
    }

    public static OutboundAddress buildOutboundAddress(InboundMessage inbound) {
        String threadId = null;
        if (inbound.messages() != null) {
            for (Msg msg : inbound.messages()) {
                if (msg != null && msg.getMetadata() != null) {
                    Object raw = msg.getMetadata().get("channelThreadId");
                    if (raw != null && !String.valueOf(raw).isBlank()) {
                        threadId = String.valueOf(raw).trim();
                    }
                }
            }
        }
        String to =
                inbound.channelId()
                        + ":"
                        + inbound.peer().kind().name()
                        + ":"
                        + inbound.peer().id();
        return new OutboundAddress(inbound.channelId(), inbound.accountId(), to, threadId);
    }

    public static final class ProgressSession {
        private final ChannelProgressConfig config;
        private final String channelId;
        private final OutboundAddress address;
        private final ChannelManager channels;
        private final DingTalkAiCardClient aiCardClient;

        private final StringBuilder thinkingBuffer = new StringBuilder();
        private final Map<String, ChannelProgressFormatter.ToolStep> toolSteps =
                new LinkedHashMap<>();
        private int syntheticToolSeq = 0;

        private DingTalkAiCardClient.CardHandle cardHandle;
        private boolean cardActive = false;
        private boolean degradedToReceipt = false;
        private boolean receiptSent = false;
        private long lastCardStreamAtMs = 0L;

        private ProgressSession(
                ChannelProgressConfig config,
                String channelId,
                OutboundAddress address,
                ChannelManager channels,
                DingTalkAiCardClient aiCardClient) {
            this.config = config;
            this.channelId = channelId;
            this.address = address;
            this.channels = channels;
            this.aiCardClient = aiCardClient;
        }

        public static ProgressSession noop() {
            return new ProgressSession(ChannelProgressConfig.disabled(), "", null, null, null);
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
                                        config, address, ChannelProgressFormatter.RECEIPT_TEXT);
                        cardActive = true;
                        lastCardStreamAtMs = System.currentTimeMillis();
                        return;
                    } catch (Exception ex) {
                        log.warn(
                                "DingTalk AI Card createAndDeliver failed for channel={}, falling"
                                        + " back to receipt mode: {}",
                                channelId,
                                ex.getMessage());
                        cardActive = false;
                        degradedToReceipt = true;
                    }
                } else {
                    log.warn(
                            "DingTalk AI Card mode enabled without complete template/credentials"
                                    + " for channel={}, falling back to receipt mode",
                            channelId);
                    degradedToReceipt = true;
                }
            }
            sendReceiptOnce();
        }

        public synchronized void onEvent(String eventType, Map<String, Object> payload) {
            if (config.mode() == ChannelProgressConfig.Mode.OFF || eventType == null) {
                return;
            }
            boolean changed = false;
            if (SessionEventTypes.AGENT_THINKING.equals(eventType)) {
                String text = payloadText(payload);
                if (!text.isBlank()) {
                    if (thinkingBuffer.length() > 0) {
                        thinkingBuffer.append("\n");
                    }
                    thinkingBuffer.append(text.trim());
                    changed = true;
                }
            } else if (SessionEventTypes.AGENT_TOOL_USE.equals(eventType)
                    || SessionEventTypes.AGENT_MCP_TOOL_USE.equals(eventType)
                    || SessionEventTypes.AGENT_CUSTOM_TOOL_USE.equals(eventType)) {
                String id = ChannelProgressFormatter.extractToolCallId(payload);
                String name = ChannelProgressFormatter.extractToolName(payload);
                String key = id.isEmpty() ? ("tool-" + (++syntheticToolSeq)) : id;
                toolSteps.put(
                        key,
                        new ChannelProgressFormatter.ToolStep(
                                key, name, ChannelProgressFormatter.ToolStatus.RUNNING));
                changed = true;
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
            }

            if (changed && cardActive && cardHandle != null && aiCardClient != null) {
                long now = System.currentTimeMillis();
                if (now - lastCardStreamAtMs >= CARD_UPDATE_MIN_INTERVAL_MS) {
                    String markdown =
                            ChannelProgressFormatter.formatCardMarkdown(
                                    thinkingBuffer.toString(),
                                    new ArrayList<>(toolSteps.values()),
                                    "",
                                    false,
                                    config.showThinkingSummary(),
                                    config.thinkingSummaryMaxChars());
                    try {
                        aiCardClient.streamUpdate(config, cardHandle, markdown, false);
                        lastCardStreamAtMs = now;
                    } catch (Exception ex) {
                        log.warn(
                                "DingTalk AI Card streaming update failed for channel={}, degrading"
                                        + " to receipt fallback: {}",
                                channelId,
                                ex.getMessage());
                        cardActive = false;
                        degradedToReceipt = true;
                    }
                }
            }
        }

        /**
         * Finalizes progress feedback and returns the text to send via the standard channel reply
         * path. Returns {@code ""} when the AI card finalized cleanly so the standard outbound
         * client skips sending a duplicate reply.
         */
        public synchronized String onFinalReply(String finalText) {
            String safeFinal = finalText == null ? "" : finalText;
            if (config.mode() == ChannelProgressConfig.Mode.OFF) {
                return safeFinal;
            }
            List<ChannelProgressFormatter.ToolStep> steps = new ArrayList<>(toolSteps.values());
            if (cardActive && cardHandle != null && aiCardClient != null) {
                String markdown =
                        ChannelProgressFormatter.formatCardMarkdown(
                                thinkingBuffer.toString(),
                                steps,
                                safeFinal,
                                true,
                                config.showThinkingSummary(),
                                config.thinkingSummaryMaxChars());
                try {
                    aiCardClient.streamUpdate(config, cardHandle, markdown, true);
                    return "";
                } catch (Exception ex) {
                    log.warn(
                            "DingTalk AI Card finalize failed for channel={}, falling back to"
                                    + " standard single reply: {}",
                            channelId,
                            ex.getMessage());
                    cardActive = false;
                    degradedToReceipt = true;
                }
            }
            return ChannelProgressFormatter.formatFinalReply(
                    safeFinal,
                    thinkingBuffer.toString(),
                    steps,
                    config.showThinkingSummary(),
                    config.thinkingSummaryMaxChars());
        }

        public boolean isNoop() {
            return config.mode() == ChannelProgressConfig.Mode.OFF;
        }

        public synchronized boolean isCardActive() {
            return cardActive;
        }

        public synchronized boolean isDegradedToReceipt() {
            return degradedToReceipt;
        }

        private void sendReceiptOnce() {
            if (receiptSent || channels == null || address == null) {
                return;
            }
            receiptSent = true;
            try {
                Optional<Channel> channelOpt = channels.getChannel(channelId);
                if (channelOpt.isEmpty()) {
                    log.debug("Skipping progress receipt: channel {} not registered", channelId);
                    return;
                }
                Msg receiptMsg =
                        Msg.builder()
                                .role(MsgRole.ASSISTANT)
                                .textContent(ChannelProgressFormatter.RECEIPT_TEXT)
                                .build();
                channelOpt.get().deliver(address, List.of(receiptMsg));
            } catch (Exception ex) {
                log.warn(
                        "Failed to deliver instant receipt on channel={}: {}",
                        channelId,
                        ex.getMessage());
            }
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
            if (payload == null) {
                return "";
            }
            Object t = payload.get("text");
            return t == null ? "" : String.valueOf(t);
        }
    }
}
