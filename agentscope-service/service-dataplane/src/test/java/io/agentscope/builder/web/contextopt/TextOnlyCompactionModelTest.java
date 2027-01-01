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
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import io.agentscope.core.model.ToolSchema;
import io.agentscope.harness.agent.memory.compaction.CompactionConfig;
import io.opentelemetry.api.common.AttributeKey;
import io.opentelemetry.sdk.OpenTelemetrySdk;
import io.opentelemetry.sdk.common.CompletableResultCode;
import io.opentelemetry.sdk.trace.SdkTracerProvider;
import io.opentelemetry.sdk.trace.data.SpanData;
import io.opentelemetry.sdk.trace.export.SimpleSpanProcessor;
import io.opentelemetry.sdk.trace.export.SpanExporter;
import java.util.Collection;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Flux;

class TextOnlyCompactionModelTest {

    private static Msg factPrompt(String formattedMessages) {
        String prompt =
                ContextCompactionProperties.FACT_ONLY_SUMMARY_PROMPT.replace(
                        "{messages}", formattedMessages);
        return Msg.builder()
                .role(MsgRole.USER)
                .content(TextBlock.builder().text(prompt).build())
                .build();
    }

    private static Model fixedReplyModel(
            String reply, AtomicReference<String> capturedPrompt, String finishReason) {
        return new Model() {
            @Override
            public Flux<ChatResponse> stream(
                    List<Msg> messages, List<ToolSchema> tools, GenerateOptions options) {
                if (capturedPrompt != null && messages != null && !messages.isEmpty()) {
                    capturedPrompt.set(messages.get(0).getTextContent());
                }
                ChatResponse.Builder b =
                        ChatResponse.builder()
                                .content(List.of(TextBlock.builder().text(reply).build()));
                if (finishReason != null) {
                    b.finishReason(finishReason);
                }
                return Flux.just(b.build());
            }

            @Override
            public String getModelName() {
                return "test-model";
            }
        };
    }

    private static String runOnce(Model wrapped, List<Msg> input) {
        List<ChatResponse> list = wrapped.stream(input, null, null).collectList().block();
        assertNotNull(list);
        StringBuilder sb = new StringBuilder();
        for (ChatResponse r : list) {
            if (r.getContent() != null) {
                for (var b : r.getContent()) {
                    if (b instanceof TextBlock tb && tb.getText() != null) {
                        sb.append(tb.getText());
                    }
                }
            }
        }
        return sb.toString();
    }

    @Test
    void firstCompactionParsesJsonRendersAndRoundTripsSpecialCharsLosslessly() {
        String json =
                "```json\n"
                        + "[\n"
                        + "  {\"key\":\"项目\\\"代号\\\"\",\"value\":\"项目代号：ORION-9981\\n"
                        + "含</summary>标签与\\\\反斜杠\",\"status\":\"active\"},\n"
                        + "  {\"key\":\"预算\",\"value\":\"预算：42 万元\",\"status\":\"active\"},\n"
                        + "  {\"key\":\"owner_1\",\"value\":\"负责人：陈工\",\"status\":\"active\"}\n"
                        + "]\n"
                        + "```";
        AtomicReference<String> seenPrompt = new AtomicReference<>();
        Model wrapped = TextOnlyCompactionModel.wrap(fixedReplyModel(json, seenPrompt, "stop"));

        String rendered = runOnce(wrapped, List.of(factPrompt("Human: 项目代号 ORION-9981")));
        assertTrue(seenPrompt.get().contains("OUTPUT FORMAT (STRICT JSON ARRAY ONLY"));
        assertTrue(rendered.contains("ORION-9981"));
        assertTrue(rendered.contains("〔key: \"预算\"〕"));
        assertFalse(rendered.contains("</summary>"), "Value must escape </summary>");

        TextOnlyCompactionModel.ParsedPriorSummary roundTrip =
                TextOnlyCompactionModel.parseRenderedSummary(rendered);
        assertFalse(roundTrip.hadLegacyLines());
        assertEquals(3, roundTrip.entries().size());
        assertEquals("项目\"代号\"", roundTrip.entries().get(0).key());
        assertEquals("项目代号：ORION-9981\n含</summary>标签与\\反斜杠", roundTrip.entries().get(0).value());
        assertEquals("预算", roundTrip.entries().get(1).key());
        assertEquals("预算：42 万元", roundTrip.entries().get(1).value());
    }

