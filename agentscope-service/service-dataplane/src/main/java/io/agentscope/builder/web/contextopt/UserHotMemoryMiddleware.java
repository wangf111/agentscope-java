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

import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.ControlPlaneClient.HotMemoryFact;
import io.agentscope.builder.control.ControlPlaneClient.UserMemoryContextResult;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.middleware.MiddlewareBase;
import java.util.List;
import java.util.concurrent.ConcurrentHashMap;
import java.util.function.Function;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/**
 * Injects a session-stable hot-memory system prompt block (user profile, behavior rules, and
 * communication preferences) strictly bounded to 1200-1500 chars.
 */
public class UserHotMemoryMiddleware implements MiddlewareBase {

    private static final Logger log = LoggerFactory.getLogger(UserHotMemoryMiddleware.class);

    public static final String HOT_MEMORY_HEADER = "## 用户热记忆与沟通偏好（会话级只读快照）";
    public static final String COLD_MEMORY_HINT =
            "如需查询用户的项目背景、Bot 私有记忆、公共记忆或共享知识库，请按需调用 `user_memory_search` 工具。";

    private final String fixedSessionId;
    private final String agentId;
    private final int maxChars;
    private final Function<String, UserMemoryContextResult> loader;
    private final ConcurrentHashMap<String, String> sessionSnapshots = new ConcurrentHashMap<>();

    public UserHotMemoryMiddleware(
            ControlPlaneClient controlPlaneClient, String sessionId, String agentId, int maxChars) {
        this(
                sessionId,
                agentId,
                maxChars,
                sid -> controlPlaneClient.getSessionUserMemoryContext(sid, agentId));
    }

    UserHotMemoryMiddleware(
            String sessionId,
            String agentId,
            int maxChars,
            Function<String, UserMemoryContextResult> loader) {
        this.fixedSessionId = sessionId;
        this.agentId = agentId;
        this.maxChars = Math.max(1200, Math.min(1500, maxChars));
        this.loader = loader;
    }

    @Override
    public int order() {
        return 2;
    }

    @Override
    public Mono<String> onSystemPrompt(Agent agent, RuntimeContext ctx, String currentPrompt) {
        String sid =
                fixedSessionId != null && !fixedSessionId.isBlank()
                        ? fixedSessionId
                        : (ctx != null ? ctx.getSessionId() : null);
        if (sid == null || sid.isBlank()) {
            return Mono.just(currentPrompt == null ? "" : currentPrompt);
        }
        String existing = sessionSnapshots.get(sid);
        if (existing != null) {
            return Mono.just(appendBlock(currentPrompt, existing));
        }
        return Mono.fromCallable(
                        () ->
                                sessionSnapshots.computeIfAbsent(
                                        sid,
                                        key -> {
                                            try {
                                                UserMemoryContextResult data = loader.apply(key);
                                                return formatHotMemoryBlock(data, maxChars);
                                            } catch (Exception ex) {
                                                log.warn(
                                                        "Failed to load hot memory for session {}"
                                                                + " (agent={}): {}",
                                                        key,
                                                        agentId,
                                                        ex.getMessage());
                                                return "";
                                            }
                                        }))
                .subscribeOn(Schedulers.boundedElastic())
                .map(block -> appendBlock(currentPrompt, block));
    }

    public String getCachedSnapshot(String sessionId) {
        return sessionId == null ? null : sessionSnapshots.get(sessionId);
    }

    private static String appendBlock(String currentPrompt, String block) {
        String base = currentPrompt == null ? "" : currentPrompt;
        if (block == null || block.isBlank()) {
            return base;
        }
        if (base.contains(HOT_MEMORY_HEADER)) {
            return base;
        }
        return base.isBlank() ? block : base + "\n\n" + block;
    }

