package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.builder.control.ControlPlaneClient.CommunicationPref;
import io.agentscope.builder.control.ControlPlaneClient.HotMemoryFact;
import io.agentscope.builder.control.ControlPlaneClient.UserMemoryContextResult;
import io.agentscope.builder.control.ControlPlaneClient.UserMemoryProfile;
import io.agentscope.core.agent.RuntimeContext;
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
                        true,
                        "");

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
                                    true,
                                    "");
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
                                    true,
                                    "");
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
                        true,
                        "");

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

    private static UserMemoryContextResult mem(String sid, boolean global, String rules) {
        return new UserMemoryContextResult(
                sid,
                "admin",
                "bot-1",
                global,
                true,
                new UserMemoryProfile("负责人", "concise", "", "先结论"),
                List.of(),
                new CommunicationPref(rules, List.of("简洁")),
                true,
                "");
    }

    private static boolean flagged(RuntimeContext ctx) {
        return Boolean.TRUE.equals(ctx.get(UserHotMemoryMiddleware.RULES_CHANGED_CONTEXT_KEY));
    }

    @Test
    void signalsRulesChangeForV1ToV2AndClearButNotUnchangedOrFirstLoad() {
        java.util.concurrent.atomic.AtomicReference<String> rules =
                new java.util.concurrent.atomic.AtomicReference<>("V1-RULE");
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-signal", "bot-1", 1400, sid -> mem(sid, true, rules.get()));

        RuntimeContext first = RuntimeContext.builder().sessionId("sess-signal").build();
        mw.onSystemPrompt(null, first, "BASE").block();
        assertFalse(flagged(first), "first load must not signal");

        RuntimeContext same = RuntimeContext.builder().sessionId("sess-signal").build();
        mw.onSystemPrompt(null, same, "BASE").block();
        assertFalse(flagged(same), "unchanged rules must not signal");

        rules.set("V2-RULE");
        RuntimeContext changed = RuntimeContext.builder().sessionId("sess-signal").build();
        String v2 = mw.onSystemPrompt(null, changed, "BASE").block();
        assertTrue(flagged(changed));
        assertTrue(v2.contains("V2-RULE"));
        assertTrue(flagged(changed), "same call keeps the flag for later model calls");

        RuntimeContext after = RuntimeContext.builder().sessionId("sess-signal").build();
        mw.onSystemPrompt(null, after, "BASE").block();
        assertFalse(flagged(after), "next turn must not keep the signal");

        rules.set("   ");
        RuntimeContext cleared = RuntimeContext.builder().sessionId("sess-signal").build();
        String clearedPrompt = mw.onSystemPrompt(null, cleared, "BASE").block();
        assertTrue(flagged(cleared), "clearing rules is a change");
        assertFalse(clearedPrompt.contains("V2-RULE"));

        rules.set("V3-RULE");
        RuntimeContext fromEmpty = RuntimeContext.builder().sessionId("sess-signal").build();
        mw.onSystemPrompt(null, fromEmpty, "BASE").block();
        assertTrue(flagged(fromEmpty), "setting rules from empty is a change");
    }

    @Test
    void refreshFailureDoesNotSignalUntilALaterSuccessfulChange() {
        AtomicInteger calls = new AtomicInteger();
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-fail",
                        "bot-1",
                        1400,
                        sid -> {
                            int n = calls.incrementAndGet();
                            if (n == 2) {
                                throw new IllegalStateException("temporary");
                            }
                            return mem(sid, true, n == 1 ? "V1-RULE" : "V2-RULE");
                        });
        RuntimeContext first = RuntimeContext.builder().sessionId("sess-fail").build();
        mw.onSystemPrompt(null, first, "BASE").block();
        RuntimeContext failed = RuntimeContext.builder().sessionId("sess-fail").build();
        String kept = mw.onSystemPrompt(null, failed, "BASE").block();
        assertFalse(flagged(failed));
        assertTrue(kept.contains("V1-RULE"));

        RuntimeContext later = RuntimeContext.builder().sessionId("sess-fail").build();
        String updated = mw.onSystemPrompt(null, later, "BASE").block();
        assertTrue(flagged(later));
        assertTrue(updated.contains("V2-RULE"));
    }

    @Test
    void initialLoadFailureDoesNotSignalAndLaterTurnsDoNotRefresh() {
        AtomicInteger calls = new AtomicInteger();
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-init-fail",
                        "bot-1",
                        1400,
                        sid -> {
                            if (calls.incrementAndGet() == 1) {
                                throw new IllegalStateException("down");
                            }
                            return mem(sid, true, "V2-RULE");
                        });
        RuntimeContext first = RuntimeContext.builder().sessionId("sess-init-fail").build();
        mw.onSystemPrompt(null, first, "BASE").block();
        assertFalse(flagged(first));
        RuntimeContext second = RuntimeContext.builder().sessionId("sess-init-fail").build();
        mw.onSystemPrompt(null, second, "BASE").block();
        assertFalse(
                flagged(second), "failed first snapshot is kept and is not treated as a change");
    }

    @Test
    void globalMemoryDisabledDoesNotSignalRulesChange() {
        java.util.concurrent.atomic.AtomicReference<Boolean> global =
                new java.util.concurrent.atomic.AtomicReference<>(false);
        java.util.concurrent.atomic.AtomicReference<String> rules =
                new java.util.concurrent.atomic.AtomicReference<>("V1-RULE");
        UserHotMemoryMiddleware mw =
                new UserHotMemoryMiddleware(
                        "sess-off-signal",
                        "bot-1",
                        1400,
                        sid -> mem(sid, global.get(), rules.get()));
        RuntimeContext first = RuntimeContext.builder().sessionId("sess-off-signal").build();
        mw.onSystemPrompt(null, first, "BASE").block();
        rules.set("V2-RULE");
        RuntimeContext changed = RuntimeContext.builder().sessionId("sess-off-signal").build();
        String out = mw.onSystemPrompt(null, changed, "BASE").block();
        assertEquals("BASE", out);
        assertFalse(flagged(changed));
    }

    @Test
    void rebuiltMiddlewareFirstLoadDoesNotSignalEvenIfRulesDifferFromPreviousInstance() {
        UserHotMemoryMiddleware rebuilt =
                new UserHotMemoryMiddleware(
                        "sess-rebuild", "bot-1", 1400, sid -> mem(sid, true, "V2-RULE"));
        RuntimeContext ctx = RuntimeContext.builder().sessionId("sess-rebuild").build();
        String out = rebuilt.onSystemPrompt(null, ctx, "BASE").block();
        assertTrue(out.contains("V2-RULE"));
        assertFalse(
                flagged(ctx), "restart or rebuild has no previous snapshot, so it must not signal");
    }

    @Test
    void surfacesReferencesHintEvenWithoutHotFacts() {
        UserMemoryContextResult data =
                new UserMemoryContextResult(
                        "sess-ref",
                        "admin",
                        "bot-1",
                        true,
                        false,
                        null,
                        List.of(),
                        null,
                        false,
                        "参考资料路径：references/guide.md；链接：https://example.com/sop");
        String block = UserHotMemoryMiddleware.formatHotMemoryBlock(data, 1400);
        assertTrue(block.contains("references/guide.md"));
        assertTrue(block.contains("https://example.com/sop"));
    }
}