    @Test
    void factUpdateWithSameKeyReplacesOldValueKeepingOnlyLatest() {
        String prior =
                "- 项目代号：ORION-9981 〔key: \"project_code\"〕\n"
                        + "- 预算：42 万元 〔key: \"budget\"〕\n"
                        + "- 负责人：陈工 〔key: \"owner\"〕";
        String updateJson = "[{\"key\":\"budget\",\"value\":\"预算：50 万元\",\"status\":\"active\"}]";
        AtomicReference<String> seenPrompt = new AtomicReference<>();
        Model wrapped =
                TextOnlyCompactionModel.wrap(fixedReplyModel(updateJson, seenPrompt, "stop"));

        String result =
                runOnce(
                        wrapped,
                        List.of(
                                factPrompt(
                                        "Human: <summary>\n"
                                                + prior
                                                + "\n</summary>\n\nHuman: 预算改为 50 万元")));

        assertTrue(seenPrompt.get().contains("〔key: \"budget\"〕"));
        assertTrue(result.contains("预算：50 万元"));
        assertFalse(result.contains("42 万元"), "Old value must be replaced when key updated");
        assertTrue(result.contains("ORION-9981"));
        assertTrue(result.contains("陈工"));
    }

    @Test
    void supersededKeepsBadgeAndDeletedRemovesEntry() {
        String prior =
                "- 项目代号：ORION-9981 〔key: \"code\"〕\n"
                        + "- 预算：42 万元 〔key: \"budget_old\"〕\n"
                        + "- 临时备注：待删 〔key: \"temp_note\"〕";
        String reply =
                "[{\"key\":\"budget_old\",\"value\":\"预算：42"
                    + " 万元\",\"status\":\"superseded\"},{\"key\":\"budget_new\",\"value\":\"预算：50"
                    + " 万元\",\"status\":\"active\"},{\"key\":\"temp_note\",\"status\":\"deleted\"}"
                    + "]";
        Model wrapped = TextOnlyCompactionModel.wrap(fixedReplyModel(reply, null, "stop"));
        String out =
                runOnce(
                        wrapped,
                        List.of(factPrompt("Human: <summary>\n" + prior + "\n</summary>")));

        assertTrue(out.contains("- 〔已作废〕预算：42 万元 〔key: \"budget_old\"〕"));
        assertTrue(out.contains("- 预算：50 万元 〔key: \"budget_new\"〕"));
        assertTrue(out.contains("ORION-9981"));
        assertFalse(out.contains("temp_note"));
        assertFalse(out.contains("待删"));

        Model nextWrapped = TextOnlyCompactionModel.wrap(fixedReplyModel("[]", null, "stop"));
        String out2 =
                runOnce(
                        nextWrapped,
                        List.of(factPrompt("Human: <summary>\n" + out + "\n</summary>")));
        assertTrue(out2.contains("〔已作废〕预算：42 万元"));
        assertTrue(out2.contains("预算：50 万元"));
        assertFalse(out2.contains("temp_note"));
    }

    @Test
    void parseFailureFallsBackWithoutLosingAnyFacts() {
        String prior = "- 项目代号：ORION-9981 〔key: \"code\"〕\n" + "- 预算：42 万元 〔key: \"budget\"〕";

        Model m1 = TextOnlyCompactionModel.wrap(fixedReplyModel("抱歉，新进展：上线日期改为周五。", null, "stop"));
        String fb1 =
                runOnce(m1, List.of(factPrompt("Human: <summary>\n" + prior + "\n</summary>")));
        assertTrue(fb1.contains("ORION-9981"));
        assertTrue(fb1.contains("42 万元"));
        assertTrue(fb1.contains("上线日期改为周五"));

        assertNull(
                TextOnlyCompactionModel.parseModelJsonOutput(
                        "{\"key\":\"a\",\"value\":\"b\",\"status\":\"active\"}"));
        assertNull(
                TextOnlyCompactionModel.parseModelJsonOutput(
                        "[{\"key\":\"a\",\"status\":\"active\"}]"));
        assertNull(
                TextOnlyCompactionModel.parseModelJsonOutput(
                        "[{\"key\":\"a\",\"value\":\"b\",\"status\":\"unknown\"}]"));
        assertNull(
                TextOnlyCompactionModel.parseModelJsonOutput(
                        "[{\"key\":\"a\",\"value\":\"1\",\"status\":\"active\"},"
                                + "{\"key\":\"a\",\"value\":\"2\",\"status\":\"active\"}]"));

        String partialBad =
                "[{\"key\":\"budget\",\"status\":\"deleted\"},"
                        + "{\"key\":\"bad\",\"value\":\"x\",\"status\":\"invalid_status\"}]";
        Model m2 = TextOnlyCompactionModel.wrap(fixedReplyModel(partialBad, null, "stop"));
        String fb2 =
                runOnce(m2, List.of(factPrompt("Human: <summary>\n" + prior + "\n</summary>")));
        assertTrue(fb2.contains("ORION-9981"));
        assertTrue(fb2.contains("42 万元"), "Partial parse failure must NOT apply deleted item");
    }

