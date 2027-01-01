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

import io.agentscope.core.model.Model;
import io.agentscope.harness.agent.memory.compaction.CompactionConfig;
import io.agentscope.harness.agent.memory.compaction.ToolResultEvictionConfig;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/** Configurable context compaction &amp; large-tool-result eviction tuning for managed sessions. */
@Component
public class ContextCompactionProperties {

    private static final Logger log = LoggerFactory.getLogger(ContextCompactionProperties.class);
    private static final double DEFAULT_SUMMARY_MAX_RATIO = 0.05;
    private static final double SUMMARY_CHARS_PER_TOKEN = 2.0;
    private static volatile ContextCompactionProperties activeInstance;

    public static final String FACT_ONLY_SUMMARY_PROMPT =
            """
            <role>
            Factual Conversation Compactor
            </role>

            <instructions>
            Summarize the earlier conversation below into a concise, factual checkpoint that             merges any prior compaction summary with the newer turns.
            If <messages> already contains an earlier <summary> from a previous compaction,             you MUST preserve all still-valid confirmed facts, IDs/numbers, names, decisions,             artifact paths, and open items from that earlier summary and merge them with the             new conversation turns (only update or remove a prior fact if later turns explicitly             corrected or retracted it).

            Keep ONLY:
            1. Confirmed facts, data points, IDs/codes, names, and user requirements/preferences.
            2. Decisions already made and completed milestones.
            3. Concrete artifact/file paths, IDs, and outputs.
            4. Open items or unresolved questions.

            STRICTLY EXCLUDE:
            - Any historical execution habits, tool-usage patterns, or behavioral rules.
            - Any <system-reminder> blocks or meta-instructions.
            Historical actions are NOT rules for future turns; rules always come from the system prompt.
            Respond ONLY with the extracted factual summary.
            </instructions>

            <messages>
            {messages}
            </messages>
            """;

    private final int triggerMessages;
    private final int triggerTokens;
    private final double triggerRatio;
    private final int defaultContextWindow;
    private final Map<String, Integer> modelContextWindows;
    private final int keepMessages;
    private final int keepTokens;
    private final boolean truncateArgsEnabled;
    private final int truncateArgsTriggerMessages;
    private final int truncateArgsKeepMessages;
    private final int truncateArgsMaxLength;
    private final boolean pruneToolResultsEnabled;
    private final int pruneProtectTokens;
    private final int pruneMinimumTokens;
    private final int pruneMaxOutputChars;
    private final int evictionMaxResultChars;
    private final int evictionPreviewChars;
    private final int hotMemoryMaxChars;
    private final double summaryMaxRatio;
    private final Set<String> loggedFallbackModels = ConcurrentHashMap.newKeySet();

    public ContextCompactionProperties(
            int triggerMessages,
            int triggerTokens,
            double triggerRatio,
            int defaultContextWindow,
            String modelContextWindowsSpec,
            int keepMessages,
            int keepTokens,
            boolean truncateArgsEnabled,
            int truncateArgsTriggerMessages,
            int truncateArgsKeepMessages,
            int truncateArgsMaxLength,
            boolean pruneToolResultsEnabled,
            int pruneProtectTokens,
            int pruneMinimumTokens,
            int pruneMaxOutputChars,
            int evictionMaxResultChars,
            int evictionPreviewChars,
            int hotMemoryMaxChars) {
        this(
                triggerMessages,
                triggerTokens,
                triggerRatio,
                defaultContextWindow,
                modelContextWindowsSpec,
                keepMessages,
                keepTokens,
                truncateArgsEnabled,
                truncateArgsTriggerMessages,
                truncateArgsKeepMessages,
                truncateArgsMaxLength,
                pruneToolResultsEnabled,
                pruneProtectTokens,
                pruneMinimumTokens,
                pruneMaxOutputChars,
                evictionMaxResultChars,
                evictionPreviewChars,
                hotMemoryMaxChars,
                DEFAULT_SUMMARY_MAX_RATIO);
    }

