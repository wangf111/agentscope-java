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

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.core.message.ContentBlock;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.FinishReasons;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import io.agentscope.core.model.ToolSchema;
import io.opentelemetry.api.GlobalOpenTelemetry;
import io.opentelemetry.api.trace.Span;
import io.opentelemetry.api.trace.Tracer;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import reactor.core.publisher.Flux;

/**
 * Adapter around a {@link Model} used for {@code ConversationCompactor} summarization.
 *
 * <p>Handles dataplane-level compaction invariants without modifying {@code agentscope-harness}:
 *
 * <ol>
 *   <li>Filters out non-text thinking blocks emitted by reasoning models so upstream {@code
 *       ConversationCompactor} accepts the text summary.
 *   <li>Uses a structured key-based fact list {@code {key, value, status}} for automatic and manual
 *       compactions: the model generates keys on first compaction and reuses keys on subsequent
 *       compactions to update, supersede, or delete facts; deterministic key-based merging restores
 *       omitted keys and falls back to append-only preservation on parse failure.
 *   <li>Enforces a configurable soft length cap derived from the model's context window (pruning
 *       oldest superseded items first; if active facts alone exceed the cap, keeps all active facts
 *       and emits a length-only OTel overflow alert without logging raw text).
 * </ol>
 */
public final class TextOnlyCompactionModel implements Model {

