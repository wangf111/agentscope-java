package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.JsonNode;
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
        JsonNode out = MAPPER.readTree(tools.createBot("  答疑 ", "回答问题", null));
        assertTrue(out.path("ok").asBoolean());
        assertEquals("ag-1", out.path("bot").path("id").asText());
        assertEquals("答疑", out.path("bot").path("name").asText());
        assertEquals("回答问题", out.path("bot").path("description").asText());
        assertEquals(List.of("sess-1|答疑|回答问题|"), calls);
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
        assertFalse(MAPPER.readTree(tools.createBot("   ", null, null)).path("ok").asBoolean());
        assertFalse(MAPPER.readTree(tools.createBot(null, null, null)).path("ok").asBoolean());
        assertFalse(
                MAPPER.readTree(tools.createBot("名".repeat(65), null, null))
                        .path("ok")
                        .asBoolean());
        assertTrue(calls.isEmpty(), "invalid names must not reach the adapter");
        JsonNode ok = MAPPER.readTree(tools.createBot("名".repeat(64), null, null));
        assertTrue(ok.path("ok").asBoolean());
        assertEquals(1, calls.size());
    }

    @Test
    void rejectsOverlongDescriptionAndPrompt() throws Exception {
        BotManagementTools tools =
                new BotManagementTools("sess-1", (sid, name, desc, prompt) -> "{\"ok\":true}");
        assertFalse(
                MAPPER.readTree(tools.createBot("答疑", "d".repeat(501), null))
                        .path("ok")
                        .asBoolean());
        assertFalse(
                MAPPER.readTree(tools.createBot("答疑", null, "p".repeat(8001)))
                        .path("ok")
                        .asBoolean());
    }

    @Test
    void passesThroughDelegationRejection() throws Exception {
        BotManagementTools tools =
                new BotManagementTools(
                        "sess-deleg",
                        (sid, name, desc, prompt) ->
                                "{\"ok\":false,\"code\":\"nested_delegation_forbidden\",\"error\":\"禁止在派活子会话中创建"
                                    + " Bot\"}");
        JsonNode out = MAPPER.readTree(tools.createBot("答疑", null, null));
        assertFalse(out.path("ok").asBoolean());
        assertEquals("禁止在派活子会话中创建 Bot", out.path("error").asText());

        BotManagementTools detailOnly =
                new BotManagementTools(
                        "sess-x", (sid, name, desc, prompt) -> "{\"detail\":\"无权操作该会话或会话不存在\"}");
        JsonNode denied = MAPPER.readTree(detailOnly.createBot("答疑", null, null));
        assertFalse(denied.path("ok").asBoolean());
        assertEquals("无权操作该会话或会话不存在", denied.path("error").asText());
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
        assertEquals("http://127.0.0.1:52775", BotManagementProperties.resolveAdapterUrl("", ""));
    }

    @Test
    void guidanceTellsBotToCallCreateBot() {
        BotManagementGuidanceMiddleware middleware = new BotManagementGuidanceMiddleware();
        String prompt = middleware.onSystemPrompt(null, null, "你是助手").block();
        assertTrue(prompt.startsWith("你是助手"));
        assertTrue(prompt.contains("## 创建新 Bot"));
        assertTrue(prompt.contains("直接调用 create_bot"));
        assertTrue(prompt.contains("不要推辞"));
        String again = middleware.onSystemPrompt(null, null, prompt).block();
        assertEquals(prompt, again, "guidance must not be appended twice");
    }
}
