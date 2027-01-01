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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyList;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.middleware.ModelCallInput;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import io.agentscope.core.state.AgentState;
import io.agentscope.harness.agent.memory.compaction.CompactionConfig;
import io.agentscope.harness.agent.memory.compaction.ConversationCompactor;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Flux;

class BotRulesTailReminderMiddlewareTest {

    @Test
    void mergesThreePointReminderWithCapAndPreservesUpstreamTodoAndTaskDeliveryReminders() {
        String collabJson =
                """
                {"nested":false,"bots":[
                  {"botId":"b1","name":"开发Bot","description":"负责代码实现、修复与发布"},
                  {"botId":"b2","name":"测试Bot","description":"负责独立回归与验收"}
                ]}
                """;
        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(() -> collabJson, true, false);
        assertEquals(-10, mw.order());

        Msg staleScript =
                Msg.builder()
                        .role(MsgRole.USER)
                        .name("system")
                        .content(
                                TextBlock.builder()
                                        .text(ForkSandboxScriptFirstMiddleware.REMINDER)
                                        .build())
                        .build();
        Msg upstreamTodo =
                Msg.builder()
                        .role(MsgRole.USER)
                        .name("system")
                        .content(
                                TextBlock.builder()
                                        .text("<system-reminder>todo list</system-reminder>")
                                        .build())
                        .metadata(
                                Map.of(
                                        Msg.METADATA_SYNTHETIC,
                                        true,
                                        Msg.METADATA_REMINDER_KIND,
                                        "todo_state"))
                        .build();
        Msg upstreamTask =
                Msg.builder()
                        .role(MsgRole.USER)
                        .name("system")
                        .content(
                                TextBlock.builder()
                                        .text(
                                                "<system-reminder>1 background subagent task"
                                                        + " completed</system-reminder>")
                                        .build())
                        .metadata(
                                Map.of(
                                        Msg.METADATA_SYNTHETIC,
                                        true,
                                        Msg.METADATA_REMINDER_KIND,
                                        "task_delivery"))
                        .build();
        Msg userMsg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .content(TextBlock.builder().text("帮我做一个网页 Demo").build())
                        .build();

        AtomicReference<ModelCallInput> seen = new AtomicReference<>();
        mw.onModelCall(
                        mock(Agent.class),
                        RuntimeContext.builder().sessionId("s1").build(),
                        new ModelCallInput(
                                List.of(staleScript, upstreamTodo, upstreamTask, userMsg),
                                List.of(),
                                GenerateOptions.builder().build(),
                                mock(Model.class)),
                        in -> {
                            seen.set(in);
                            return Flux.empty();
                        })
                .collectList()
                .block();

        List<Msg> out = seen.get().messages();
        // staleScript stripped; upstreamTodo, upstreamTask, userMsg kept; 1 rules_tail appended
        assertEquals(4, out.size());
        assertEquals("todo_state", out.get(0).getMetadata().get(Msg.METADATA_REMINDER_KIND));
        assertEquals("task_delivery", out.get(1).getMetadata().get(Msg.METADATA_REMINDER_KIND));
        Msg tail = out.get(3);
        assertEquals("rules_tail", tail.getMetadata().get(Msg.METADATA_REMINDER_KIND));
        String txt = tail.getTextContent();
        assertTrue(
                txt.length() <= BotRulesTailReminderMiddleware.MAX_REMINDER_CHARS,
                "len=" + txt.length());
        assertTrue(txt.contains("1. 职责与规则优先于历史"), txt);
        assertTrue(txt.contains("2. 派活规则"), txt);
        assertTrue(txt.contains("开发Bot"), txt);
        assertTrue(txt.contains("3. 脚本执行"), txt);
    }

    @Test
    void botWithoutCollaboratorsOmitsDelegationSection() {
        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(
                        () -> "{\"nested\":false,\"bots\":[]}", false, false);
        String txt = mw.buildMergedReminder();
        assertTrue(txt.contains("1. 职责与规则优先于历史"), txt);
        assertFalse(txt.contains("delegate_to_bot"), txt);
        assertFalse(txt.contains("派活规则"), txt);
    }

    @Test
    void childSessionUsesNoRedelegateRuleAndIsDetectedForToolExclusion() {
        String nestedJson = "{\"nested\":true,\"bots\":[{\"botId\":\"b1\",\"name\":\"Dev\"}]}";
        assertTrue(BotDelegationGuidanceMiddleware.isNestedJson(nestedJson));
        assertFalse(BotDelegationGuidanceMiddleware.isNestedJson("{\"nested\":false,\"bots\":[]}"));

        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(() -> nestedJson, false, false);
        String txt = mw.buildMergedReminder();
        assertTrue(txt.contains("2. 子会话限制"), txt);
        assertTrue(txt.contains("禁止再次调用 delegate_to_bot"), txt);
    }

