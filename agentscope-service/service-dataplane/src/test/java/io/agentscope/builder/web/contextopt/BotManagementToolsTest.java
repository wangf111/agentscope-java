package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.ArrayList;
import java.util.List;
import org.junit.jupiter.api.Test;

class BotManagementToolsTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void createsBotAndReturnsStructuredResult() throws Exception {
        List<String> calls = new ArrayList<>();
        BotManagementTools tools =
                new BotManagementTools(
                        "sess-1",
                        (sid, name, desc, prompt) -> {
                            calls.add(sid + "|" + name + "|" + desc + "|" + prompt);
                            return "{\"ok\":true,\"bot\":{\"id\":\"ag-1\",\"name\":\"答疑\",\"description\":\"回答问题\"}}";
                        });
        String created = tools.createBot("  答疑 ", "回答问题", null);
        assertFalse(created.contains("{"));
        assertTrue(created.contains("答疑"));
        assertEquals(List.of("sess-1|答疑|回答问题|"), calls);
        assertTrue(created.contains("Bot id：ag-1"), created);
        assertTrue(created.endsWith("。"), created);
    }

    @Test
    void omitsBotIdWhenControlPlaneReturnsNone() {
        BotManagementTools tools =
                new BotManagementTools(
                        "sess-1",
                        (sid, name, desc, prompt) -> "{\"ok\":true,\"bot\":{\"name\":\"答疑\"}}");
        String created = tools.createBot("答疑", null, null);
        assertFalse(created.contains("Bot id"), created);
        assertTrue(created.contains("答疑"), created);
    }

    @Test
    void rejectsBlankAndOverlongNames() throws Exception {
        List<String> calls = new ArrayList<>();
        BotManagementTools tools =
                new BotManagementTools(
                        "sess-1",
                        (sid, name, desc, prompt) -> {
                            calls.add(name);
                            return "{\"ok\":true}";
                        });
        assertTrue(tools.createBot("   ", null, null).contains("操作未执行"));
        assertTrue(tools.createBot(null, null, null).contains("操作未执行"));
        assertTrue(tools.createBot("名".repeat(65), null, null).contains("操作未执行"));
        assertTrue(calls.isEmpty(), "invalid names must not reach the adapter");
        String ok = tools.createBot("名".repeat(64), null, null);
        assertFalse(ok.contains("{"));
        assertFalse(ok.contains("操作未执行"));
        assertEquals(1, calls.size());
    }

    @Test
    void rejectsOverlongDescriptionAndPrompt() throws Exception {
        BotManagementTools tools =
                new BotManagementTools("sess-1", (sid, name, desc, prompt) -> "{\"ok\":true}");
        assertTrue(tools.createBot("答疑", "d".repeat(501), null).contains("操作未执行"));
        assertTrue(tools.createBot("答疑", null, "p".repeat(8001)).contains("操作未执行"));
    }

    @Test
    void passesThroughDelegationRejection() throws Exception {
        BotManagementTools tools =
                new BotManagementTools(
                        "sess-deleg",
                        (sid, name, desc, prompt) ->
                                "{\"ok\":false,\"code\":\"nested_delegation_forbidden\",\"error\":\"禁止在派活子会话中创建"
                                    + " Bot\"}");
        String out = tools.createBot("答疑", null, null);
        assertTrue(out.contains("操作未执行"));
        assertTrue(out.contains("禁止在派活子会话中创建 Bot"));

        BotManagementTools detailOnly =
                new BotManagementTools(
                        "sess-x", (sid, name, desc, prompt) -> "{\"detail\":\"无权操作该会话或会话不存在\"}");
        String denied = detailOnly.createBot("答疑", null, null);
        assertFalse(denied.contains("{"));
        assertTrue(denied.contains("无权操作该会话或会话不存在"));
    }

    @Test
    void disabledSwitchMeansNotRegistered() {
        BotManagementProperties off = new BotManagementProperties(false, "http://127.0.0.1:52775");
        BotManagementProperties on = new BotManagementProperties(true, "http://127.0.0.1:52775");
        assertFalse(off.isEnabled());
        assertTrue(on.isEnabled());
    }

    @Test
    void resolvesAdapterUrlFromExplicitThenBotCommOriginThenLoopback() {
        assertEquals(
                "http://adapter:9000",
                BotManagementProperties.resolveAdapterUrl(
                        "http://adapter:9000/", "http://host.docker.internal:52775/mcp/bot-comm"));
        assertEquals(
                "http://host.docker.internal:52775",
                BotManagementProperties.resolveAdapterUrl(
                        "", "http://host.docker.internal:52775/mcp/bot-comm"));
        assertEquals("", BotManagementProperties.resolveAdapterUrl("", ""));
        org.junit.jupiter.api.Assertions.assertThrows(
                IllegalStateException.class, () -> new BotManagementProperties(true, "", ""));
        BotManagementProperties disabledNoUrl = new BotManagementProperties(false, "", "");
        assertFalse(disabledNoUrl.isEnabled());
        assertEquals("", disabledNoUrl.getAdapterUrl());
    }

    @Test
    void guidanceTellsBotToCallCreateBot() {
        BotManagementGuidanceMiddleware middleware = new BotManagementGuidanceMiddleware();
        String prompt = middleware.onSystemPrompt(null, null, "你是助手").block();
        assertTrue(prompt.startsWith("你是助手"));
        assertTrue(prompt.contains("## 创建新 Bot"));
        assertTrue(prompt.contains("直接调用 create_bot"));
        assertTrue(prompt.contains("不要推辞"));
        assertTrue(prompt.contains("立即创建"));
        assertTrue(prompt.contains("非空的 system_prompt"));
        assertTrue(prompt.contains("才简短追问一次用途"));
        assertTrue(prompt.contains("Bot id"));
        assertTrue(prompt.contains("update_bot_rules"));
        assertTrue(prompt.contains("add_bot_reference_link"));
        assertTrue(prompt.contains("先调用 list_global_connectors"));
        assertTrue(prompt.contains("绝不编造连接器 ID"));
        assertTrue(prompt.contains("「参考资料」页上传文档"));
        assertTrue(prompt.contains("「打开新 Bot」按钮"));
        assertFalse(prompt.contains("默认创建空白 Bot"));
        String again = middleware.onSystemPrompt(null, null, prompt).block();
        assertEquals(prompt, again, "guidance must not be appended twice");
    }
}
