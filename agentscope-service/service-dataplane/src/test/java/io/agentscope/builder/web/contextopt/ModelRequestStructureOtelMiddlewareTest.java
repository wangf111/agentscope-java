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
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.ModelCallEndEvent;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.middleware.ModelCallInput;
import io.agentscope.core.middleware.ReasoningInput;
import io.agentscope.core.model.ChatUsage;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import io.agentscope.core.model.ToolSchema;
import io.opentelemetry.api.GlobalOpenTelemetry;
import io.opentelemetry.sdk.OpenTelemetrySdk;
import io.opentelemetry.sdk.trace.SdkTracerProvider;
import io.opentelemetry.sdk.trace.export.SimpleSpanProcessor;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import reactor.core.publisher.Flux;

class ModelRequestStructureOtelMiddlewareTest {

    @Test
    void capturesFinalStructureAndUsageToLocalJsonlWithoutRawText(@TempDir Path tmp)
            throws Exception {
        Path logFile = tmp.resolve("otel-structure.jsonl");
        OtelStructureLogExporter exporter = new OtelStructureLogExporter(true, logFile.toString());
        GlobalOpenTelemetry.resetForTest();
        try (SdkTracerProvider provider =
                SdkTracerProvider.builder()
                        .addSpanProcessor(SimpleSpanProcessor.create(exporter))
                        .build()) {
            OpenTelemetrySdk.builder().setTracerProvider(provider).buildAndRegisterGlobal();

            ModelRequestStructureOtelMiddleware mw =
                    new ModelRequestStructureOtelMiddleware("sess-1", "agent-1");
            assertEquals(-100, mw.order());

            // Pre-compaction sample (4 msgs)
            List<Msg> preMsgs =
                    List.of(
                            Msg.builder()
                                    .role(MsgRole.SYSTEM)
                                    .content(TextBlock.builder().text("SECRET_SYS_PROMPT").build())
                                    .build(),
                            Msg.builder()
                                    .role(MsgRole.USER)
                                    .content(TextBlock.builder().text("SECRET_USER_1").build())
                                    .build(),
                            Msg.builder()
                                    .role(MsgRole.ASSISTANT)
                                    .content(TextBlock.builder().text("SECRET_ASST_1").build())
                                    .build(),
                            Msg.builder()
                                    .role(MsgRole.USER)
                                    .content(TextBlock.builder().text("SECRET_USER_2").build())
                                    .build());
            mw.preObserver()
                    .onReasoning(
                            mock(Agent.class),
                            RuntimeContext.builder().sessionId("sess-1").build(),
                            new ReasoningInput(
                                    preMsgs, List.of(), GenerateOptions.builder().build()),
                            in -> Flux.empty())
                    .collectList()
                    .block();

            // Post-compaction final request (3 msgs, with todo_state + rules_tail reminders)
            List<Msg> finalMsgs =
                    List.of(
                            Msg.builder()
                                    .role(MsgRole.SYSTEM)
                                    .content(
                                            TextBlock.builder()
                                                    .text("SECRET_SYS_PROMPT ## 1对1 后台协作")
                                                    .build())
                                    .build(),
                            Msg.builder()
                                    .role(MsgRole.USER)
                                    .content(TextBlock.builder().text("SECRET_USER_2").build())
                                    .metadata(
                                            Map.of(
                                                    Msg.METADATA_SYNTHETIC,
                                                    true,
                                                    Msg.METADATA_REMINDER_KIND,
                                                    "todo_state"))
                                    .build(),
                            Msg.builder()
                                    .role(MsgRole.USER)
                                    .content(
                                            TextBlock.builder()
                                                    .text(
                                                            "<system-reminder>规则优先于历史</system-reminder>")
                                                    .build())
                                    .metadata(
                                            Map.of(
                                                    Msg.METADATA_SYNTHETIC,
                                                    true,
                                                    Msg.METADATA_REMINDER_KIND,
                                                    "rules_tail"))
                                    .build());
            Model fakeModel = mock(Model.class);
            when(fakeModel.getModelName()).thenReturn("deepseek-v4-flash");
            ToolSchema tool = ToolSchema.builder().name("delegate_to_bot").description("d").build();
            ChatUsage usage =
                    ChatUsage.builder()
                            .inputTokens(1200)
                            .outputTokens(80)
                            .cachedTokens(900)
                            .cacheCreationTokens(300)
                            .build();

            mw.onModelCall(
                            mock(Agent.class),
                            RuntimeContext.builder().sessionId("sess-1").build(),
                            new ModelCallInput(
                                    finalMsgs,
                                    List.of(tool),
                                    GenerateOptions.builder().build(),
                                    fakeModel),
                            in -> Flux.just(new ModelCallEndEvent("reply-1", usage)))
                    .collectList()
                    .block();

            String jsonl = Files.readString(logFile);
            assertTrue(jsonl.contains("deepseek-v4-flash"), jsonl);
            assertTrue(jsonl.contains("SYSTEM,USER,USER"), jsonl);
            assertTrue(jsonl.contains("todo_state@1,rules_tail@2"), jsonl);
            assertTrue(jsonl.contains("delegation_guidance"), jsonl);
            assertTrue(jsonl.contains("\"agentscope.structure.system_msg_count\":1"), jsonl);
            assertTrue(jsonl.contains("\"agentscope.structure.system_msg_chars\":"), jsonl);
            assertTrue(jsonl.contains("\"agentscope.structure.system_msg_sha256\":\""), jsonl);
            assertTrue(jsonl.contains("delegate_to_bot"), jsonl);
            assertTrue(jsonl.contains("\"agentscope.structure.compaction_triggered\":true"), jsonl);
            assertTrue(jsonl.contains("\"gen_ai.usage.input_tokens\":1200"), jsonl);
            assertTrue(jsonl.contains("\"gen_ai.usage.cache_read.input_tokens\":900"), jsonl);
            assertTrue(jsonl.contains("\"gen_ai.usage.cache_creation.input_tokens\":300"), jsonl);
            // Must NEVER leak raw text
            assertFalse(jsonl.contains("SECRET_SYS_PROMPT"));
            assertFalse(jsonl.contains("SECRET_USER_1"));
            assertFalse(jsonl.contains("SECRET_USER_2"));
        } finally {
            GlobalOpenTelemetry.resetForTest();
        }
    }

