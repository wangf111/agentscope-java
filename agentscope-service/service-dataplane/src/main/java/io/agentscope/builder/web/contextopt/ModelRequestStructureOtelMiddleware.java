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

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.ContentBlock;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.middleware.AgentInput;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.core.middleware.ModelCallInput;
import io.agentscope.core.middleware.ReasoningInput;
import io.agentscope.core.model.ToolSchema;
import io.agentscope.core.tracing.OtelTracingMiddleware;
import io.opentelemetry.api.trace.Span;
import io.opentelemetry.context.Context;
import io.opentelemetry.instrumentation.reactor.v3_1.ContextPropagationOperator;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Function;
import reactor.core.publisher.Flux;

/**
 * Innermost ({@code order() = -100}) subclass of upstream {@link OtelTracingMiddleware} that
 * captures FINAL post-compaction / post-tail-reminder model request structure attributes on the
 * upstream {@code chat <model>} span.
 *
 * <p>Records only structural metadata (role sequence, reminder kinds &amp; positions, system prompt
 * segment labels, tool names, pre/post compaction counts &amp; estimated tokens). Never records raw
 * message or prompt text.
 */
public class ModelRequestStructureOtelMiddleware extends OtelTracingMiddleware {

    private static final int INNERMOST_ORDER = -100;
    private static final int PRE_OBSERVER_ORDER = 20;

    private final String sessionId;
    private final String agentId;
    private final AtomicInteger requestCounter = new AtomicInteger(0);
    private final AtomicReference<PreSample> lastPreSample = new AtomicReference<>();

    private record PreSample(int messages, int estTokens) {}

    public ModelRequestStructureOtelMiddleware(String sessionId, String agentId) {
        this.sessionId = sessionId == null ? "" : sessionId;
        this.agentId = agentId == null ? "" : agentId;
    }

    @Override
    public int order() {
        return INNERMOST_ORDER;
    }

    /** Lightweight pre-compaction sampler registered at {@code order() = 20} on reasoning. */
    public MiddlewareBase preObserver() {
        return new MiddlewareBase() {
            @Override
            public int order() {
                return PRE_OBSERVER_ORDER;
            }

            @Override
            public Flux<AgentEvent> onReasoning(
                    Agent agent,
                    RuntimeContext ctx,
                    ReasoningInput input,
                    Function<ReasoningInput, Flux<AgentEvent>> next) {
                List<Msg> msgs =
                        input != null && input.messages() != null ? input.messages() : List.of();
                lastPreSample.set(new PreSample(msgs.size(), estimateTokens(msgs)));
                return next.apply(input);
            }
        };
    }

    @Override
    public Flux<AgentEvent> onAgent(
            Agent agent,
            RuntimeContext ctx,
            AgentInput input,
            Function<AgentInput, Flux<AgentEvent>> next) {
        return next.apply(input);
    }

    @Override
    public Flux<AgentEvent> onActing(
            Agent agent,
            RuntimeContext ctx,
            ActingInput input,
            Function<ActingInput, Flux<AgentEvent>> next) {
        return next.apply(input);
    }

    @Override
    public Flux<AgentEvent> onModelCall(
            Agent agent,
            RuntimeContext ctx,
            ModelCallInput input,
            Function<ModelCallInput, Flux<AgentEvent>> next) {
        int reqIdx = requestCounter.incrementAndGet();
        PreSample pre = lastPreSample.getAndSet(null);
        return super.onModelCall(
                agent,
                ctx,
                input,
                inner ->
                        Flux.deferContextual(
                                ctxView -> {
                                    Context otelCtx =
                                            ContextPropagationOperator.getOpenTelemetryContext(
                                                    reactor.util.context.Context.of(ctxView),
                                                    Context.current());
                                    Span span = Span.fromContext(otelCtx);
                                    enrichSpan(span, inner, reqIdx, pre, ctx);
                                    return next.apply(inner);
                                }));
    }

