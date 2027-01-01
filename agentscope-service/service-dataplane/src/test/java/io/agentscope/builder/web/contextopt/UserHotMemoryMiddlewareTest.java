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

        assertEquals(
                3,
                calls.get(),
                "later turns reload context so a changed communication rule can be applied");
        assertEquals(turn1, turn2);
        assertEquals(turn2, turn3);
        assertTrue(turn1.startsWith("BASE_PROMPT\n\n"));
        assertTrue(turn1.contains("负责人-1"));
        assertFalse(
                turn2.contains("负责人-2"),
                "unchanged rules must keep the original hot-memory snapshot");
    }

    @Test
    void refreshesOnlyCommunicationRulesWhenTheyChange() {
        AtomicInteger calls = new AtomicInteger(0);
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-rules",
                        "bot-1",
                        1400,
                        sid -> {
                            int n = calls.incrementAndGet();
                            String rules = n == 1 ? "中文" : "始终先给结论";
                            return new UserMemoryContextResult(
                                    sid,
                                    "admin",
                                    "bot-1",
                                    true,
                                    true,
                                    new UserMemoryProfile("负责人-" + n, "concise", "", "先结论"),
                                    List.of(),
                                    new CommunicationPref(rules, List.of("简洁")),
                                    true);
                        });

        String turn1 = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();
        String turn2 = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();
        String turn3 = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();

        assertTrue(turn1.contains("中文"));
        assertTrue(turn2.contains("始终先给结论"));
        assertFalse(turn2.contains("- 沟通规则：中文"));
        assertTrue(turn2.contains("负责人-1"), "profile snapshot must stay from the first load");
        assertFalse(turn2.contains("负责人-2"));
        assertEquals(turn2, turn3);
        assertTrue(turn3.contains("负责人-1"));
    }

    @Test
    void skipsInjectionWhenGlobalEnabledIsFalse() {
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-off", "bot-1", 1400, sid -> UserMemoryContextResult.disabled());

        String out = mw.onSystemPrompt(null, null, "BASE_PROMPT").block();
        assertEquals("BASE_PROMPT", out);
    }

    @Test
    void preservesPreferencesAndBehaviorAndCompleteSearchHintUnderHeavyOverflow() {
        java.util.List<HotMemoryFact> heavyFacts = new java.util.ArrayList<>();
        for (int i = 1; i <= 36; i++) {
            String category = i <= 24 ? "profile" : "behavior";
            heavyFacts.add(
                    new HotMemoryFact(
                            "f-" + i,
                            category,
                            "第"
                                    + i
                                    + "条超长热记忆事实："
                                    + "华大研究院智能体工程交付规范要求证据留档、零回归、低侵入扩展并保持架构演进平滑。".repeat(3)));
        }
        UserMemoryContextResult data =
                new UserMemoryContextResult(
                        "sess-overflow-36",
                        "admin",
                        "bot-1",
                        true,
                        true,
                        new UserMemoryProfile("华大研究院院长", "concise", "", "先给结论再给依据"),
                        heavyFacts,
                        new CommunicationPref("严禁输出套话，使用简体中文", List.of("先给三点结论", "保留关键数字")),
                        true);

        String block = UserHotMemoryMiddleware.formatHotMemoryBlock(data, 1400);
        assertTrue(
                block.length() <= 1400,
                "hot memory block must stay within 1400 char budget, got " + block.length());
        assertTrue(
                block.contains("### 沟通偏好"), "communication preference section must be preserved");
        assertTrue(block.contains("严禁输出套话"), "communication rule must be preserved");
        assertTrue(block.contains("先给三点结论"), "communication preference item must be preserved");
        assertTrue(block.contains("### 行为准则"), "behavior section must be preserved");
        assertTrue(block.contains("先给结论再给依据"), "custom behavior rule must be preserved");
        assertTrue(
                block.endsWith(UserHotMemoryMiddleware.COLD_MEMORY_HINT),
                "footer must end with complete COLD_MEMORY_HINT without truncation");
        assertTrue(
                block.contains("user_memory_search"),
                "full tool name user_memory_search must appear");
        assertFalse(block.contains("user_m..."), "tool name must never be truncated");
    }
}