    @Test
    void recordsDelegationGuidanceSkipReasonsWithoutRawText(@TempDir Path tmp) throws Exception {
        Path logFile = tmp.resolve("otel-skip.jsonl");
        OtelStructureLogExporter exporter = new OtelStructureLogExporter(true, logFile.toString());
        GlobalOpenTelemetry.resetForTest();
        try (SdkTracerProvider provider =
                SdkTracerProvider.builder()
                        .addSpanProcessor(SimpleSpanProcessor.create(exporter))
                        .build()) {
            OpenTelemetrySdk.builder().setTracerProvider(provider).buildAndRegisterGlobal();
            Model fakeModel = mock(Model.class);
            when(fakeModel.getModelName()).thenReturn("deepseek-v4-flash");
            ModelRequestStructureOtelMiddleware otel =
                    new ModelRequestStructureOtelMiddleware("sess-skip", "agent-skip");

            RuntimeContext emptyCtx = RuntimeContext.builder().sessionId("sess-skip").build();
            String emptyPrompt =
                    new BotDelegationGuidanceMiddleware(() -> "{\"nested\":false,\"bots\":[]}")
                            .onSystemPrompt(null, emptyCtx, "PERSONA_SECRET")
                            .block();
            assertEquals("PERSONA_SECRET", emptyPrompt);
            callOtel(otel, fakeModel, emptyCtx, emptyPrompt);

            RuntimeContext failCtx = RuntimeContext.builder().sessionId("sess-skip").build();
            String failPrompt =
                    new BotDelegationGuidanceMiddleware(() -> null)
                            .onSystemPrompt(null, failCtx, "PERSONA_SECRET")
                            .block();
            assertEquals("PERSONA_SECRET", failPrompt);
            callOtel(otel, fakeModel, failCtx, failPrompt);

            RuntimeContext collabCtx = RuntimeContext.builder().sessionId("sess-skip").build();
            String collabPrompt =
                    new BotDelegationGuidanceMiddleware(
                                    () ->
                                            "{\"nested\":false,\"bots\":[{\"botId\":\"b1\",\"name\":\"Dev\"}]}")
                            .onSystemPrompt(null, collabCtx, "PERSONA_SECRET")
                            .block();
            assertTrue(collabPrompt.contains("1对1 后台协作"));
            callOtel(otel, fakeModel, collabCtx, collabPrompt);

            String jsonl = Files.readString(logFile);
            assertTrue(
                    jsonl.contains(
                            "\"agentscope.structure.delegation_guidance_skipped\":\"no_collaborators\""),
                    jsonl);
            assertTrue(
                    jsonl.contains(
                            "\"agentscope.structure.delegation_guidance_skipped\":\"query_failed\""),
                    jsonl);
            assertTrue(jsonl.contains("delegation_guidance"), jsonl);
            assertFalse(jsonl.contains("PERSONA_SECRET"));
        } finally {
            GlobalOpenTelemetry.resetForTest();
        }
    }

    private static void callOtel(
            ModelRequestStructureOtelMiddleware otel,
            Model fakeModel,
            RuntimeContext ctx,
            String systemPrompt) {
        Msg system =
                Msg.builder()
                        .role(MsgRole.SYSTEM)
                        .content(TextBlock.builder().text(systemPrompt).build())
                        .build();
        otel.onModelCall(
                        mock(Agent.class),
                        ctx,
                        new ModelCallInput(
                                List.of(system),
                                List.of(),
                                GenerateOptions.builder().build(),
                                fakeModel),
                        in -> Flux.just(new ModelCallEndEvent("reply-skip", null)))
                .collectList()
                .block();
    }
}