    private void enrichSpan(
            Span span, ModelCallInput input, int reqIdx, PreSample pre, RuntimeContext ctx) {
        if (span == null || !span.isRecording() || input == null) {
            return;
        }
        List<Msg> msgs = input.messages() != null ? input.messages() : List.of();
        List<String> roles = new ArrayList<>(msgs.size());
        List<String> reminderKinds = new ArrayList<>();
        List<String> reminderPositions = new ArrayList<>();
        Set<String> systemSegments = new LinkedHashSet<>();
        int systemMsgCount = 0;
        int systemMsgChars = 0;
        StringBuilder systemConcatForHash = new StringBuilder();

        for (int i = 0; i < msgs.size(); i++) {
            Msg m = msgs.get(i);
            if (m == null) {
                continue;
            }
            MsgRole role = m.getRole();
            roles.add(role != null ? role.name() : "UNKNOWN");
            String text = extractText(m);
            if (role == MsgRole.SYSTEM) {
                systemMsgCount++;
                systemMsgChars += text.length();
                systemConcatForHash.append(text);
                detectSystemSegments(text, systemSegments);
            }
            String reminderKind = detectReminderKind(m, text);
            if (reminderKind != null) {
                reminderKinds.add(reminderKind);
                reminderPositions.add(reminderKind + "@" + i);
            }
        }

        List<String> toolNames = new ArrayList<>();
        if (input.tools() != null) {
            for (ToolSchema t : input.tools()) {
                if (t != null && t.getName() != null && !t.getName().isBlank()) {
                    toolNames.add(t.getName());
                }
            }
            Collections.sort(toolNames);
        }

        int postMsgs = msgs.size();
        int postTokens = estimateTokens(msgs);
        int preMsgs = pre != null ? pre.messages() : postMsgs;
        int preTokens = pre != null ? pre.estTokens() : postTokens;
        boolean compacted = pre != null && pre.messages() > postMsgs;

        span.setAttribute("agentscope.structure.session_id", sessionId);
        span.setAttribute("agentscope.structure.agent_id", agentId);
        span.setAttribute("agentscope.structure.request_index", (long) reqIdx);
        span.setAttribute("agentscope.structure.roles", String.join(",", roles));
        span.setAttribute("agentscope.structure.reminder_kinds", String.join(",", reminderKinds));
        span.setAttribute(
                "agentscope.structure.reminder_positions", String.join(",", reminderPositions));
        span.setAttribute("agentscope.structure.system_segments", String.join(",", systemSegments));
        span.setAttribute("agentscope.structure.system_msg_count", (long) systemMsgCount);
        span.setAttribute("agentscope.structure.system_msg_chars", (long) systemMsgChars);
        span.setAttribute(
                "agentscope.structure.system_msg_sha256",
                systemMsgCount > 0 ? sha256Prefix16(systemConcatForHash.toString()) : "");
        span.setAttribute("agentscope.structure.tool_names", String.join(",", toolNames));
        span.setAttribute("agentscope.structure.pre_compaction_messages", (long) preMsgs);
        span.setAttribute("agentscope.structure.pre_compaction_est_tokens", (long) preTokens);
        span.setAttribute("agentscope.structure.post_compaction_messages", (long) postMsgs);
        span.setAttribute("agentscope.structure.post_compaction_est_tokens", (long) postTokens);
        span.setAttribute("agentscope.structure.compaction_triggered", compacted);
        if (ctx != null) {
            Object skipped = ctx.get(BotDelegationGuidanceMiddleware.SKIP_CONTEXT_KEY);
            if (skipped instanceof String reason && !reason.isBlank()) {
                span.setAttribute("agentscope.structure.delegation_guidance_skipped", reason);
            }
        }
    }

    private static void detectSystemSegments(String text, Set<String> out) {
        if (text == null || text.isBlank()) {
            return;
        }
        out.add("persona");
        if (text.contains("1对1 后台协作")) {
            out.add("delegation_guidance");
        }
        if (text.contains("批量任务默认写脚本执行") || text.contains("agentscope_tools")) {
            out.add("sandbox_guidance");
        }
        if (text.contains("长期记忆") || text.contains("MEMORY")) {
            out.add("hot_memory");
        }
        if (text.contains("<available_skills>")) {
            out.add("skills_catalog");
        }
    }

    private static String detectReminderKind(Msg m, String text) {
        Map<String, Object> meta = m.getMetadata();
        if (meta != null) {
            Object rk = meta.get(Msg.METADATA_REMINDER_KIND);
            if (rk != null && !rk.toString().isBlank()) {
                return rk.toString();
            }
        }
        if (text != null && text.contains("<system-reminder>")) {
            if (text.contains("规则优先于历史")) {
                return "rules_tail";
            }
            if (text.contains("批量任务默认写脚本执行")) {
                return "sandbox_script_first";
            }
            return "system_reminder";
        }
        return null;
    }

    private static String extractText(Msg m) {
        StringBuilder sb = new StringBuilder();
        if (m.getContent() != null) {
            for (ContentBlock b : m.getContent()) {
                if (b instanceof TextBlock tb && tb.getText() != null) {
                    sb.append(tb.getText()).append('\n');
                }
            }
        }
        return sb.toString();
    }

    private static String sha256Prefix16(String text) {
        try {
            java.security.MessageDigest md = java.security.MessageDigest.getInstance("SHA-256");
            byte[] digest = md.digest(text.getBytes(java.nio.charset.StandardCharsets.UTF_8));
            StringBuilder hex = new StringBuilder(16);
            for (int i = 0; i < 8 && i < digest.length; i++) {
                hex.append(String.format("%02x", digest[i]));
            }
            return hex.toString();
        } catch (Exception e) {
            return "";
        }
    }

    private static int estimateTokens(List<Msg> msgs) {
        int chars = 0;
        for (Msg m : msgs) {
            if (m == null) {
                continue;
            }
            String t = extractText(m);
            chars += t.length();
        }
        return Math.max(0, chars / 3);
    }
}
