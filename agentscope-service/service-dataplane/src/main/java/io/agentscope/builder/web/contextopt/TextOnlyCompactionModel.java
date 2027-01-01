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
package io.agentscope.builder.web.contextopt;

import io.agentscope.core.message.ContentBlock;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import io.agentscope.core.model.ToolSchema;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import reactor.core.publisher.Flux;

/**
 * Adapter around a {@link Model} used for {@code ConversationCompactor} summarization.
 *
 * <p>Handles two dataplane-level compaction invariants without modifying {@code agentscope-harness}:
 *
 * <ol>
 *   <li>Filters out non-text thinking blocks emitted by reasoning models so upstream {@code
 *       ConversationCompactor} accepts the text summary.
 *   <li>Deterministically preserves any prior {@code <summary>...</summary>} checkpoint present in
 *       chained compaction inputs and merges net-new lines from the LLM summary, preventing
 *       lightweight models from dropping earlier confirmed facts across repeated compactions.
 * </ol>
 */
public final class TextOnlyCompactionModel implements Model {

    private static final String SUMMARY_OPEN = "<summary>";
    private static final String SUMMARY_CLOSE = "</summary>";
    private static final int MAX_PRESERVED_PRIOR_CHARS = 3200;
    private static final int MAX_MERGED_SUMMARY_CHARS = 4800;

    private final Model delegate;

    private TextOnlyCompactionModel(Model delegate) {
        this.delegate = delegate;
    }

    public static Model wrap(Model model) {
        if (model == null || model instanceof TextOnlyCompactionModel) {
            return model;
        }
        return new TextOnlyCompactionModel(model);
    }

    @Override
    public Flux<ChatResponse> stream(
            List<Msg> messages, List<ToolSchema> tools, GenerateOptions options) {
        String priorSummary = extractPriorSummaryFromPrompt(messages);
        Flux<ChatResponse> textOnlyStream =
                delegate.stream(messages, tools, options)
                        .map(TextOnlyCompactionModel::stripNonText);

        if (priorSummary == null || priorSummary.isBlank()) {
            return textOnlyStream;
        }

        return textOnlyStream
                .collectList()
                .flatMapMany(
                        responses -> {
                            StringBuilder llmText = new StringBuilder();
                            String lastId = null;
                            String lastFinish = null;
                            Map<String, Object> lastMeta = null;
                            io.agentscope.core.model.ChatUsage lastUsage = null;
                            for (ChatResponse resp : responses) {
                                if (resp == null) {
                                    continue;
                                }
                                if (resp.getId() != null) {
                                    lastId = resp.getId();
                                }
                                if (resp.getFinishReason() != null
                                        && !resp.getFinishReason().isBlank()) {
                                    lastFinish = resp.getFinishReason();
                                }
                                if (resp.getMetadata() != null && !resp.getMetadata().isEmpty()) {
                                    lastMeta = resp.getMetadata();
                                }
                                if (resp.getUsage() != null) {
                                    lastUsage = resp.getUsage();
                                }
                                if (resp.getContent() != null) {
                                    for (ContentBlock b : resp.getContent()) {
                                        if (b instanceof TextBlock tb && tb.getText() != null) {
                                            llmText.append(tb.getText());
                                        }
                                    }
                                }
                            }
                            String newSummary = llmText.toString().strip();
                            if (newSummary.isBlank()) {
                                return Flux.fromIterable(responses);
                            }
                            String merged = mergePriorAndNewSummary(priorSummary, newSummary);
                            ChatResponse.Builder outBuilder =
                                    ChatResponse.builder()
                                            .content(
                                                    List.of(
                                                            TextBlock.builder()
                                                                    .text(merged)
                                                                    .build()));
                            if (lastId != null) {
                                outBuilder.id(lastId);
                            }
                            if (lastUsage != null) {
                                outBuilder.usage(lastUsage);
                            }
                            if (lastMeta != null) {
                                outBuilder.metadata(lastMeta);
                            }
                            if (lastFinish != null) {
                                outBuilder.finishReason(lastFinish);
                            }
                            ChatResponse out = outBuilder.build();
                            return Flux.just(out);
                        });
    }

