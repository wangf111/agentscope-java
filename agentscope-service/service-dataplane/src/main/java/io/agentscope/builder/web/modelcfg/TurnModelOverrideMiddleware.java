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
package io.agentscope.builder.web.modelcfg;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.ToolResultBlock;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.core.middleware.ModelCallInput;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.Function;
import reactor.core.publisher.Flux;

/**
 * Per-turn model &amp; parameter override middleware using {@link MiddlewareBase#onModelCall}.
 *
 * <p>Reads {@link ResolvedModelConfig} from {@link RuntimeContext} (populated by
 * {@code SessionTurnRunner} before each turn) and applies:
 *
 * <ul>
 *   <li>Generation option overrides ({@code temperature}, {@code topP}, {@code maxTokens},
 *       {@code thinkingBudget}, {@code reasoningEffort}, {@code enableThinking});
 *   <li>Tool-call-safe history trimming by {@code historyRounds} (always preserving system messages
 *       and never splitting {@code ToolUseBlock} / {@code ToolResultBlock} pairs);
 *   <li>Isolated per-config {@link Model} instance replacement when {@code !useEnvDefault}.
 * </ul>
 */
public class TurnModelOverrideMiddleware implements MiddlewareBase {

    private final ModelInstanceCache modelCache;

    public TurnModelOverrideMiddleware() {
        this(ModelInstanceCache.shared());
    }

    public TurnModelOverrideMiddleware(ModelInstanceCache modelCache) {
        this.modelCache = modelCache == null ? ModelInstanceCache.shared() : modelCache;
    }

    @Override
    public Flux<AgentEvent> onModelCall(
            Agent agent,
            RuntimeContext ctx,
            ModelCallInput input,
            Function<ModelCallInput, Flux<AgentEvent>> next) {
        ResolvedModelConfig cfg = ctx == null ? null : ctx.get(ResolvedModelConfig.class);
        if (cfg == null) {
            return next.apply(input);
        }

        GenerateOptions mergedOptions = buildMergedOptions(cfg, input.options());
        List<Msg> trimmedMessages = trimHistoryByRounds(input.messages(), cfg.historyRounds());
        Model targetModel = input.model();
        if (!cfg.useEnvDefault() && cfg.modelId() != null && !cfg.modelId().isBlank()) {
            targetModel = modelCache.getOrCreate(cfg);
        }

        ModelCallInput updated =
                new ModelCallInput(trimmedMessages, input.tools(), mergedOptions, targetModel);
        return next.apply(updated);
    }

    static GenerateOptions buildMergedOptions(ResolvedModelConfig cfg, GenerateOptions base) {
        GenerateOptions.Builder b = GenerateOptions.builder();
        boolean hasOverride = false;

        if (cfg.temperature() != null) {
            b.temperature(cfg.temperature());
            hasOverride = true;
        }
        if (cfg.topP() != null) {
            b.topP(cfg.topP());
            hasOverride = true;
        }
        if (cfg.maxTokens() != null) {
            b.maxTokens(cfg.maxTokens());
            hasOverride = true;
        }
        if (cfg.thinkingBudget() != null) {
            b.thinkingBudget(cfg.thinkingBudget());
            hasOverride = true;
        }
        if (cfg.reasoningEffort() != null && !cfg.reasoningEffort().isBlank()) {
            b.reasoningEffort(cfg.reasoningEffort().trim().toLowerCase(Locale.ROOT));
            hasOverride = true;
        }
        if (cfg.enableThinking() != null) {
            String proto =
                    cfg.protocol() == null ? "" : cfg.protocol().trim().toLowerCase(Locale.ROOT);
            if ("openai".equals(proto)) {
                b.additionalBodyParam(
                        "thinking", Map.of("type", cfg.enableThinking() ? "enabled" : "disabled"));
                hasOverride = true;
            } else if ("dashscope".equals(proto)) {
                b.additionalBodyParam("enable_thinking", cfg.enableThinking());
                hasOverride = true;
            }
        }

        if (!hasOverride) {
            return base;
        }
        return GenerateOptions.mergeOptions(b.build(), base);
    }

    /**
     * Trims conversation history to the most recent {@code historyRounds} complete user turns.
     *
     * <p>Invariants:
     *
     * <ul>
     *   <li>All {@link MsgRole#SYSTEM} messages are always preserved in original order.
     *   <li>Each non-system turn starts at a plain {@link MsgRole#USER} message (one without
     *       {@link ToolResultBlock}) and includes all subsequent assistant/tool/tool-result
     *       messages until the next plain user message, so a {@code ToolUseBlock} and its
     *       corresponding {@code ToolResultBlock} are never split apart.
     * </ul>
     */
    public static List<Msg> trimHistoryByRounds(List<Msg> messages, Integer historyRounds) {
        if (historyRounds == null || historyRounds <= 0 || messages == null || messages.isEmpty()) {
            return messages;
        }

        List<Msg> systemMessages = new ArrayList<>();
        List<List<Msg>> turns = new ArrayList<>();
        List<Msg> currentTurn = null;

        for (Msg msg : messages) {
            if (msg == null) {
                continue;
            }
            if (msg.getRole() == MsgRole.SYSTEM) {
                systemMessages.add(msg);
                continue;
            }
            boolean isPlainUserTurnStart =
                    msg.getRole() == MsgRole.USER && !msg.hasContentBlocks(ToolResultBlock.class);
            if (isPlainUserTurnStart || currentTurn == null) {
                currentTurn = new ArrayList<>();
                turns.add(currentTurn);
            }
            currentTurn.add(msg);
        }

        if (turns.size() <= historyRounds) {
            return messages;
        }

        List<Msg> result = new ArrayList<>(systemMessages.size() + historyRounds * 3);
        result.addAll(systemMessages);
        int startIdx = turns.size() - historyRounds;
        for (int i = startIdx; i < turns.size(); i++) {
            result.addAll(turns.get(i));
        }
        return result;
    }
}
