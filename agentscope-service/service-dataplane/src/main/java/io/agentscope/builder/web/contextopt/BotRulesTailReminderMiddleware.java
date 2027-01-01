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
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.ContentBlock;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.core.middleware.ModelCallInput;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.function.Function;
import java.util.function.Supplier;
import reactor.core.publisher.Flux;

/**
 * Unified request-only tail reminder middleware registered on {@link #onModelCall} ({@code order =
 * -10}, after {@code CompactionMiddleware} and before innermost OTel tracing).
 *
 * <p>Produces ONE compact merged {@code <system-reminder>} (length-capped at {@link
 * #MAX_REMINDER_CHARS}) containing only: (1) duties &amp; rules over history, (2) delegation rule
 * (only for Bots with collaborators), (3) child-session no-redelegate rule (only for nested
 * sessions), plus the narrowed sandbox script-first note when enabled.
 *
 * <p>Strips only stale {@code rules_tail} / {@code sandbox_script_first} reminders and preserves
 * upstream {@code todo_state} and {@code task_delivery} reminders untouched. Never mutates {@code
 * AgentState} history.
 */
public class BotRulesTailReminderMiddleware implements MiddlewareBase {

    public static final String REMINDER_KIND = "rules_tail";
    public static final int MAX_REMINDER_CHARS = 650;
    static final String RULES_CLEARED_NOTICE = "当前没有沟通规则，之前规则要求的格式、标签、称呼等一律不再适用，按默认方式回复。";
    static final String RULES_CHANGED_NOTICE = "沟通规则已更新，以当前版本为准，之前回复里的旧格式作废";
    private static final String BASE_RULE = "1. 职责与规则优先于历史：严格按系统提示中的当前职责与规则行动，不要模仿历史记录里的旧做法。";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final Supplier<String> availableBotsSupplier;
    private final boolean sandboxScriptFirstEnabled;
    private final boolean mergeIntoPreviousUser;

    public BotRulesTailReminderMiddleware(
            ControlPlaneClient controlPlaneClient,
            String sessionId,
            boolean sandboxScriptFirstEnabled,
            boolean mergeIntoPreviousUser) {
        this(
                () -> {
                    if (controlPlaneClient == null || sessionId == null || sessionId.isBlank()) {
                        return null;
                    }
                    return controlPlaneClient.callDelegationApi(
                            "GET", "/api/internal/sessions/" + sessionId + "/available-bots", null);
                },
                sandboxScriptFirstEnabled,
                mergeIntoPreviousUser);
    }

    BotRulesTailReminderMiddleware(
            Supplier<String> availableBotsSupplier,
            boolean sandboxScriptFirstEnabled,
            boolean mergeIntoPreviousUser) {
        this.availableBotsSupplier =
                availableBotsSupplier == null ? () -> null : availableBotsSupplier;
        this.sandboxScriptFirstEnabled = sandboxScriptFirstEnabled;
        this.mergeIntoPreviousUser = mergeIntoPreviousUser;
    }

    @Override
    public int order() {
        return -10;
    }

    @Override
    public Flux<AgentEvent> onModelCall(
            Agent agent,
            RuntimeContext ctx,
            ModelCallInput input,
            Function<ModelCallInput, Flux<AgentEvent>> next) {
        List<Msg> orig = input.messages() != null ? input.messages() : List.of();
        List<Msg> cleaned = new ArrayList<>(orig.size() + 1);
        for (Msg m : orig) {
            if (!isStaleOwnedReminder(m)) {
                cleaned.add(m);
            }
        }
        String reminderText = buildMergedReminder(rulesChanged(ctx), rulesCleared(ctx));
        if (mergeIntoPreviousUser
                && !cleaned.isEmpty()
                && cleaned.get(cleaned.size() - 1).getRole() == MsgRole.USER) {
            Msg prev = cleaned.remove(cleaned.size() - 1);
            String combined =
                    (prev.getTextContent() == null ? "" : prev.getTextContent())
                            + "\n\n"
                            + reminderText;
            cleaned.add(
                    Msg.builder()
                            .role(MsgRole.USER)
                            .name(prev.getName())
                            .content(TextBlock.builder().text(combined).build())
                            .metadata(
                                    Map.of(
                                            Msg.METADATA_SYNTHETIC,
                                            true,
                                            Msg.METADATA_REMINDER_KIND,
                                            REMINDER_KIND))
                            .build());
        } else {
            cleaned.add(
                    Msg.builder()
                            .role(MsgRole.USER)
                            .name("system")
                            .content(TextBlock.builder().text(reminderText).build())
                            .metadata(
                                    Map.of(
                                            Msg.METADATA_SYNTHETIC,
                                            true,
                                            Msg.METADATA_REMINDER_KIND,
                                            REMINDER_KIND))
                            .build());
        }
        return next.apply(
                new ModelCallInput(cleaned, input.tools(), input.options(), input.model()));
    }

