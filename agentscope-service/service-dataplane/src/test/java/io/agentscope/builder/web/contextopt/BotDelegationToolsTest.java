package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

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
        BotDelegationGuidanceMiddleware mw = new BotDelegationGuidanceMiddleware();
        String once = mw.onSystemPrompt(null, null, "base").block();
        assertTrue(once.contains("delegate_to_bot"));
        String twice = mw.onSystemPrompt(null, null, once).block();
        assertEquals(once, twice);
        assertTrue(Mono.just(once).block().contains("[DELEGATION_WAKE]"));
    }
}
