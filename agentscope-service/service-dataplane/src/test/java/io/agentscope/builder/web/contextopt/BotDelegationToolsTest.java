package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.core.agent.RuntimeContext;
import java.util.ArrayList;
import java.util.List;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Mono;

class BotDelegationToolsTest {

    @Test
    void forwardsListCreateCheckAndCancel() {
        List<String> calls = new ArrayList<>();
        BotDelegationTools tools =
                new BotDelegationTools(
                        "sess-1",
                        (path, body) -> {
                            calls.add(path + " " + String.valueOf(body));
                            return "{\"ok\":true}";
                        });
        assertTrue(tools.listAvailableBots().contains("ok"));
        assertTrue(
                tools.delegateToBot("bot-b", "写方案", null, "chain-1", "标题", "executor")
                        .contains("ok"));
        assertTrue(tools.checkDelegations().contains("ok"));
        assertTrue(tools.cancelDelegation("dlg_1").contains("ok"));
        assertEquals("GET /api/internal/sessions/sess-1/available-bots null", calls.get(0));
        assertTrue(calls.get(1).startsWith("POST /api/internal/sessions/sess-1/delegations"));
        assertTrue(calls.get(1).contains("bot-b"));
        assertTrue(calls.get(1).contains("chain-1"));
        assertEquals("GET /api/internal/sessions/sess-1/delegations null", calls.get(2));
        assertTrue(calls.get(3).contains("/delegations/dlg_1/cancel"));
    }

    @Test
    void validatesArgumentsAndParallelTasks() {
        BotDelegationTools tools =
                new BotDelegationTools("sess-1", (path, body) -> String.valueOf(body));
        assertTrue(tools.delegateToBot("", "", null, null, null, null).contains("请提供"));
        assertTrue(tools.delegateToBot(null, null, "{bad", null, null, null).contains("合法 JSON"));
        assertTrue(tools.cancelDelegation(" ").contains("不能为空"));
        String out =
                tools.delegateToBot(
                        null,
                        null,
                        "[{\"targetBotId\":\"b1\",\"task\":\"A\"},{\"target_bot_id\":\"b2\",\"task\":\"B\",\"role\":\"reviewer\"}]",
                        null,
                        null,
                        null);
        assertTrue(out.contains("b1"));
        assertTrue(out.contains("b2"));
        assertTrue(out.contains("reviewer"));
    }

    @Test
    void propagatesControlPlaneRejection() {
        BotDelegationTools tools =
                new BotDelegationTools(
                        "sess-1",
                        (path, body) ->
                                "{\"error\":\"禁止 Bot"
                                        + " 派活给自己\",\"code\":\"self_delegation_forbidden\"}");
        String out = tools.delegateToBot("bot-a", "x", null, null, null, null);
        assertTrue(out.contains("self_delegation_forbidden"));
    }

    @Test
    void guidanceIsStableAndAppendedOnce() {
        BotDelegationGuidanceMiddleware mw =
                new BotDelegationGuidanceMiddleware(
                        () -> "{\"nested\":false,\"bots\":[{\"botId\":\"b1\",\"name\":\"Dev\"}]}");
        String once = mw.onSystemPrompt(null, null, "base").block();
        assertTrue(once.contains("delegate_to_bot"));
        String twice = mw.onSystemPrompt(null, null, once).block();
        assertEquals(once, twice);
        assertTrue(Mono.just(once).block().contains("[DELEGATION_WAKE]"));
    }

    @Test
    void guidanceInjectsVisibleBotsAndReplacesRestrictiveWording() {
        String botsJson =
                """
                {"nested":false,"bots":[
                  {"botId":"b-dev","name":"Demo-开发","description":"负责编写 Python 代码"},
                  {"botId":"b-qa","name":"Demo-测试运维","description":"负责运行测试并核验"}
                ]}
                """;
        BotDelegationGuidanceMiddleware mw = new BotDelegationGuidanceMiddleware(() -> botsJson);
        String out = mw.onSystemPrompt(null, null, "base prompt").block();
        assertTrue(out.contains("Demo-开发"));
        assertTrue(out.contains("负责编写 Python 代码"));
        assertTrue(out.contains("Demo-测试运维"));
        assertTrue(out.contains("内部子代理"));
        assertTrue(out.contains("必须调用 delegate_to_bot"));
        assertTrue(out.contains("普通问答"));
        assertTrue(!out.contains("仅当用户任务确实需要其他 Bot 协同时"));
    }

    @Test
    void guidanceMarksNestedSubsessionAsNonDelegating() {
        BotDelegationGuidanceMiddleware mw =
                new BotDelegationGuidanceMiddleware(() -> "{\"nested\":true,\"bots\":[]}");
        String out = mw.onSystemPrompt(null, null, "base").block();
        assertTrue(out.contains("被派活子会话"));
        assertTrue(out.contains("禁止在本子会话中再次调用 delegate_to_bot"));
    }

    @Test
    void guidanceSkippedWhenNoNamedCollaborator() {
        BotDelegationGuidanceMiddleware mw =
                new BotDelegationGuidanceMiddleware(() -> "{\"nested\":false,\"bots\":[]}");
        RuntimeContext ctx = RuntimeContext.builder().sessionId("solo").build();
        String out = mw.onSystemPrompt(null, ctx, "base").block();
        assertEquals("base", out);
        assertEquals(
                BotDelegationGuidanceMiddleware.SKIP_NO_COLLABORATORS,
                ctx.get(BotDelegationGuidanceMiddleware.SKIP_CONTEXT_KEY));

        BotDelegationGuidanceMiddleware unnamed =
                new BotDelegationGuidanceMiddleware(
                        () -> "{\"nested\":false,\"bots\":[{\"botId\":\"b1\",\"name\":\"\"}]}");
        String unnamedOut = unnamed.onSystemPrompt(null, null, "base").block();
        assertEquals("base", unnamedOut);
    }