    static boolean isStaleOwnedReminder(Msg m) {
        if (m == null || m.getRole() == MsgRole.SYSTEM) {
            // Never strip SYSTEM messages (they carry Bot persona/rules and may legitimately
            // mention "<system-reminder>" from SubagentsMiddleware + sandbox guidance text).
            return false;
        }
        if (m.getRole() != MsgRole.USER) {
            return false;
        }
        Map<String, Object> meta = m.getMetadata();
        if (meta != null) {
            Object rk = meta.get(Msg.METADATA_REMINDER_KIND);
            if (rk != null) {
                String k = rk.toString();
                // Strip ONLY our own reminders; preserve upstream todo_state / task_delivery!
                return REMINDER_KIND.equals(k) || "sandbox_script_first".equals(k);
            }
        }
        String trimmed = extractText(m).stripLeading();
        if (trimmed.startsWith("<system-reminder>")
                && (trimmed.contains("批量任务默认写脚本执行") || trimmed.contains("规则优先于历史"))) {
            return true;
        }
        return false;
    }

    private static boolean rulesChanged(RuntimeContext ctx) {
        return ctx != null
                && Boolean.TRUE.equals(ctx.get(UserHotMemoryMiddleware.RULES_CHANGED_CONTEXT_KEY));
    }

    private static boolean rulesCleared(RuntimeContext ctx) {
        return rulesChanged(ctx)
                && Boolean.TRUE.equals(ctx.get(UserHotMemoryMiddleware.RULES_CLEARED_CONTEXT_KEY));
    }

    String buildMergedReminder() {
        return buildMergedReminder(false);
    }

    String buildMergedReminder(boolean rulesChanged) {
        return buildMergedReminder(rulesChanged, false);
    }

    String buildMergedReminder(boolean rulesChanged, boolean rulesCleared) {
        String raw = null;
        try {
            raw = availableBotsSupplier.get();
        } catch (Exception ignored) {
            // Fall back to base rule when control plane is unreachable.
        }
        boolean nested = false;
        List<String> collabLines = new ArrayList<>();
        if (raw != null && !raw.isBlank()) {
            try {
                JsonNode root = MAPPER.readTree(raw);
                nested = root.path("nested").asBoolean(false);
                JsonNode bots = root.path("bots");
                if (!nested && BotDelegationGuidanceMiddleware.hasNamedCollaborator(bots)) {
                    for (JsonNode b : bots) {
                        if (collabLines.size() >= 6) break;
                        String name = b.path("name").asText("").trim();
                        String desc = b.path("description").asText("").trim();
                        if (name.isEmpty()) continue;
                        if (desc.length() > 36) desc = desc.substring(0, 36) + "…";
                        collabLines.add(desc.isEmpty() ? name : (name + "(" + desc + ")"));
                    }
                }
            } catch (Exception ignored) {
                // Ignore malformed JSON.
            }
        }

        StringBuilder body = new StringBuilder();
        body.append(BASE_RULE);
        if (rulesChanged) {
            body.append("\n").append(rulesCleared ? RULES_CLEARED_NOTICE : RULES_CHANGED_NOTICE);
        }
        if (nested) {
            body.append("\n2. 子会话限制：当前为被派发子会话，禁止再次调用 delegate_to_bot，专注完成本职责。");
        } else if (!collabLines.isEmpty()) {
            body.append(
                            "\n"
                                    + "2. 派活规则：凡属协作 Bot 职责内的执行任务，必须直接调用 delegate_to_bot"
                                    + " 派发，派活后立即简短回复并结束本轮（勿轮询等待），不得越界自写代码/脚本；普通问答直接回答。协作 Bot：")
                    .append(String.join("；", collabLines))
                    .append("。");
        }
        if (sandboxScriptFirstEnabled) {
            body.append("\n3. 脚本执行（仅限本 Bot 职责内）：本职责内的多页取数、批量汇总或生成文件默认写脚本并 execute 运行。");
        }

        String content = body.toString();
        int maxBody = MAX_REMINDER_CHARS - "<system-reminder>\n\n</system-reminder>".length();
        if (content.length() > maxBody) {
            content = content.substring(0, Math.max(0, maxBody - 1)) + "…";
        }
        return "<system-reminder>\n" + content + "\n</system-reminder>";
    }

    private static String extractText(Msg m) {
        StringBuilder sb = new StringBuilder();
        if (m.getContent() != null) {
            for (ContentBlock b : m.getContent()) {
                if (b instanceof TextBlock tb && tb.getText() != null) {
                    sb.append(tb.getText());
                }
            }
        }
        return sb.toString();
    }
}
