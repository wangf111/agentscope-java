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
import io.agentscope.builder.control.ControlPlaneClient.CommunicationPref;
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

    /** Per-call flag set only when a cached communication rule actually changes. Not persisted. */
    public static final String RULES_CHANGED_CONTEXT_KEY = "communication_rules_changed";

    public static final String RULES_CLEARED_CONTEXT_KEY = "communication_rules_cleared";

    private final String fixedSessionId;
    private final String agentId;
    private final int maxChars;
    private final Function<String, UserMemoryContextResult> loader;
    private final ConcurrentHashMap<String, CachedHotMemory> sessionSnapshots =
            new ConcurrentHashMap<>();

    private record CachedHotMemory(
            UserMemoryContextResult data, String block, boolean loadFailed) {}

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
        return Mono.fromCallable(() -> resolveSnapshot(sid, ctx))
                .subscribeOn(Schedulers.boundedElastic())
                .map(block -> appendBlock(currentPrompt, block));
    }

    private String resolveSnapshot(String sid, RuntimeContext ctx) {
        CachedHotMemory existing = sessionSnapshots.get(sid);
        if (existing == null) {
            CachedHotMemory loaded = loadSnapshot(sid);
            CachedHotMemory raced = sessionSnapshots.putIfAbsent(sid, loaded);
            return raced == null ? loaded.block() : raced.block();
        }
        if (existing.loadFailed() || existing.data() == null) {
            return existing.block();
        }
        UserMemoryContextResult latest;
        try {
            latest = loader.apply(sid);
        } catch (Exception ex) {
            log.warn(
                    "Failed to refresh communication rules for session {} (agent={}): {}",
                    sid,
                    agentId,
                    ex.getMessage());
            return existing.block();
        }
        if (latest == null || rulesOf(latest).equals(rulesOf(existing.data()))) {
            return existing.block();
        }
        UserMemoryContextResult merged = withRules(existing.data(), rulesOf(latest));
        String block = formatHotMemoryBlock(merged, maxChars);
        sessionSnapshots.put(sid, new CachedHotMemory(merged, block, false));
        if (ctx != null && existing.data().globalEnabled() && latest.globalEnabled()) {
            ctx.put(RULES_CHANGED_CONTEXT_KEY, Boolean.TRUE);
            boolean cleared = !rulesOf(existing.data()).isEmpty() && rulesOf(latest).isEmpty();
            ctx.put(RULES_CLEARED_CONTEXT_KEY, cleared ? Boolean.TRUE : null);
        }
        return block;
    }

    private CachedHotMemory loadSnapshot(String sid) {
        try {
            UserMemoryContextResult data = loader.apply(sid);
            return new CachedHotMemory(data, formatHotMemoryBlock(data, maxChars), false);
        } catch (Exception ex) {
            log.warn(
                    "Failed to load hot memory for session {} (agent={}): {}",
                    sid,
                    agentId,
                    ex.getMessage());
            return new CachedHotMemory(null, "", true);
        }
    }

    private static String rulesOf(UserMemoryContextResult data) {
        if (data == null
                || data.communicationPref() == null
                || data.communicationPref().rules() == null) {
            return "";
        }
        return data.communicationPref().rules().trim();
    }

    private static UserMemoryContextResult withRules(UserMemoryContextResult data, String rules) {
        CommunicationPref pref = data.communicationPref();
        List<String> preferences = pref == null ? List.of() : pref.preferences();
        return new UserMemoryContextResult(
                data.sessionId(),
                data.resolvedUserId(),
                data.agentId(),
                data.globalEnabled(),
                data.botMemoryEnabled(),
                data.profile(),
                data.hotFacts(),
                new CommunicationPref(rules, preferences),
                data.hasColdMemory(),
                data.referencesHint());
    }

    public String getCachedSnapshot(String sessionId) {
        if (sessionId == null) {
            return null;
        }
        CachedHotMemory cached = sessionSnapshots.get(sessionId);
        return cached == null ? null : cached.block();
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
        if (data == null) {
            return "";
        }
        String referencesHint = data.referencesHint() == null ? "" : data.referencesHint().trim();
        if (!data.globalEnabled()) {
            return referencesHint;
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

        String prefRaw = prefSection.toString().trim();
        String behaviorRaw = behaviorSection.toString().trim();
        String profileRaw = profileSection.toString().trim();

        boolean hasAnyHot = !prefRaw.isEmpty() || !behaviorRaw.isEmpty() || !profileRaw.isEmpty();
        if (!hasAnyHot && !data.hasColdMemory() && referencesHint.isEmpty()) {
            return "";
        }

        // Reserve exact space upfront for header, optional truncation notice, and complete footer
        // (containing the full user_memory_search tool name) so the footer is NEVER truncated.
        String header = HOT_MEMORY_HEADER + "\n";
        String truncNotice = "\n（部分热记忆因预算截断，其余内容可按需检索）";
        String footer = "\n" + COLD_MEMORY_HINT;
        int bodyBudget =
                Math.max(0, cap - header.length() - truncNotice.length() - footer.length());

        // Priority order: 1. 沟通偏好 -> 2. 行为准则 -> 3. 核心画像.
        // Allocate per-section ceilings when multiple sections are present so no single oversized
        // block can starve another high-priority section, then pass unused budget downstream.
        boolean hasPref = !prefRaw.isEmpty();
        boolean hasBehavior = !behaviorRaw.isEmpty();
        boolean hasProfile = !profileRaw.isEmpty();

        StringBuilder body = new StringBuilder();
        boolean truncated = false;

        int remaining = bodyBudget;
        if (hasPref) {
            int otherCount = (hasBehavior ? 1 : 0) + (hasProfile ? 1 : 0);
            int prefCap =
                    otherCount == 0
                            ? remaining
                            : Math.min(remaining, Math.max(240, bodyBudget * 40 / 100));
            truncated |= appendSectionWithCap(body, "### 沟通偏好\n", prefRaw, prefCap);
            remaining = Math.max(0, bodyBudget - body.length());
        }
        if (hasBehavior) {
            int behaviorCap =
                    hasProfile
                            ? Math.min(remaining, Math.max(260, remaining * 55 / 100))
                            : remaining;
            truncated |= appendSectionWithCap(body, "### 行为准则\n", behaviorRaw, behaviorCap);
            remaining = Math.max(0, bodyBudget - body.length());
        }
        if (hasProfile) {
            truncated |= appendSectionWithCap(body, "### 核心画像\n", profileRaw, remaining);
        }

        StringBuilder full = new StringBuilder(cap);
        full.append(header);
        if (body.length() > 0) {
            full.append(body.toString().trim());
        }
        if (!referencesHint.isEmpty()) {
            if (body.length() > 0) {
                full.append("\n");
            }
            full.append("### 参考资料\n").append(referencesHint);
        }
        if (truncated) {
            full.append(truncNotice);
        }
        full.append(footer);
        return full.toString().trim();
    }

    private static boolean appendSectionWithCap(
            StringBuilder target, String heading, String content, int sectionCap) {
        if (content == null || content.isBlank()) {
            return false;
        }
        String prefix = target.length() > 0 ? "\n" + heading : heading;
        if (sectionCap <= prefix.length() + 8) {
            return true;
        }
        String fullBlock = prefix + content;
        if (fullBlock.length() <= sectionCap) {
            target.append(fullBlock);
            return false;
        }
        int allow = sectionCap - prefix.length() - 3;
        if (allow > 0) {
            target.append(prefix)
                    .append(content, 0, Math.min(allow, content.length()))
                    .append("...");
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