    private static final Logger log = LoggerFactory.getLogger(TextOnlyCompactionModel.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private static final String SUMMARY_OPEN = "<summary>";
    private static final String SUMMARY_CLOSE = "</summary>";
    private static final String INSTRUCTIONS_CLOSE = "</instructions>";
    private static final String FACT_PROMPT_MARKER = "Factual Conversation Compactor";
    private static final String KEY_SUFFIX_PREFIX = " 〔key: ";
    private static final String KEY_SUFFIX_CLOSE = "〕";
    private static final String SUPERSEDED_BADGE = "〔已作废〕";
    private static final String STATUS_ACTIVE = "active";
    private static final String STATUS_SUPERSEDED = "superseded";
    private static final String STATUS_DELETED = "deleted";

    static final String STRUCTURED_OUTPUT_APPENDIX =
            """

            OUTPUT FORMAT (STRICT JSON ARRAY ONLY — NO PROSE OUTSIDE JSON):
            Respond ONLY with a JSON array of fact objects:
            [{"key":"<stable_key>","value":"<concise factual statement>","status":"active|superseded|deleted"}]
            Rules:
            - "key": any non-empty stable string identifying the fact (you choose the key on first compaction).
            - "value": concise factual statement string (may be omitted when status is "deleted").
            - "status": must be "active", "superseded", or "deleted".
            - If <messages> contains an earlier <summary> whose lines end with 〔key: "..."〕, you MUST reuse the EXACT existing key string for the same fact:
              * Unchanged fact: keep the same key, value, and status="active".
              * Updated/corrected fact: keep the EXACT SAME key, put ONLY the latest value in "value", and set status="active" (or mark obsolete value as status="superseded").
              * Retracted/cancelled fact: keep the EXACT SAME key with status="deleted" (or status="superseded").
              * Only invent a new key for a genuinely new fact not covered by any existing key.
            - Respond ONLY with the raw JSON array.
            """;

    private final Model delegate;
    private final int maxSummaryCharsOverride;
    private final Tracer tracerOverride;

    private TextOnlyCompactionModel(Model delegate, int maxSummaryCharsOverride, Tracer tracer) {
        this.delegate = delegate;
        this.maxSummaryCharsOverride = maxSummaryCharsOverride;
        this.tracerOverride = tracer;
    }

    public static Model wrap(Model model) {
        return wrap(model, 0);
    }

    public static Model wrap(Model model, int maxSummaryChars) {
        if (model == null) {
            return null;
        }
        if (model instanceof TextOnlyCompactionModel existing
                && existing.maxSummaryCharsOverride == maxSummaryChars
                && existing.tracerOverride == null) {
            return existing;
        }
        Model inner = model instanceof TextOnlyCompactionModel existing ? existing.delegate : model;
        return new TextOnlyCompactionModel(inner, Math.max(0, maxSummaryChars), null);
    }

    static TextOnlyCompactionModel wrapForTest(Model model, int maxSummaryChars, Tracer tracer) {
        Model inner = model instanceof TextOnlyCompactionModel existing ? existing.delegate : model;
        return new TextOnlyCompactionModel(inner, Math.max(0, maxSummaryChars), tracer);
    }

    record FactEntry(String key, String value, String status) {}

    record ParsedPriorSummary(List<FactEntry> entries, boolean hadLegacyLines) {}

    @Override
    public Flux<ChatResponse> stream(
            List<Msg> messages, List<ToolSchema> tools, GenerateOptions options) {
        if (!isFactOnlySummaryPrompt(messages)) {
            return delegate.stream(messages, tools, options)
                    .map(TextOnlyCompactionModel::stripNonText);
        }

        String priorRaw = extractPriorSummaryFromPrompt(messages);
        ParsedPriorSummary priorParsed = parseRenderedSummary(priorRaw);
        List<Msg> augmentedMessages = augmentPromptMessages(messages, priorParsed);

        Flux<ChatResponse> textOnlyStream =
                delegate.stream(augmentedMessages, tools, options)
                        .map(TextOnlyCompactionModel::stripNonText);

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
                            String rawOutput = llmText.toString().strip();
                            if (rawOutput.isBlank()
                                    || FinishReasons.indicatesOutputLimit(
                                            lastFinish, lastMeta != null ? lastMeta : Map.of())) {
                                return Flux.fromIterable(responses);
                            }

                            int maxChars = resolveSummaryMaxChars();
                            String finalSummary =
                                    processModelOutput(priorParsed.entries(), rawOutput, maxChars);
                            if (finalSummary.isBlank()) {
                                return Flux.fromIterable(responses);
                            }

                            ChatResponse.Builder outBuilder =
                                    ChatResponse.builder()
                                            .content(
                                                    List.of(
                                                            TextBlock.builder()
                                                                    .text(finalSummary)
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
                            return Flux.just(outBuilder.build());
                        });
    }

    int resolveSummaryMaxChars() {
        if (maxSummaryCharsOverride > 0) {
            return maxSummaryCharsOverride;
        }
        return ContextCompactionProperties.activeOrDefault().resolveSummaryMaxChars(delegate);
    }

    String processModelOutput(List<FactEntry> priorEntries, String rawOutput, int maxChars) {
        List<FactEntry> parsed = parseModelJsonOutput(rawOutput);
        if (parsed != null) {
            List<FactEntry> merged = mergeFactsByKey(priorEntries, parsed);
            if (merged.isEmpty()) {
                return "";
            }
            return enforceSoftCapAndRender(merged, maxChars);
        }

        String fallback = buildParseFailureFallback(priorEntries, rawOutput);
        if (fallback.length() > maxChars) {
            recordOverflowAlert(fallback.length(), maxChars, priorEntries.size(), 0, true);
        }
        return fallback;
    }

    private String enforceSoftCapAndRender(List<FactEntry> entries, int maxChars) {
        List<FactEntry> working = new ArrayList<>(entries);
        String rendered = renderFacts(working);
        int droppedSuperseded = 0;

        while (rendered.length() > maxChars) {
            int idx = findFirstSupersededIndex(working);
            if (idx < 0) {
                break;
            }
            working.remove(idx);
            droppedSuperseded++;
            rendered = renderFacts(working);
        }

        if (rendered.length() > maxChars) {
            int activeCount = 0;
            for (FactEntry e : working) {
                if (STATUS_ACTIVE.equals(e.status())) {
                    activeCount++;
                }
            }
            recordOverflowAlert(rendered.length(), maxChars, activeCount, droppedSuperseded, false);
        }
        return rendered;
    }

    private static int findFirstSupersededIndex(List<FactEntry> entries) {
        for (int i = 0; i < entries.size(); i++) {
            if (STATUS_SUPERSEDED.equals(entries.get(i).status())) {
                return i;
            }
        }
        return -1;
    }

    private void recordOverflowAlert(
            int actualChars,
            int limitChars,
            int activeFacts,
            int droppedSuperseded,
            boolean fallbackMode) {
        log.warn(
                "Compaction summary exceeded soft cap with active facts retained:"
                        + " chars={}, limitChars={}, activeFacts={}, droppedSuperseded={},"
                        + " fallbackMode={}",
                actualChars,
                limitChars,
                activeFacts,
                droppedSuperseded,
                fallbackMode);
        try {
            Tracer tracer =
                    tracerOverride != null
                            ? tracerOverride
                            : GlobalOpenTelemetry.getTracer("io.agentscope.builder.contextopt");
            Span span = tracer.spanBuilder("compaction.summary.overflow").startSpan();
            try {
                span.setAttribute("gen_ai.operation.name", "chat");
                span.setAttribute("agentscope.structure.event", "compaction_summary_overflow");
                span.setAttribute("agentscope.structure.compaction_summary_overflow", true);
                span.setAttribute(
                        "agentscope.structure.compaction_summary_chars", (long) actualChars);
                span.setAttribute(
                        "agentscope.structure.compaction_summary_limit_chars", (long) limitChars);
                span.setAttribute(
                        "agentscope.structure.compaction_summary_active_facts", (long) activeFacts);
                span.setAttribute(
                        "agentscope.structure.compaction_summary_dropped_superseded",
                        (long) droppedSuperseded);
                span.setAttribute(
                        "agentscope.structure.compaction_summary_fallback_mode", fallbackMode);
            } finally {
                span.end();
            }
        } catch (Exception ex) {
            log.debug("Failed to record OTel compaction overflow alert: {}", ex.getMessage());
        }
    }

    static boolean isFactOnlySummaryPrompt(List<Msg> messages) {
        if (messages == null || messages.isEmpty()) {
            return false;
        }
        for (Msg m : messages) {
            if (m == null) {
                continue;
            }
            String t = m.getTextContent();
            if (t != null && t.contains(FACT_PROMPT_MARKER) && t.contains(INSTRUCTIONS_CLOSE)) {
                return true;
            }
        }
        return false;
    }

    static List<Msg> augmentPromptMessages(List<Msg> messages, ParsedPriorSummary priorParsed) {
        List<Msg> out = new ArrayList<>(messages.size());
        for (Msg m : messages) {
            if (m == null) {
                out.add(null);
                continue;
            }
            String t = m.getTextContent();
            if (t == null || !t.contains(FACT_PROMPT_MARKER) || !t.contains(INSTRUCTIONS_CLOSE)) {
                out.add(m);
                continue;
            }
            String updated = t;
            if (priorParsed != null
                    && priorParsed.hadLegacyLines()
                    && !priorParsed.entries().isEmpty()) {
                updated = replacePriorSummaryInPrompt(updated, renderFacts(priorParsed.entries()));
            }
            int instrClose = updated.indexOf(INSTRUCTIONS_CLOSE);
            if (instrClose >= 0) {
                updated =
                        updated.substring(0, instrClose)
                                + STRUCTURED_OUTPUT_APPENDIX
                                + updated.substring(instrClose);
            }
            out.add(
                    Msg.builder()
                            .id(m.getId())
                            .role(m.getRole())
                            .name(m.getName())
                            .content(TextBlock.builder().text(updated).build())
                            .build());
        }
        return out;
    }

    private static String replacePriorSummaryInPrompt(String promptText, String replacement) {
        int scopeStart = promptText.lastIndexOf("<messages>");
        if (scopeStart < 0) {
            scopeStart = 0;
        }
        int open = promptText.indexOf(SUMMARY_OPEN, scopeStart);
        if (open < 0) {
            return promptText;
        }
        int close = promptText.indexOf(SUMMARY_CLOSE, open + SUMMARY_OPEN.length());
        if (close < 0) {
            return promptText;
        }
        return promptText.substring(0, open + SUMMARY_OPEN.length())
                + "\n"
                + replacement
                + "\n"
                + promptText.substring(close);
    }

    /**
     * Extracts the inner text of any prior {@code <summary>...</summary>} block carried inside the
     * {@code <messages>...</messages>} section of a chained compaction prompt. Never truncates.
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
            int searchFrom = scopeStart;
            while (true) {
                int open = t.indexOf(SUMMARY_OPEN, searchFrom);
                if (open < 0) {
                    break;
                }
                int close = t.indexOf(SUMMARY_CLOSE, open + SUMMARY_OPEN.length());
                if (close < 0) {
                    break;
                }
                String inner = t.substring(open + SUMMARY_OPEN.length(), close).strip();
                if (!inner.isBlank() && !isEmptyBoilerplate(inner)) {
                    if (combined.length() > 0) {
                        combined.append("\n");
                    }
                    combined.append(inner);
                }
                searchFrom = close + SUMMARY_CLOSE.length();
            }
        }
        if (combined.length() == 0) {
            return null;
        }
        return combined.toString().strip();
    }

    /**
     * Parses a rendered {@code <summary>} body into structured {@link FactEntry} items. Any legacy
     * plain-text line without a {@code 〔key: "..."〕} suffix receives a deterministic non-colliding
     * temporary key ({@code legacy-1}, {@code legacy-2}, ...) so it participates in key-based merge
     * and migrates naturally on the next compaction.
     */
    static ParsedPriorSummary parseRenderedSummary(String priorSummary) {
        if (priorSummary == null || priorSummary.isBlank()) {
            return new ParsedPriorSummary(List.of(), false);
        }

        String[] rawLines = priorSummary.split("\\R");
        List<FactEntry> structuredPass = new ArrayList<>();
        Set<String> usedKeys = new LinkedHashSet<>();
        List<String> lineSlots = new ArrayList<>();
        Map<Integer, FactEntry> parsedByIdx = new LinkedHashMap<>();

        for (String raw : rawLines) {
            String trimmed = raw.strip();
            if (trimmed.isEmpty() || isEmptyBoilerplate(trimmed)) {
                continue;
            }
            int idx = lineSlots.size();
            lineSlots.add(trimmed);
            FactEntry parsed = tryParseRenderedLine(trimmed);
            if (parsed != null) {
                parsedByIdx.put(idx, parsed);
                usedKeys.add(parsed.key());
            }
        }

        boolean hadLegacy = false;
        int legacySeq = 1;
        Map<String, FactEntry> deduped = new LinkedHashMap<>();
        for (int i = 0; i < lineSlots.size(); i++) {
            FactEntry entry = parsedByIdx.get(i);
            if (entry == null) {
                hadLegacy = true;
                String candidate;
                do {
                    candidate = "legacy-" + legacySeq++;
                } while (usedKeys.contains(candidate));
                usedKeys.add(candidate);
                String val = stripLeadingBullet(lineSlots.get(i));
                if (val.isEmpty()) {
                    continue;
                }
                entry = new FactEntry(candidate, val, STATUS_ACTIVE);
            }
            deduped.put(entry.key(), entry);
        }
        structuredPass.addAll(deduped.values());
        return new ParsedPriorSummary(structuredPass, hadLegacy);
    }

    private static FactEntry tryParseRenderedLine(String line) {
        if (!line.endsWith(KEY_SUFFIX_CLOSE)) {
            return null;
        }
        int suffixIdx = line.lastIndexOf(KEY_SUFFIX_PREFIX);
        if (suffixIdx <= 0) {
            return null;
        }
        String keyJson =
                line.substring(
                                suffixIdx + KEY_SUFFIX_PREFIX.length(),
                                line.length() - KEY_SUFFIX_CLOSE.length())
                        .strip();
        String key;
        try {
            key = MAPPER.readValue(keyJson, String.class);
        } catch (Exception ex) {
            return null;
        }
        if (key == null || key.isBlank()) {
            return null;
        }
        String body = line.substring(0, suffixIdx);
        if (body.startsWith("- ")) {
            body = body.substring(2);
        } else if (body.startsWith("-")) {
            body = body.substring(1).stripLeading();
        }
        String status = STATUS_ACTIVE;
        if (body.startsWith(SUPERSEDED_BADGE)) {
            status = STATUS_SUPERSEDED;
            body = body.substring(SUPERSEDED_BADGE.length());
        }
        String value = unescapeValue(body).strip();
        if (value.isEmpty()) {
            return null;
        }
        return new FactEntry(key, value, status);
    }

    private static String stripLeadingBullet(String line) {
        String s = line.strip();
        if (s.startsWith("- ")) {
            return s.substring(2).strip();
        }
        if (s.startsWith("* ")) {
            return s.substring(2).strip();
        }
        if (s.startsWith("• ")) {
            return s.substring(2).strip();
        }
        return s;
    }

    /**
     * Strictly parses the model's JSON array output. Returns {@code null} on any syntax, schema,
     * status, or conflicting duplicate-key error so the caller triggers whole-response fallback.
     */
    static List<FactEntry> parseModelJsonOutput(String rawOutput) {
        if (rawOutput == null || rawOutput.isBlank()) {
            return null;
        }
        String cleaned = stripOuterCodeFence(rawOutput.strip());
        JsonNode root;
        try {
            root = MAPPER.readTree(cleaned);
        } catch (Exception ex) {
            return null;
        }
        if (root == null || !root.isArray()) {
            return null;
        }

        Map<String, FactEntry> byKey = new LinkedHashMap<>();
        for (JsonNode el : root) {
            if (el == null || !el.isObject()) {
                return null;
            }
            JsonNode keyNode = el.get("key");
            JsonNode statusNode = el.get("status");
            JsonNode valueNode = el.get("value");

            if (keyNode == null || !keyNode.isTextual()) {
                return null;
            }
            String key = keyNode.asText().strip();
            if (key.isEmpty()) {
                return null;
            }

            if (statusNode == null || !statusNode.isTextual()) {
                return null;
            }
            String status = statusNode.asText().strip();
            if (!STATUS_ACTIVE.equals(status)
                    && !STATUS_SUPERSEDED.equals(status)
                    && !STATUS_DELETED.equals(status)) {
                return null;
            }

            String value;
            if (STATUS_DELETED.equals(status)) {
                if (valueNode == null || valueNode.isNull()) {
                    value = "";
                } else if (valueNode.isTextual()) {
                    value = valueNode.asText().strip();
                } else {
                    return null;
                }
            } else {
                if (valueNode == null || !valueNode.isTextual()) {
                    return null;
                }
                value = valueNode.asText().strip();
                if (value.isEmpty()) {
                    return null;
                }
            }

            FactEntry entry = new FactEntry(key, value, status);
            FactEntry existing = byKey.get(key);
            if (existing != null) {
                if (!existing.equals(entry)) {
                    return null;
                }
                continue;
            }
            byKey.put(key, entry);
        }
        return new ArrayList<>(byKey.values());
    }

    static List<FactEntry> mergeFactsByKey(List<FactEntry> prior, List<FactEntry> incoming) {
        Map<String, FactEntry> merged = new LinkedHashMap<>();
        if (prior != null) {
            for (FactEntry e : prior) {
                if (e != null && !STATUS_DELETED.equals(e.status())) {
                    merged.put(e.key(), e);
                }
            }
        }
        if (incoming != null) {
            for (FactEntry e : incoming) {
                if (e == null) {
                    continue;
                }
                if (STATUS_DELETED.equals(e.status())) {
                    merged.remove(e.key());
                } else {
                    merged.put(e.key(), e);
                }
            }
        }
        return new ArrayList<>(merged.values());
    }

    static String renderFacts(List<FactEntry> entries) {
        if (entries == null || entries.isEmpty()) {
            return "";
        }
        StringBuilder sb = new StringBuilder();
        for (FactEntry e : entries) {
            if (e == null || STATUS_DELETED.equals(e.status())) {
                continue;
            }
            if (sb.length() > 0) {
                sb.append('\n');
            }
            sb.append("- ");
            if (STATUS_SUPERSEDED.equals(e.status())) {
                sb.append(SUPERSEDED_BADGE);
            }
            sb.append(escapeValue(e.value()));
            sb.append(KEY_SUFFIX_PREFIX);
            sb.append(encodeJsonString(e.key()));
            sb.append(KEY_SUFFIX_CLOSE);
        }
        return sb.toString();
    }

    static String buildParseFailureFallback(List<FactEntry> priorEntries, String rawOutput) {
        String fresh = rawOutput == null ? "" : rawOutput.strip();
        if (priorEntries == null || priorEntries.isEmpty()) {
            return fresh;
        }
        String priorRendered = renderFacts(priorEntries);
        if (fresh.isBlank() || isEmptyBoilerplate(fresh)) {
            return priorRendered;
        }

        Set<String> seen = new LinkedHashSet<>();
        List<String> outLines = new ArrayList<>();
        for (String line : priorRendered.split("\\R")) {
            String trimmed = line.strip();
            if (!trimmed.isEmpty()) {
                seen.add(normalizeLine(trimmed));
                outLines.add(trimmed);
            }
        }
        for (FactEntry e : priorEntries) {
            seen.add(normalizeLine(e.value()));
        }

        for (String line : fresh.split("\\R")) {
            String trimmed = line.strip();
            if (trimmed.isEmpty() || isEmptyBoilerplate(trimmed)) {
                continue;
            }
            String norm = normalizeLine(trimmed);
            if (norm.isEmpty() || seen.contains(norm)) {
                continue;
            }
            seen.add(norm);
            outLines.add(trimmed);
        }
        return String.join("\n", outLines);
    }

    private static String stripOuterCodeFence(String s) {
        String fence = "\u0060\u0060\u0060";
        if (!s.startsWith(fence)) {
            return s;
        }
        int firstNewline = s.indexOf('\n');
        if (firstNewline < 0) {
            return s;
        }
        int lastFence = s.lastIndexOf(fence);
        if (lastFence <= firstNewline) {
            return s;
        }
        String trailing = s.substring(lastFence + 3).strip();
        if (!trailing.isEmpty()) {
            return s;
        }
        return s.substring(firstNewline + 1, lastFence).strip();
    }

    private static String encodeJsonString(String s) {
        try {
            return MAPPER.writeValueAsString(s);
        } catch (Exception ex) {
            return "\"" + s.replace("\\", "\\\\").replace("\"", "\\\"") + "\"";
        }
    }

    static String escapeValue(String value) {
        if (value == null) {
            return "";
        }
        StringBuilder sb = new StringBuilder(value.length());
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            switch (c) {
                case '\\' -> sb.append("\\\\");
                case '\n' -> sb.append("\\n");
                case '\r' -> sb.append("\\r");
                default -> sb.append(c);
            }
        }
        return sb.toString().replace("</summary>", "<\\/summary>");
    }

    static String unescapeValue(String escaped) {
        if (escaped == null) {
            return "";
        }
        String restoredTag = escaped.replace("<\\/summary>", "</summary>");
        StringBuilder sb = new StringBuilder(restoredTag.length());
        for (int i = 0; i < restoredTag.length(); i++) {
            char c = restoredTag.charAt(i);
            if (c == '\\' && i + 1 < restoredTag.length()) {
                char next = restoredTag.charAt(i + 1);
                if (next == 'n') {
                    sb.append('\n');
                    i++;
                    continue;
                } else if (next == 'r') {
                    sb.append('\r');
                    i++;
                    continue;
                } else if (next == '\\') {
                    sb.append('\\');
                    i++;
                    continue;
                }
            }
            sb.append(c);
        }
        return sb.toString();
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
