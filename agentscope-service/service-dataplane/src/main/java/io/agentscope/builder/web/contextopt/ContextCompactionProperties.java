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
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/** Configurable context compaction &amp; large-tool-result eviction tuning for managed sessions. */
@Component
public class ContextCompactionProperties {

    private static final Logger log = LoggerFactory.getLogger(ContextCompactionProperties.class);

    private final int triggerMessages;
    private final int triggerTokens;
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

    public ContextCompactionProperties(
            @Value(
                            "${builder.context-compaction.trigger-messages:${BUILDER_CONTEXT_COMPACTION_TRIGGER_MESSAGES:40}}")
                    int triggerMessages,
            @Value(
                            "${builder.context-compaction.trigger-tokens:${BUILDER_CONTEXT_COMPACTION_TRIGGER_TOKENS:0}}")
                    int triggerTokens,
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
                    int hotMemoryMaxChars) {
        this.triggerMessages = Math.max(0, triggerMessages);
        this.triggerTokens = Math.max(0, triggerTokens);
        this.keepMessages = Math.max(2, keepMessages);
        this.keepTokens = keepTokens;
        this.truncateArgsEnabled = truncateArgsEnabled;
        this.truncateArgsTriggerMessages = Math.max(4, truncateArgsTriggerMessages);
        this.truncateArgsKeepMessages = Math.max(2, truncateArgsKeepMessages);
        this.truncateArgsMaxLength = Math.max(100, truncateArgsMaxLength);
        this.pruneToolResultsEnabled = pruneToolResultsEnabled;
        this.pruneProtectTokens = Math.max(200, pruneProtectTokens);
        this.pruneMinimumTokens = Math.max(100, pruneMinimumTokens);
        this.pruneMaxOutputChars = Math.max(200, pruneMaxOutputChars);
        this.evictionMaxResultChars = Math.max(500, evictionMaxResultChars);
        this.evictionPreviewChars = Math.max(100, evictionPreviewChars);
        this.hotMemoryMaxChars = Math.max(1200, Math.min(1500, hotMemoryMaxChars));
        log.info(
                "ContextCompactionProperties active: triggerMessages={}, triggerTokens={},"
                        + " keepMessages={}, keepTokens={}, evictionMaxResultChars={},"
                        + " evictionPreviewChars={}, hotMemoryMaxChars={}",
                this.triggerMessages,
                this.triggerTokens,
                this.keepMessages,
                this.keepTokens,
                this.evictionMaxResultChars,
                this.evictionPreviewChars,
                this.hotMemoryMaxChars);
    }

    public static ContextCompactionProperties defaults() {
        return new ContextCompactionProperties(
                40, 0, 12, -1, true, 20, 10, 1500, true, 12000, 4000, 1200, 12000, 1200, 1400);
    }

    public int getHotMemoryMaxChars() {
        return hotMemoryMaxChars;
    }

    public int getKeepMessages() {
        return keepMessages;
    }

    public CompactionConfig toCompactionConfig(Model compactionModel) {
        CompactionConfig.Builder b =
                CompactionConfig.builder()
                        .triggerMessages(triggerMessages)
                        .triggerTokens(triggerTokens)
                        .keepMessages(keepMessages)
                        .keepTokens(keepTokens);
        if (compactionModel != null) {
            b.model(TextOnlyCompactionModel.wrap(compactionModel));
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