    @Autowired
    public ContextCompactionProperties(
            @Value(
                            "${builder.context-compaction.trigger-messages:${BUILDER_CONTEXT_COMPACTION_TRIGGER_MESSAGES:40}}")
                    int triggerMessages,
            @Value(
                            "${builder.context-compaction.trigger-tokens:${BUILDER_CONTEXT_COMPACTION_TRIGGER_TOKENS:0}}")
                    int triggerTokens,
            @Value(
                            "${builder.context-compaction.trigger-ratio:${BUILDER_CONTEXT_COMPACTION_TRIGGER_RATIO:0.8}}")
                    double triggerRatio,
            @Value(
                            "${builder.context-compaction.default-context-window:${BUILDER_CONTEXT_COMPACTION_DEFAULT_CONTEXT_WINDOW:64000}}")
                    int defaultContextWindow,
            @Value(
                            "${builder.context-compaction.model-context-windows:${BUILDER_CONTEXT_COMPACTION_MODEL_CONTEXT_WINDOWS:}}")
                    String modelContextWindowsSpec,
            @Value(
                            "${builder.context-compaction.keep-messages:${BUILDER_CONTEXT_COMPACTION_KEEP_MESSAGES:12}}")
                    int keepMessages,
            @Value(
                            "${builder.context-compaction.keep-tokens:${BUILDER_CONTEXT_COMPACTION_KEEP_TOKENS:-1}}")
                    int keepTokens,
            @Value(
                            "${builder.context-compaction.truncate-args-enabled:${BUILDER_CONTEXT_COMPACTION_TRUNCATE_ARGS_ENABLED:true}}")
                    boolean truncateArgsEnabled,
            @Value(
                            "${builder.context-compaction.truncate-args-trigger-messages:${BUILDER_CONTEXT_COMPACTION_TRUNCATE_ARGS_TRIGGER_MESSAGES:20}}")
                    int truncateArgsTriggerMessages,
            @Value(
                            "${builder.context-compaction.truncate-args-keep-messages:${BUILDER_CONTEXT_COMPACTION_TRUNCATE_ARGS_KEEP_MESSAGES:10}}")
                    int truncateArgsKeepMessages,
            @Value(
                            "${builder.context-compaction.truncate-args-max-length:${BUILDER_CONTEXT_COMPACTION_TRUNCATE_ARGS_MAX_LENGTH:1500}}")
                    int truncateArgsMaxLength,
            @Value(
                            "${builder.context-compaction.prune-tool-results-enabled:${BUILDER_CONTEXT_COMPACTION_PRUNE_TOOL_RESULTS_ENABLED:true}}")
                    boolean pruneToolResultsEnabled,
            @Value(
                            "${builder.context-compaction.prune-protect-tokens:${BUILDER_CONTEXT_COMPACTION_PRUNE_PROTECT_TOKENS:12000}}")
                    int pruneProtectTokens,
            @Value(
                            "${builder.context-compaction.prune-minimum-tokens:${BUILDER_CONTEXT_COMPACTION_PRUNE_MINIMUM_TOKENS:4000}}")
                    int pruneMinimumTokens,
            @Value(
                            "${builder.context-compaction.prune-max-output-chars:${BUILDER_CONTEXT_COMPACTION_PRUNE_MAX_OUTPUT_CHARS:1200}}")
                    int pruneMaxOutputChars,
            @Value(
                            "${builder.context-compaction.eviction-max-result-chars:${BUILDER_CONTEXT_COMPACTION_EVICTION_MAX_RESULT_CHARS:12000}}")
                    int evictionMaxResultChars,
            @Value(
                            "${builder.context-compaction.eviction-preview-chars:${BUILDER_CONTEXT_COMPACTION_EVICTION_PREVIEW_CHARS:1200}}")
                    int evictionPreviewChars,
            @Value(
                            "${builder.context-compaction.hot-memory-max-chars:${BUILDER_CONTEXT_COMPACTION_HOT_MEMORY_MAX_CHARS:1400}}")
                    int hotMemoryMaxChars,
            @Value(
                            "${builder.context-compaction.summary-max-ratio:${BUILDER_CONTEXT_COMPACTION_SUMMARY_MAX_RATIO:0.05}}")
                    double summaryMaxRatio) {
        this.triggerMessages = Math.max(0, triggerMessages);
        this.triggerTokens = Math.max(0, triggerTokens);
        this.triggerRatio =
                (Double.isFinite(triggerRatio) && triggerRatio > 0.0 && triggerRatio <= 1.0)
                        ? triggerRatio
                        : 0.8;
        this.defaultContextWindow = Math.max(4000, defaultContextWindow);
        this.modelContextWindows = parseModelWindows(modelContextWindowsSpec);
        this.keepMessages = Math.max(2, keepMessages);
        this.keepTokens = keepTokens;
        this.truncateArgsEnabled = truncateArgsEnabled;
        this.truncateArgsTriggerMessages = Math.max(4, truncateArgsTriggerMessages);
        this.truncateArgsKeepMessages = Math.max(2, truncateArgsKeepMessages);
        this.truncateArgsMaxLength = Math.max(100, truncateArgsMaxLength);
        this.pruneToolResultsEnabled = pruneToolResultsEnabled;
        this.pruneProtectTokens = Math.max(200, pruneProtectTokens);
        this.pruneMinimumTokens = Math.max(100, pruneMinimumTokens);
        this.pruneMaxOutputChars = Math.max(100, pruneMaxOutputChars);
        this.evictionMaxResultChars = Math.max(500, evictionMaxResultChars);
        this.evictionPreviewChars = Math.max(100, evictionPreviewChars);
        this.hotMemoryMaxChars = Math.max(200, hotMemoryMaxChars);
        this.summaryMaxRatio =
                (Double.isFinite(summaryMaxRatio)
                                && summaryMaxRatio > 0.0
                                && summaryMaxRatio <= 1.0)
                        ? summaryMaxRatio
                        : DEFAULT_SUMMARY_MAX_RATIO;
        activeInstance = this;
        log.info(
                "ContextCompactionProperties active: triggerMessages={}, triggerTokens={},"
                        + " triggerRatio={}, defaultContextWindow={}, configuredModelWindows={},"
                        + " keepMessages={}, keepTokens={}, evictionMaxResultChars={},"
                        + " evictionPreviewChars={}, hotMemoryMaxChars={}, summaryMaxRatio={}",
                this.triggerMessages,
                this.triggerTokens,
                this.triggerRatio,
                this.defaultContextWindow,
                this.modelContextWindows.size(),
                this.keepMessages,
                this.keepTokens,
                this.evictionMaxResultChars,
                this.evictionPreviewChars,
                this.hotMemoryMaxChars,
                this.summaryMaxRatio);
    }