    @Test
    void guidanceSkippedWhenCollaboratorQueryFails() {
        BotDelegationGuidanceMiddleware missing = new BotDelegationGuidanceMiddleware(() -> null);
        RuntimeContext ctx = RuntimeContext.builder().sessionId("fail").build();
        assertEquals("base", missing.onSystemPrompt(null, ctx, "base").block());
        assertEquals(
                BotDelegationGuidanceMiddleware.SKIP_QUERY_FAILED,
                ctx.get(BotDelegationGuidanceMiddleware.SKIP_CONTEXT_KEY));

        BotDelegationGuidanceMiddleware broken =
                new BotDelegationGuidanceMiddleware(
                        () -> {
                            throw new IllegalStateException("unavailable");
                        });
        RuntimeContext ctx2 = RuntimeContext.builder().sessionId("fail2").build();
        assertEquals("base", broken.onSystemPrompt(null, ctx2, "base").block());
        assertEquals(
                BotDelegationGuidanceMiddleware.SKIP_QUERY_FAILED,
                ctx2.get(BotDelegationGuidanceMiddleware.SKIP_CONTEXT_KEY));

        BotDelegationGuidanceMiddleware errorBody =
                new BotDelegationGuidanceMiddleware(
                        () -> "{\"error\":\"delegation control plane unavailable\"}");
        RuntimeContext ctx3 = RuntimeContext.builder().sessionId("fail3").build();
        assertEquals("base", errorBody.onSystemPrompt(null, ctx3, "base").block());
        assertEquals(
                BotDelegationGuidanceMiddleware.SKIP_QUERY_FAILED,
                ctx3.get(BotDelegationGuidanceMiddleware.SKIP_CONTEXT_KEY));
    }

    @Test
    void nestedSessionKeepsNoRedelegateGuidance() {
        BotDelegationGuidanceMiddleware mw =
                new BotDelegationGuidanceMiddleware(() -> "{\"nested\":true,\"bots\":[]}");
        RuntimeContext ctx = RuntimeContext.builder().sessionId("child").build();
        String out = mw.onSystemPrompt(null, ctx, "base").block();
        assertTrue(out.contains("禁止在本子会话中再次调用 delegate_to_bot"));
        assertNull(ctx.get(BotDelegationGuidanceMiddleware.SKIP_CONTEXT_KEY));
    }

    @Test
    void guidanceExplainsIsolatedWorkspaceAndArtifactHandoff() {
        BotDelegationGuidanceMiddleware parent =
                new BotDelegationGuidanceMiddleware(
                        () ->
                                "{\"nested\":false,\"bots\":[{\"botId\":\"b1\",\"name\":\"Helper\"}]}");
        String out = parent.onSystemPrompt(null, null, "base").block();
        assertTrue(out.contains("各自隔离的工作区"), out);
        assertTrue(out.contains("相对路径"), out);
        assertTrue(out.contains("只传递任务文本"), out);
        assertTrue(out.contains("read_file"), out);
        assertTrue(out.contains("list_files"), out);
        assertFalse(out.contains("/workspace"), out);

        BotDelegationGuidanceMiddleware child =
                new BotDelegationGuidanceMiddleware(() -> "{\"nested\":true,\"bots\":[]}");
        String nested = child.onSystemPrompt(null, null, "base").block();
        assertTrue(nested.contains("当前会话工作区"), nested);
        assertTrue(nested.contains("相对路径"), nested);
        assertTrue(nested.contains("自动交接给派活方"), nested);
        assertFalse(nested.contains("/workspace"), nested);
    }

    @Test
    void delegateToolDescriptionExplainsTextOnlyDelegationAndRelativePaths() throws Exception {
        java.lang.reflect.Method method = null;
        for (java.lang.reflect.Method candidate : BotDelegationTools.class.getDeclaredMethods()) {
            io.agentscope.core.tool.Tool tool =
                    candidate.getAnnotation(io.agentscope.core.tool.Tool.class);
            if (tool != null && "delegate_to_bot".equals(tool.name())) {
                method = candidate;
            }
        }
        assertTrue(method != null);
        String description = method.getAnnotation(io.agentscope.core.tool.Tool.class).description();
        assertTrue(description.contains("只传递任务文本"), description);
        assertTrue(description.contains("相对路径"), description);
        assertTrue(description.contains("自动交接"), description);
        assertFalse(description.contains("/workspace"), description);
        StringBuilder params = new StringBuilder();
        for (java.lang.reflect.Parameter parameter : method.getParameters()) {
            io.agentscope.core.tool.ToolParam param =
                    parameter.getAnnotation(io.agentscope.core.tool.ToolParam.class);
            if (param != null) {
                params.append(param.name()).append('=').append(param.description()).append('\n');
            }
        }
        String text = params.toString();
        assertTrue(text.contains("task=交给目标 Bot 的任务说明。只传文本"), text);
        assertTrue(text.contains("不要指定共享目录或其他会话的路径"), text);
        assertTrue(text.contains("前序交付文件会自动交接给下一环节"), text);
        assertFalse(text.contains("/workspace"), text);
    }
}