    public static String formatHotMemoryBlock(UserMemoryContextResult data, int budgetChars) {
        if (data == null || !data.globalEnabled()) {
            return "";
        }
        int cap = Math.max(1200, Math.min(1500, budgetChars));
        StringBuilder profileSection = new StringBuilder();
        StringBuilder behaviorSection = new StringBuilder();
        StringBuilder prefSection = new StringBuilder();

        if (data.profile() != null) {
            if (isNonBlank(data.profile().roleTitle())) {
                profileSection
                        .append("- 身份/角色：")
                        .append(data.profile().roleTitle().trim())
                        .append("\n");
            }
            String style =
                    describeReplyStyle(
                            data.profile().replyStyle(), data.profile().replyStyleCustom());
            if (!style.isEmpty()) {
                behaviorSection.append("- 回复风格：").append(style).append("\n");
            }
            if (isNonBlank(data.profile().customRules())) {
                behaviorSection
                        .append("- 自定义行为准则：")
                        .append(data.profile().customRules().trim())
                        .append("\n");
            }
        }

        List<HotMemoryFact> facts = data.hotFacts();
        if (facts != null) {
            for (HotMemoryFact f : facts) {
                if (f == null || !isNonBlank(f.fact())) {
                    continue;
                }
                if ("profile".equalsIgnoreCase(f.category())) {
                    profileSection.append("- ").append(f.fact().trim()).append("\n");
                } else if ("behavior".equalsIgnoreCase(f.category())) {
                    behaviorSection.append("- ").append(f.fact().trim()).append("\n");
                }
            }
        }

        if (data.communicationPref() != null) {
            if (isNonBlank(data.communicationPref().rules())) {
                prefSection
                        .append("- 沟通规则：")
                        .append(data.communicationPref().rules().trim())
                        .append("\n");
            }
            if (data.communicationPref().preferences() != null) {
                List<String> items =
                        data.communicationPref().preferences().stream()
                                .filter(UserHotMemoryMiddleware::isNonBlank)
                                .map(String::trim)
                                .toList();
                if (!items.isEmpty()) {
                    prefSection.append("- 用户偏好：").append(String.join("；", items)).append("\n");
                }
            }
        }

        boolean hasAnyHot =
                profileSection.length() > 0
                        || behaviorSection.length() > 0
                        || prefSection.length() > 0;
        if (!hasAnyHot && !data.hasColdMemory()) {
            return "";
        }

        String footer = "\n" + COLD_MEMORY_HINT;
        int bodyBudget = cap - HOT_MEMORY_HEADER.length() - footer.length() - 32;
        StringBuilder body = new StringBuilder();
        boolean truncated = false;

        truncated |=
                appendSectionBounded(body, "### 核心画像\n", profileSection.toString(), bodyBudget);
        truncated |=
                appendSectionBounded(body, "### 行为准则\n", behaviorSection.toString(), bodyBudget);
        truncated |= appendSectionBounded(body, "### 沟通偏好\n", prefSection.toString(), bodyBudget);

        StringBuilder full = new StringBuilder();
        full.append(HOT_MEMORY_HEADER).append("\n");
        if (body.length() > 0) {
            full.append(body.toString().trim());
        }
        if (truncated) {
            full.append("\n（部分热记忆因预算截断，其余内容可调用 `user_memory_search` 按需检索）");
        }
        full.append(footer);

        String result = full.toString().trim();
        if (result.length() > cap) {
            int keep = Math.max(0, cap - footer.length() - 4);
            result = result.substring(0, keep).trim() + "..." + footer;
            if (result.length() > cap) {
                result = result.substring(0, cap);
            }
        }
        return result;
    }

    private static boolean appendSectionBounded(
            StringBuilder target, String heading, String content, int maxTotal) {
        if (content == null || content.isBlank()) {
            return false;
        }
        int remaining = maxTotal - target.length();
        if (remaining <= heading.length() + 12) {
            return true;
        }
        String block = heading + content;
        if (target.length() + block.length() <= maxTotal) {
            target.append(block);
            return false;
        }
        int allow = remaining - heading.length() - 4;
        if (allow > 8) {
            target.append(heading)
                    .append(content, 0, Math.min(allow, content.length()))
                    .append("...\n");
        }
        return true;
    }

    private static String describeReplyStyle(String style, String custom) {
        if (!isNonBlank(style)) {
            return "";
        }
        return switch (style.trim().toLowerCase()) {
            case "concise" -> "简洁直接、先给结论";
            case "detailed" -> "详细展开、结构化说明";
            case "custom" -> isNonBlank(custom) ? custom.trim() : "";
            default -> style.trim();
        };
    }

    private static boolean isNonBlank(String s) {
        return s != null && !s.isBlank();
    }
}