    public static ContextCompactionProperties defaults() {
        return new ContextCompactionProperties(
                40,
                0,
                0.8,
                64000,
                "",
                12,
                -1,
                true,
                20,
                10,
                1500,
                true,
                12000,
                4000,
                1200,
                12000,
                1200,
                1400,
                DEFAULT_SUMMARY_MAX_RATIO);
    }

    static ContextCompactionProperties activeOrDefault() {
        ContextCompactionProperties inst = activeInstance;
        return inst != null ? inst : defaults();
    }

    static Map<String, Integer> parseModelWindows(String spec) {
        if (spec == null || spec.isBlank()) {
            return Map.of();
        }
        Map<String, Integer> map = new LinkedHashMap<>();
        for (String entry : spec.split("[,;\\n]+")) {
            String trimmed = entry.trim();
            if (trimmed.isEmpty()) continue;
            int sep = trimmed.indexOf('=');
            if (sep <= 0) sep = trimmed.indexOf(':');
            if (sep <= 0 || sep >= trimmed.length() - 1) continue;
            String modelKey = trimmed.substring(0, sep).trim().toLowerCase(Locale.ROOT);
            try {
                int win = Integer.parseInt(trimmed.substring(sep + 1).trim());
                if (!modelKey.isEmpty() && win > 0) {
                    map.put(modelKey, win);
                }
            } catch (NumberFormatException ignored) {
                // Ignore invalid numeric entry.
            }
        }
        return Collections.unmodifiableMap(map);
    }