    @Test
    void compactionLeavesZeroReminderResidueInSessionHistory() {
        Model fakeSummaryModel = mock(Model.class);
        when(fakeSummaryModel.getModelName()).thenReturn("fake-summary");
        when(fakeSummaryModel.stream(anyList(), any(), any()))
                .thenReturn(
                        Flux.just(
                                ChatResponse.builder()
                                        .content(
                                                List.of(
                                                        TextBlock.builder()
                                                                .text("FACTS: done")
                                                                .build()))
                                        .build()));
        List<Msg> history = new ArrayList<>();
        for (int i = 0; i < 6; i++) {
            history.add(
                    Msg.builder()
                            .role(MsgRole.USER)
                            .content(
                                    TextBlock.builder()
                                            .text("user turn " + i + " " + "detail ".repeat(20))
                                            .build())
                            .build());
            history.add(
                    Msg.builder()
                            .role(MsgRole.ASSISTANT)
                            .content(
                                    TextBlock.builder()
                                            .text("asst turn " + i + " " + "answer ".repeat(20))
                                            .build())
                            .build());
        }
        AgentState state = AgentState.builder().build();
        state.contextMutable().addAll(history);

        CompactionConfig cfg =
                CompactionConfig.builder()
                        .triggerMessages(6)
                        .triggerTokens(0)
                        .keepMessages(4)
                        .keepTokens(0)
                        .flushBeforeCompact(false)
                        .offloadBeforeCompact(false)
                        .model(fakeSummaryModel)
                        .build();
        ConversationCompactor compactor = new ConversationCompactor(fakeSummaryModel, null);
        Optional<List<Msg>> compacted =
                compactor
                        .compactIfNeeded(
                                RuntimeContext.builder().sessionId("s4").build(),
                                state.getContext(),
                                cfg,
                                "bot",
                                "s4")
                        .block();
        assertTrue(compacted != null && compacted.isPresent());
        state.contextMutable().clear();
        state.contextMutable().addAll(compacted.get());

        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(
                        () -> "{\"nested\":false,\"bots\":[]}", true, false);
        AtomicReference<ModelCallInput> seen = new AtomicReference<>();
        mw.onModelCall(
                        mock(Agent.class),
                        RuntimeContext.builder().sessionId("s4").build(),
                        new ModelCallInput(
                                state.getContext(),
                                List.of(),
                                GenerateOptions.builder().build(),
                                fakeSummaryModel),
                        in -> {
                            seen.set(in);
                            return Flux.empty();
                        })
                .collectList()
                .block();

        // Request copy has tail reminder; persisted AgentState history has ZERO reminder residue
        assertEquals(state.getContext().size() + 1, seen.get().messages().size());
        for (Msg m : state.getContext()) {
            String t = m.getTextContent() == null ? "" : m.getTextContent();
            assertFalse(t.contains("<system-reminder>"), "residue in history: " + t);
            assertFalse(t.contains("规则优先于历史"), "residue in history: " + t);
        }
    }

    @Test
    void neverStripsSystemMessageEvenWhenContainingSystemReminderAndSandboxKeywords() {
        Msg systemMsg =
                Msg.builder()
                        .role(MsgRole.SYSTEM)
                        .name("system")
                        .content(
                                TextBlock.builder()
                                        .text(
                                                "你是单兵验证助手。每条回复最后一行必须以 【QA-SOLO】 结尾。\n"
                                                    + "Completed tasks are pushed back to you as a"
                                                    + " <system-reminder> block.\n"
                                                    + "[[FORK_SANDBOX_TOOLS]] 批量任务默认写脚本执行。")
                                        .build())
                        .build();
        Msg userMsg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .content(TextBlock.builder().text("你好").build())
                        .build();

        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(
                        () -> "{\"nested\":false,\"bots\":[]}", true, false);
        AtomicReference<ModelCallInput> seen = new AtomicReference<>();
        mw.onModelCall(
                        mock(Agent.class),
                        RuntimeContext.builder().sessionId("s-sys").build(),
                        new ModelCallInput(
                                List.of(systemMsg, userMsg),
                                List.of(),
                                GenerateOptions.builder().build(),
                                mock(Model.class)),
                        in -> {
                            seen.set(in);
                            return Flux.empty();
                        })
                .collectList()
                .block();

        List<Msg> out = seen.get().messages();
        assertEquals(3, out.size(), "SYSTEM + USER + tail reminder must all be present");
        assertEquals(MsgRole.SYSTEM, out.get(0).getRole());
        assertTrue(out.get(0).getTextContent().contains("【QA-SOLO】"));
        assertEquals(MsgRole.USER, out.get(1).getRole());
        assertEquals(MsgRole.USER, out.get(2).getRole());
        assertTrue(out.get(2).getTextContent().contains("规则优先于历史"));
    }
}