    private static ChatResponse stripNonText(ChatResponse resp) {
        List<ContentBlock> content = resp.getContent();
        if (content == null || content.isEmpty()) {
            return resp;
        }
        boolean hasNonText = content.stream().anyMatch(b -> !(b instanceof TextBlock));
        if (!hasNonText) {
            return resp;
        }
        List<ContentBlock> textOnly = content.stream().filter(b -> b instanceof TextBlock).toList();
        return ChatResponse.builder()
                .id(resp.getId())
                .content(textOnly)
                .usage(resp.getUsage())
                .metadata(resp.getMetadata())
                .finishReason(resp.getFinishReason())
                .build();
    }

    /**
     * Extracts the inner text of any prior {@code <summary>...</summary>} block carried inside the
     * {@code <messages>...</messages>} section of a chained compaction prompt.
     */
    static String extractPriorSummaryFromPrompt(List<Msg> messages) {
        if (messages == null || messages.isEmpty()) {
            return null;
        }
        StringBuilder combined = new StringBuilder();
        for (Msg m : messages) {
            if (m == null) {
                continue;
            }
            String t = m.getTextContent();
            if (t == null || t.isBlank()) {
                continue;
            }
            int scopeStart = 0;
            int msgTag = t.lastIndexOf("<messages>");
            if (msgTag >= 0) {
                scopeStart = msgTag;
            }
            int open = t.indexOf(SUMMARY_OPEN, scopeStart);
            if (open < 0) {
                continue;
            }
            int close = t.indexOf(SUMMARY_CLOSE, open + SUMMARY_OPEN.length());
            if (close < 0) {
                continue;
            }
            String inner = t.substring(open + SUMMARY_OPEN.length(), close).strip();
            if (!inner.isBlank() && !isEmptyBoilerplate(inner)) {
                if (combined.length() > 0) {
                    combined.append("\n");
                }
                combined.append(inner);
            }
        }
        if (combined.length() == 0) {
            return null;
        }
        String result = combined.toString().strip();
        if (result.length() > MAX_PRESERVED_PRIOR_CHARS) {
            result = result.substring(0, MAX_PRESERVED_PRIOR_CHARS).strip();
        }
        return result;
    }

    /**
     * Deterministically preserves all lines from {@code priorSummary} verbatim at the top and
     * appends only net-new, non-duplicate lines from {@code newSummary}.
     */
    static String mergePriorAndNewSummary(String priorSummary, String newSummary) {
        String prior = priorSummary == null ? "" : priorSummary.strip();
        String fresh = newSummary == null ? "" : newSummary.strip();
        if (prior.isBlank()) {
            return fresh;
        }
        if (fresh.isBlank() || isEmptyBoilerplate(fresh)) {
            return prior;
        }

        Set<String> seenNormalized = new LinkedHashSet<>();
        List<String> outLines = new ArrayList<>();
        for (String line : prior.split("\\R")) {
            String trimmed = line.strip();
            if (trimmed.isEmpty()) {
                continue;
            }
            seenNormalized.add(normalizeLine(trimmed));
            outLines.add(trimmed);
        }

        List<String> addedLines = new ArrayList<>();
        for (String line : fresh.split("\\R")) {
            String trimmed = line.strip();
            if (trimmed.isEmpty() || isEmptyBoilerplate(trimmed)) {
                continue;
            }
            String norm = normalizeLine(trimmed);
            if (norm.isEmpty() || seenNormalized.contains(norm)) {
                continue;
            }
            seenNormalized.add(norm);
            addedLines.add(trimmed);
        }

        if (addedLines.isEmpty()) {
            return String.join("\n", outLines);
        }

        StringBuilder sb = new StringBuilder(String.join("\n", outLines));
        for (String add : addedLines) {
            if (sb.length() + add.length() + 1 > MAX_MERGED_SUMMARY_CHARS) {
                break;
            }
            sb.append('\n').append(add);
        }
        return sb.toString();
    }

    private static String normalizeLine(String line) {
        return line.toLowerCase(Locale.ROOT).replaceAll("[\\s\\-*#•·:：,，.。;；]+", "").trim();
    }

    private static boolean isEmptyBoilerplate(String s) {
        String lower = s.toLowerCase(Locale.ROOT);
        return lower.contains("no earlier conversation exists to summarize")
                || lower.contains("no confirmed facts, decisions, artifacts, or open items");
    }

    @Override
    public String getModelName() {
        return delegate.getModelName();
    }

    @Override
    public int getContextWindowSize() {
        return delegate.getContextWindowSize();
    }
}