    /**
     * Resolves the context window size in strict priority order: (1) model API value (&gt; 0), (2)
     * config-file per-model entry, (3) configurable global default (default 64,000) with one log
     * line.
     */
    public int resolveContextWindow(Model model) {
        if (model != null && model.getContextWindowSize() > 0) {
            return model.getContextWindowSize();
        }
        String rawName =
                model != null && model.getModelName() != null ? model.getModelName().trim() : "";
        String lower = rawName.toLowerCase(Locale.ROOT);
        if (!lower.isEmpty() && !modelContextWindows.isEmpty()) {
            Integer exact = modelContextWindows.get(lower);
            if (exact != null && exact > 0) {
                return exact;
            }
            String bestPrefix = null;
            int bestVal = 0;
            for (Map.Entry<String, Integer> e : modelContextWindows.entrySet()) {
                if (lower.startsWith(e.getKey())
                        && (bestPrefix == null || e.getKey().length() > bestPrefix.length())) {
                    bestPrefix = e.getKey();
                    bestVal = e.getValue();
                }
            }
            if (bestVal > 0) {
                return bestVal;
            }
        }
        String logKey = lower.isEmpty() ? "<unknown>" : lower;
        if (loggedFallbackModels.add(logKey)) {
            log.info(
                    "Model '{}' did not report context window and has no config override; falling"
                            + " back to defaultContextWindow={}",
                    logKey,
                    defaultContextWindow);
        }
        return defaultContextWindow;
    }

    public int resolveTriggerTokens(Model model) {
        if (triggerTokens > 0) {
            return triggerTokens;
        }
        int window = resolveContextWindow(model);
        return (int) Math.max(1000, Math.round(window * triggerRatio));
    }

    /**
     * Resolves the soft character limit for structured compaction summaries from the three-tier
     * context window size and {@code summaryMaxRatio} (default 5%).
     */
    public int resolveSummaryMaxChars(Model model) {
        int window = resolveContextWindow(model);
        return (int) Math.max(400, Math.round(window * summaryMaxRatio * SUMMARY_CHARS_PER_TOKEN));
    }

    public double getSummaryMaxRatio() {
        return summaryMaxRatio;
    }

    public int getHotMemoryMaxChars() {
        return hotMemoryMaxChars;
    }

    public int getTriggerMessages() {
        return triggerMessages;
    }

    public int getKeepMessages() {
        return keepMessages;
    }

    public CompactionConfig toCompactionConfig(Model compactionModel) {
        int summaryMaxChars = resolveSummaryMaxChars(compactionModel);
        Model wrapped =
                compactionModel != null
                        ? TextOnlyCompactionModel.wrap(compactionModel, summaryMaxChars)
                        : null;
        int effectiveTriggerTokens = resolveTriggerTokens(wrapped);
        CompactionConfig.Builder b =
                CompactionConfig.builder()
                        .triggerMessages(triggerMessages)
                        .triggerTokens(effectiveTriggerTokens)
                        .keepMessages(keepMessages)
                        .keepTokens(keepTokens)
                        .summaryPrompt(FACT_ONLY_SUMMARY_PROMPT);
        if (wrapped != null) {
            b.model(wrapped);
        }
        if (truncateArgsEnabled) {
            b.truncateArgs(
                    CompactionConfig.TruncateArgsConfig.builder()
                            .triggerMessages(truncateArgsTriggerMessages)
                            .keepMessages(truncateArgsKeepMessages)
                            .maxArgLength(truncateArgsMaxLength)
                            .build());
        } else {
            b.truncateArgs(null);
        }
        if (pruneToolResultsEnabled) {
            b.prune(
                    CompactionConfig.PruneConfig.builder()
                            .protectTokens(pruneProtectTokens)
                            .minimumTokens(pruneMinimumTokens)
                            .maxOutputChars(pruneMaxOutputChars)
                            .build());
        } else {
            b.prune(null);
        }
        return b.build();
    }

    public ToolResultEvictionConfig toToolResultEvictionConfig() {
        return ToolResultEvictionConfig.builder()
                .maxResultChars(evictionMaxResultChars)
                .previewChars(evictionPreviewChars)
                .build();
    }
}