    @Test
    void softCapDropsOldestSupersededFirstAndEmitsOtelAlertWithoutTruncatingActiveFacts() {
        List<SpanData> exported = new CopyOnWriteArrayList<>();
        SpanExporter captureExporter =
                new SpanExporter() {
                    @Override
                    public CompletableResultCode export(Collection<SpanData> spans) {
                        exported.addAll(spans);
                        return CompletableResultCode.ofSuccess();
                    }

                    @Override
                    public CompletableResultCode flush() {
                        return CompletableResultCode.ofSuccess();
                    }

                    @Override
                    public CompletableResultCode shutdown() {
                        return CompletableResultCode.ofSuccess();
                    }
                };
        SdkTracerProvider provider =
                SdkTracerProvider.builder()
                        .addSpanProcessor(SimpleSpanProcessor.create(captureExporter))
                        .build();
        OpenTelemetrySdk sdk = OpenTelemetrySdk.builder().setTracerProvider(provider).build();
        var tracer = sdk.getTracer("test");

        try {
            String replyWithSuperseded =
                    "[{\"key\":\"old1\",\"value\":\"旧方案一：很长的已作废描述信息用于测试裁剪\",\"status\":\"superseded\"},"
                        + "{\"key\":\"old2\",\"value\":\"旧方案二：第二条已作废描述\",\"status\":\"superseded\"},"
                        + "{\"key\":\"k1\",\"value\":\"有效事实一：ORION-9981\",\"status\":\"active\"}]";
            Model m1 =
                    TextOnlyCompactionModel.wrapForTest(
                            fixedReplyModel(replyWithSuperseded, null, "stop"), 90, tracer);
            String out1 = runOnce(m1, List.of(factPrompt("Human: test")));
            assertTrue(out1.contains("ORION-9981"));
            assertFalse(out1.contains("old1"), "Oldest superseded entry should be dropped first");
            assertEquals(0, exported.size(), "No alert when dropping superseded fits within cap");

            String secretValue = "绝密项目代号-SECRET-FACT-VALUE-99999";
            String replyActiveOverflow =
                    "[{\"key\":\"old_drop\",\"value\":\"将被删除的作废条目\",\"status\":\"superseded\"},"
                            + "{\"key\":\"a1\",\"value\":\""
                            + secretValue
                            + "\",\"status\":\"active\"},"
                            + "{\"key\":\"a2\",\"value\":\"第二条同样很长的有效事实必须完整保留绝对不能截断\",\"status\":\"active\"}"
                            + "]";
            Model m2 =
                    TextOnlyCompactionModel.wrapForTest(
                            fixedReplyModel(replyActiveOverflow, null, "stop"), 60, tracer);
            String out2 = runOnce(m2, List.of(factPrompt("Human: test")));

            assertFalse(
                    out2.contains("old_drop"), "Superseded entry must be dropped before alerting");
            assertTrue(out2.contains(secretValue), "Active fact 1 must NOT be truncated");
            assertTrue(
                    out2.contains("第二条同样很长的有效事实必须完整保留绝对不能截断"),
                    "Active fact 2 must NOT be truncated");
            assertEquals(1, exported.size(), "Must emit exactly one OTel overflow alert span");

            SpanData span = exported.get(0);
            assertEquals("compaction.summary.overflow", span.getName());
            assertEquals(
                    Boolean.TRUE,
                    span.getAttributes()
                            .get(
                                    AttributeKey.booleanKey(
                                            "agentscope.structure.compaction_summary_overflow")));
            assertEquals(
                    Long.valueOf(out2.length()),
                    span.getAttributes()
                            .get(
                                    AttributeKey.longKey(
                                            "agentscope.structure.compaction_summary_chars")));
            assertEquals(
                    Long.valueOf(60L),
                    span.getAttributes()
                            .get(
                                    AttributeKey.longKey(
                                            "agentscope.structure.compaction_summary_limit_chars")));
            assertEquals(
                    Long.valueOf(2L),
                    span.getAttributes()
                            .get(
                                    AttributeKey.longKey(
                                            "agentscope.structure.compaction_summary_active_facts")));
            assertEquals(
                    Long.valueOf(1L),
                    span.getAttributes()
                            .get(
                                    AttributeKey.longKey(
                                            "agentscope.structure.compaction_summary_dropped_superseded")));
            span.getAttributes()
                    .forEach(
                            (k, v) -> {
                                String vs = String.valueOf(v);
                                assertFalse(
                                        vs.contains("SECRET-FACT-VALUE"),
                                        "OTel alert must NEVER contain raw fact text");
                            });
        } finally {
            provider.close();
        }
    }

