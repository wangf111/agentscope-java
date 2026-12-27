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
import io.agentscope.builder.control.ControlPlaneClient.ColdMemoryHit;
import io.agentscope.builder.control.ControlPlaneClient.UserMemorySearchResult;
import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.List;
import java.util.function.BiFunction;

/**
 * Read-only cold-memory search tool registered on managed sessions.
 */
public final class UserMemorySearchTool {

    public static final String TOOL_NAME = "user_memory_search";
    private static final int DEFAULT_LIMIT = 6;
    private static final int MAX_LIMIT = 12;
    private static final int DEFAULT_MAX_CHARS = 2800;

    private final BiFunction<String, Integer, UserMemorySearchResult> searcher;

    public UserMemorySearchTool(
            ControlPlaneClient controlPlaneClient, String sessionId, String agentId) {
        this(
                (q, limit) ->
                        controlPlaneClient.searchSessionUserMemory(
                                sessionId, agentId, q, limit, DEFAULT_MAX_CHARS));
    }

    UserMemorySearchTool(BiFunction<String, Integer, UserMemorySearchResult> searcher) {
        this.searcher = searcher;
    }

    @Tool(
            name = TOOL_NAME,
            description =
                    "按关键词只读检索当前用户的冷记忆，包括项目背景、当前 Bot 私有记忆、已审批公共知识以及绑定的共享知识库片段。"
                            + "仅当回答确实需要历史项目背景、私有笔记或共享知识库资料时按需调用。")
    public String searchUserMemory(
            @ToolParam(name = "query", description = "检索关键词（留空则返回最新冷记忆摘要）", required = false)
                    String query,
            @ToolParam(name = "limit", description = "最多返回条数（默认 6，最大 12）", required = false)
                    Integer limit) {
        int safeLimit = limit == null || limit <= 0 ? DEFAULT_LIMIT : Math.min(limit, MAX_LIMIT);
        String q = query == null ? "" : query.trim();
        UserMemorySearchResult result = searcher.apply(q, safeLimit);
        if (result == null || !result.globalEnabled()) {
            return "个人记忆功能未开启或当前会话无可用冷记忆。";
        }
        List<ColdMemoryHit> items = result.items();
        if (items == null || items.isEmpty()) {
            return q.isEmpty() ? "未找到相关冷记忆记录。" : "未找到与「" + q + "」匹配的冷记忆或共享知识库记录。";
        }
        StringBuilder sb = new StringBuilder();
        sb.append("检索到 ")
                .append(items.size())
                .append(" 条冷记忆（共匹配 ")
                .append(result.totalMatched())
                .append(" 条")
                .append(result.truncated() ? "，已按预算裁剪" : "")
                .append("）：\n");
        for (int i = 0; i < items.size(); i++) {
            ColdMemoryHit hit = items.get(i);
            sb.append(i + 1)
                    .append(". [")
                    .append(sourceLabel(hit.source()))
                    .append("] ")
                    .append(hit.title() == null ? "" : hit.title())
                    .append("\n")
                    .append(hit.content() == null ? "" : hit.content())
                    .append("\n");
        }
        String text = sb.toString().trim();
        if (text.length() > 3000) {
            return text.substring(0, 2990) + "...(已截断)";
        }
        return text;
    }

    private static String sourceLabel(String source) {
        if (source == null) {
            return "记忆";
        }
        return switch (source) {
            case "project_fact" -> "项目背景";
            case "project_context" -> "项目上下文";
            case "bot_private" -> "Bot私有记忆";
            case "bot_public" -> "Bot公共知识";
            case "shared_kb" -> "共享知识库";
            default -> source;
        };
    }
}
