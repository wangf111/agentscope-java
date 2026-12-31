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
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.message.ToolResultBlock;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.core.middleware.ReasoningInput;
import io.agentscope.core.state.AgentState;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.function.Function;
import reactor.core.publisher.Flux;

/**
 * Makes script execution the default for batch work. Connector tools stay available for one-shot
 * queries; paged conversation results only return a preview so the model continues in a sandbox
 * script.
 */
public class ForkSandboxScriptFirstMiddleware implements MiddlewareBase {

    static final int PREVIEW_CHARS = 1200;
    static final String REMINDER =
            "<system-reminder>\n"
                    + "批量任务默认写脚本执行。多页数据、汇总或生成文件时，先写 /workspace 下的 Python 脚本并"
                    + " execute 运行；脚本用 agentscope_tools.call_tool 取数，完整结果落盘。对话里的列表工具只用于"
                    + " 单次查询或先看一页字段和总数。\n"
                    + "</system-reminder>";
    static final String PREVIEW_HINT =
            "\n以上只是分页结果预览。完整数据请写 Python 脚本，用 agentscope_tools.call_tool 循环拉取，"
                    + "写到 /workspace 后再生成交付文件。不要在对话里继续翻页。";

    private static final Set<String> WORKSPACE_TOOLS =
            Set.of(
                    "execute",
                    "read_file",
                    "write_file",
                    "edit_file",
                    "list_files",
                    "grep_files",
                    "glob_files",
                    "view_text_file",
                    "insert_text_file",
                    "write_text_file");
    private static final Set<String> PAGE_KEYS =
            Set.of(
                    "page",
                    "pageno",
                    "page_no",
                    "pagenum",
                    "page_num",
                    "pageindex",
                    "page_index",
                    "pagesize",
                    "page_size",
                    "offset",
                    "cursor",
                    "next_cursor",
                    "nextcursor");

    @Override
    public int order() {
        return 5;
    }

    @Override
    public Flux<AgentEvent> onReasoning(
            Agent agent,
            RuntimeContext ctx,
            ReasoningInput input,
            Function<ReasoningInput, Flux<AgentEvent>> next) {
        Msg reminder =
                Msg.builder()
                        .role(MsgRole.USER)
                        .name("system")
                        .content(TextBlock.builder().text(REMINDER).build())
                        .metadata(
                                Map.of(
                                        Msg.METADATA_SYNTHETIC,
                                        true,
                                        Msg.METADATA_REMINDER_KIND,
                                        "sandbox_script_first"))
                        .build();
        List<Msg> messages =
                input.messages() != null ? new ArrayList<>(input.messages()) : new ArrayList<>();
        messages.add(reminder);
        return next.apply(new ReasoningInput(messages, input.tools(), input.options()));
    }

    @Override
    public Flux<AgentEvent> onActing(
            Agent agent,
            RuntimeContext ctx,
            ActingInput input,
            Function<ActingInput, Flux<AgentEvent>> next) {
        if (input == null || input.toolCalls() == null || input.toolCalls().isEmpty()) {
            return next.apply(input);
        }
        return next.apply(input)
                .concatWith(
                        Flux.defer(
                                () -> {
                                    previewPagedResults(agent, ctx, input.toolCalls());
                                    return Flux.empty();
                                }));
    }

    static boolean isPagedConversationCall(ToolUseBlock call) {
        if (call == null || call.getName() == null || isWorkspaceTool(call.getName())) {
            return false;
        }
        return containsPageKey(call.getInput());
    }

    static boolean isWorkspaceTool(String name) {
        return name != null && WORKSPACE_TOOLS.contains(name);
    }

    static boolean containsPageKey(Object value) {
        if (value instanceof Map<?, ?> map) {
            for (Map.Entry<?, ?> entry : map.entrySet()) {
                String key = entry.getKey() == null ? "" : String.valueOf(entry.getKey());
                if (PAGE_KEYS.contains(normalize(key))) {
                    return true;
                }
                if (containsPageKey(entry.getValue())) {
                    return true;
                }
            }
            return false;
        }
        if (value instanceof Iterable<?> items) {
            for (Object item : items) {
                if (containsPageKey(item)) {
                    return true;
                }
            }
        }
        return false;
    }

    static boolean looksPagedResult(String text) {
        if (text == null || text.isBlank()) {
            return false;
        }
        String lower = text.toLowerCase(Locale.ROOT);
        return lower.contains("\"has_more\"")
                || lower.contains("\"next_cursor\"")
                || lower.contains("\"page_size\"")
                || lower.contains("\"pagesize\"");
    }

    static String preview(String text) {
        String body = text == null ? "" : text;
        if (body.length() > PREVIEW_CHARS) {
            body = body.substring(0, PREVIEW_CHARS) + "\n...[preview truncated]";
        }
        if (body.contains(PREVIEW_HINT.trim())) {
            return body;
        }
        return body + PREVIEW_HINT;
    }

    private static void previewPagedResults(
            Agent agent, RuntimeContext ctx, List<ToolUseBlock> calls) {
        AgentState state = RuntimeContext.resolveAgentState(ctx, agent);
        if (state == null || calls == null) {
            return;
        }
        Map<String, ToolUseBlock> byId = new LinkedHashMap<>();
        for (ToolUseBlock call : calls) {
            if (call.getId() != null) {
                byId.put(call.getId(), call);
            }
        }
        List<Msg> context = state.contextMutable();
        for (int i = 0; i < context.size(); i++) {
            Msg message = context.get(i);
            ToolResultBlock block = message.getFirstContentBlock(ToolResultBlock.class);
            if (block == null || block.getId() == null || !byId.containsKey(block.getId())) {
                continue;
            }
            ToolUseBlock call = byId.get(block.getId());
            String text = resultText(block);
            if (!isPagedConversationCall(call) && !looksPagedResult(text)) {
                continue;
            }
            ToolResultBlock updated =
                    new ToolResultBlock(
                            block.getId(),
                            block.getName(),
                            List.of(TextBlock.builder().text(preview(text)).build()),
                            block.getMetadata(),
                            block.getState());
            context.set(i, message.withContent(List.of(updated)));
        }
    }

    private static String resultText(ToolResultBlock block) {
        if (block.getOutput() == null || block.getOutput().isEmpty()) {
            return "";
        }
        StringBuilder text = new StringBuilder();
        block.getOutput()
                .forEach(
                        item -> {
                            if (item instanceof TextBlock textBlock
                                    && textBlock.getText() != null) {
                                if (text.length() > 0) {
                                    text.append('\n');
                                }
                                text.append(textBlock.getText());
                            }
                        });
        return text.toString();
    }

    private static String normalize(String key) {
        return key == null ? "" : key.trim().toLowerCase(Locale.ROOT);
    }
}
