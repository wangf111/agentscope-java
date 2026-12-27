package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.builder.control.ControlPlaneClient.CommunicationPref;
import io.agentscope.builder.control.ControlPlaneClient.HotMemoryFact;
import io.agentscope.builder.control.ControlPlaneClient.UserMemoryContextResult;
import io.agentscope.builder.control.ControlPlaneClient.UserMemoryProfile;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.Test;

class UserHotMemoryMiddlewareTest {

    @Test
    void injectsHotMemoryWithinBudgetAndTruncatesOverflow() {
        String longFact = "华大研究院核心战略与工程架构规范要求每次变更可追溯且有完整证据留档。".repeat(80);
        UserMemoryContextResult data =
                new UserMemoryContextResult(
                        "sess-1",
                        "admin",
                        "bot-1",
                        true,
                        true,
                        new UserMemoryProfile("院长", "concise", "", "先给结论，再给依据"),
                        List.of(
                                new HotMemoryFact("f1", "profile", longFact),
                                new HotMemoryFact("f2", "behavior", "严禁回显密码和密钥")),
                        new CommunicationPref("使用简体中文", List.of("结果导向", "避免废话")),
                        true);

        String block = UserHotMemoryMiddleware.formatHotMemoryBlock(data, 1400);
        assertFalse(block.isBlank());
        assertTrue(
                block.length() <= 1400,
                "hot memory must stay within budget, got " + block.length());
        assertTrue(block.contains(UserHotMemoryMiddleware.HOT_MEMORY_HEADER));
        assertTrue(block.contains("user_memory_search"));
        assertTrue(block.contains("院长"));
    }

    @Test
    void cachesSessionSnapshotForByteExactPromptCacheStability() {
        AtomicInteger calls = new AtomicInteger(0);
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-stable",
                        "bot-1",
                        1400,
                        sid -> {
                            int n = calls.incrementAndGet();
                            return new UserMemoryContextResult(
                                    sid,
                                    "admin",
                                    "bot-1",
                                    true,
                                    true,
                                    new UserMemoryProfile("负责人-" + n, "concise", "", "先结论"),
                                    List.of(),
                                    new CommunicationPref("中文", List.of("简洁")),
                                    true);
                        });

        String turn1 = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();
        String turn2 = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();
        String turn3 = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();

        assertEquals(1, calls.get(), "should only load hot memory once per session");
        assertEquals(turn1, turn2);
        assertEquals(turn2, turn3);
        assertTrue(turn1.startsWith("BASE_PROMPT\n\n"));
        assertTrue(turn1.contains("负责人-1"));
    }

    @Test
    void skipsInjectionWhenGlobalEnabledIsFalse() {
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-off", "bot-1", 1400, sid -> UserMemoryContextResult.disabled());

        String out = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();
        assertEquals("BASE_PROMPT", out);
    }
}