    @Test
    void doesNotTruncatePriorSummaryOver3200CharsOnRead() {
        StringBuilder bigPrior = new StringBuilder();
        for (int i = 1; i <= 60; i++) {
            bigPrior.append("- 事实编号")
                    .append(i)
                    .append("：")
                    .append("说明内容".repeat(15))
                    .append(" 〔key: \"fact_")
                    .append(i)
                    .append("\"〕\n");
        }
        assertTrue(bigPrior.length() > 4000, "Prior summary must exceed old 3200-char hard cap");

        Model wrapped = TextOnlyCompactionModel.wrap(fixedReplyModel("[]", null, "stop"), 20000);
        String out =
                runOnce(
                        wrapped,
                        List.of(factPrompt("Human: <summary>\n" + bigPrior + "\n</summary>")));
        assertTrue(out.contains("fact_1"));
        assertTrue(out.contains("fact_60"), "Tail facts beyond 3200 chars must not be truncated");
    }

    @Test
    void legacyPlainTextSummaryMigratesWithTemporaryKeys() {
        String legacyPlain = "- 项目代号：ORION-9981\n- 预算：42 万元";
        AtomicReference<String> seenPrompt = new AtomicReference<>();
        String updateReply =
                "[{\"key\":\"legacy-2\",\"value\":\"预算：50 万元\",\"status\":\"active\"}]";
        Model wrapped =
                TextOnlyCompactionModel.wrap(fixedReplyModel(updateReply, seenPrompt, "stop"));

        String out =
                runOnce(
                        wrapped,
                        List.of(
                                factPrompt(
                                        "Human: <summary>\n"
                                                + legacyPlain
                                                + "\n</summary>\n\nHuman: 预算改为50万")));

        assertTrue(seenPrompt.get().contains("〔key: \"legacy-1\"〕"));
        assertTrue(seenPrompt.get().contains("〔key: \"legacy-2\"〕"));
        assertTrue(out.contains("ORION-9981"));
        assertTrue(out.contains("预算：50 万元"));
        assertFalse(out.contains("42 万元"));
    }

    @Test
    void emergencyDefaultPromptIsUntouchedAndOutputLimitPassesThrough() {
        String defaultPrompt =
                CompactionConfig.DEFAULT_SUMMARY_PROMPT.replace("{messages}", "Human: hi");
        AtomicReference<String> seenPrompt = new AtomicReference<>();
        Model wrapped =
                TextOnlyCompactionModel.wrap(
                        fixedReplyModel("## SUMMARY\nplain emergency summary", seenPrompt, "stop"));

        String out =
                runOnce(
                        wrapped,
                        List.of(
                                Msg.builder()
                                        .role(MsgRole.USER)
                                        .content(TextBlock.builder().text(defaultPrompt).build())
                                        .build()));
        assertEquals(
                defaultPrompt, seenPrompt.get(), "Emergency default prompt must not be altered");
        assertEquals("## SUMMARY\nplain emergency summary", out);

        Model truncated =
                TextOnlyCompactionModel.wrap(
                        fixedReplyModel("[{\"key\":\"a\",\"value\":\"partial", null, "length"));
        List<ChatResponse> resps =
                truncated.stream(List.of(factPrompt("Human: hi")), null, null)
                        .collectList()
                        .block();
        assertNotNull(resps);
        assertEquals(1, resps.size());
        assertEquals("length", resps.get(0).getFinishReason());
    }
}
