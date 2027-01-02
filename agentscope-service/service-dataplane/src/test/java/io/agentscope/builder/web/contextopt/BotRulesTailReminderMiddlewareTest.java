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

    private List<Msg> invokeTail(
            BotRulesTailReminderMiddleware mw, RuntimeContext ctx, List<Msg> messages) {
        AtomicReference<ModelCallInput> seen = new AtomicReference<>();
        mw.onModelCall(
                        mock(Agent.class),
                        ctx,
                        new ModelCallInput(
                                messages,
                                List.of(),
                                GenerateOptions.builder().build(),
                                mock(Model.class)),
                        in -> {
                            seen.set(in);
                            return Flux.empty();
                        })
                .collectList()
                .block();
        return seen.get().messages();
    }

    @Test
    void rulesChangedNoticeAppearsOnlyWhenPerCallFlagIsSetAndStaysWithinCap() {
        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(
                        () -> "{\"nested\":false,\"bots\":[]}", true, false);
        Msg user =
                Msg.builder()
                        .role(MsgRole.USER)
                        .content(TextBlock.builder().text("继续").build())
                        .build();
        RuntimeContext plain = RuntimeContext.builder().sessionId("s-plain").build();
        String normal = invokeTail(mw, plain, List.of(user)).get(1).getTextContent();
        assertFalse(normal.contains(BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE));

        RuntimeContext changed = RuntimeContext.builder().sessionId("s-changed").build();
        changed.put(UserHotMemoryMiddleware.RULES_CHANGED_CONTEXT_KEY, Boolean.TRUE);
        List<Msg> first = invokeTail(mw, changed, List.of(user));
        List<Msg> second = invokeTail(mw, changed, List.of(user));
        String once = first.get(first.size() - 1).getTextContent();
        String twice = second.get(second.size() - 1).getTextContent();
        assertTrue(once.contains(BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE), once);
        assertEquals(once, twice, "every model call in the changed turn keeps the notice");
        assertTrue(
                once.indexOf("1. 职责与规则优先于历史")
                        < once.indexOf(BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE));
        assertTrue(
                once.length() <= BotRulesTailReminderMiddleware.MAX_REMINDER_CHARS,
                "len=" + once.length());
        assertEquals(
                "rules_tail",
                first.get(first.size() - 1).getMetadata().get(Msg.METADATA_REMINDER_KIND));

        RuntimeContext nextTurn = RuntimeContext.builder().sessionId("s-changed").build();
        String later = invokeTail(mw, nextTurn, List.of(user)).get(1).getTextContent();
        assertFalse(later.contains(BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE));
    }

    @Test
    void rulesChangedNoticeSurvivesTruncationAndPreservesUpstreamRemindersWithoutHistoryResidue() {
        String longName = "协作机器人名称特别长".repeat(40);
        String collab =
                "{\"nested\":false,\"bots\":[{\"botId\":\"b1\",\"name\":\""
                        + longName
                        + "\",\"description\":\"desc\"}]}";
        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(() -> collab, true, false);
        Msg todo =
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
        Msg task =
                Msg.builder()
                        .role(MsgRole.USER)
                        .name("system")
                        .content(
                                TextBlock.builder()
                                        .text("<system-reminder>task done</system-reminder>")
                                        .build())
                        .metadata(
                                Map.of(
                                        Msg.METADATA_SYNTHETIC,
                                        true,
                                        Msg.METADATA_REMINDER_KIND,
                                        "task_delivery"))
                        .build();
        Msg user =
                Msg.builder()
                        .role(MsgRole.USER)
                        .content(TextBlock.builder().text("继续").build())
                        .build();
        List<Msg> history = new ArrayList<>(List.of(todo, task, user));
        AgentState state = AgentState.builder().build();
        state.contextMutable().addAll(history);

        RuntimeContext ctx = RuntimeContext.builder().sessionId("s-cap").build();
        ctx.put(UserHotMemoryMiddleware.RULES_CHANGED_CONTEXT_KEY, Boolean.TRUE);
        List<Msg> out = invokeTail(mw, ctx, history);
        assertEquals("todo_state", out.get(0).getMetadata().get(Msg.METADATA_REMINDER_KIND));
        assertEquals("task_delivery", out.get(1).getMetadata().get(Msg.METADATA_REMINDER_KIND));
        String tail = out.get(out.size() - 1).getTextContent();
        assertTrue(tail.contains(BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE), tail);
        assertTrue(
                tail.length() <= BotRulesTailReminderMiddleware.MAX_REMINDER_CHARS,
                "len=" + tail.length());
        assertTrue(tail.endsWith("</system-reminder>"), tail);
        for (Msg m : state.contextMutable()) {
            String text = m.getTextContent() == null ? "" : m.getTextContent();
            assertFalse(text.contains(BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE));
            assertFalse(text.contains("规则优先于历史"));
        }
    }

    @Test
    void clearedRulesUseGenericNoticeOnlyOnTheChangedTurn() {
        AtomicReference<String> rules = new AtomicReference<>("");
        UserHotMemoryMiddleware hot =
                new UserHotMemoryMiddleware(
                        "sess-clear",
                        "bot-1",
                        1400,
                        sid ->
                                new io.agentscope.builder.control.ControlPlaneClient
                                        .UserMemoryContextResult(
                                        sid,
                                        "admin",
                                        "bot-1",
                                        true,
                                        true,
                                        new io.agentscope.builder.control.ControlPlaneClient
                                                .UserMemoryProfile("负责人", "concise", "", "先结论"),
                                        List.of(),
                                        new io.agentscope.builder.control.ControlPlaneClient
                                                .CommunicationPref(rules.get(), List.of()),
                                        true,
                                        ""));
        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(() -> null, true, false);
        String updated = BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE;
        String cleared = BotRulesTailReminderMiddleware.RULES_CLEARED_NOTICE;
        assertEquals("当前没有沟通规则，之前规则要求的格式、标签、称呼等一律不再适用，按默认方式回复。", cleared);

        String[] sequence = {
            "", "   ", "A-FORMAT", "B-FORMAT", "B-FORMAT", "  ", "", null, "C-FORMAT", ""
        };
        String[] expected = {
            null, null, updated, updated, null, cleared, null, null, updated, cleared
        };
        List<Msg> history = new ArrayList<>();
        Msg todo =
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
        history.add(todo);
        history.add(
                Msg.builder()
                        .role(MsgRole.USER)
                        .content(TextBlock.builder().text("继续").build())
                        .build());
        AgentState state = AgentState.builder().build();
        state.contextMutable().addAll(history);

        for (int i = 0; i < sequence.length; i++) {
            rules.set(sequence[i]);
            RuntimeContext ctx = RuntimeContext.builder().sessionId("sess-clear").build();
            hot.onSystemPrompt(null, ctx, "BASE").block();
            for (int call = 0; call < 2; call++) {
                List<Msg> out = invokeTail(mw, ctx, history);
                assertEquals(todo, out.get(0));
                String text = out.get(out.size() - 1).getTextContent();
                assertEquals(updated.equals(expected[i]), text.contains(updated), "turn " + i);
                assertEquals(cleared.equals(expected[i]), text.contains(cleared), "turn " + i);
                assertTrue(text.length() <= BotRulesTailReminderMiddleware.MAX_REMINDER_CHARS);
            }
        }
        for (Msg m : state.contextMutable()) {
            String text = m.getTextContent() == null ? "" : m.getTextContent();
            assertFalse(text.contains(cleared));
            assertFalse(text.contains(updated));
        }
    }

    @Test
    void clearedRulesNoticeSurvivesTruncation() {
        String collab =
                "{\"nested\":false,\"bots\":[{\"botId\":\"b1\",\"name\":\""
                        + "很长的协作机器人名称".repeat(80)
                        + "\",\"description\":\"desc\"}]}";
        BotRulesTailReminderMiddleware mw =
                new BotRulesTailReminderMiddleware(() -> collab, true, true);
        Msg user =
                Msg.builder()
                        .role(MsgRole.USER)
                        .content(TextBlock.builder().text("继续").build())
                        .build();
        RuntimeContext ctx = RuntimeContext.builder().sessionId("s-clear-cap").build();
        ctx.put(UserHotMemoryMiddleware.RULES_CHANGED_CONTEXT_KEY, Boolean.TRUE);
        ctx.put(UserHotMemoryMiddleware.RULES_CLEARED_CONTEXT_KEY, Boolean.TRUE);
        List<Msg> out = invokeTail(mw, ctx, List.of(user));
        Msg last = out.get(out.size() - 1);
        String reminder =
                last.getTextContent().substring(last.getTextContent().indexOf("<system-reminder>"));
        assertTrue(reminder.contains(BotRulesTailReminderMiddleware.RULES_CLEARED_NOTICE));
        assertFalse(reminder.contains(BotRulesTailReminderMiddleware.RULES_CHANGED_NOTICE));
        assertTrue(reminder.length() <= BotRulesTailReminderMiddleware.MAX_REMINDER_CHARS);
        assertTrue(reminder.endsWith("</system-reminder>"));
        assertEquals("继续", user.getTextContent());
    }
}
