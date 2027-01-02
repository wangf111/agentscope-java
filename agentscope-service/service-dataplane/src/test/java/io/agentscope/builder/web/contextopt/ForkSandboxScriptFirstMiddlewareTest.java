package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.message.ToolResultBlock;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.middleware.ReasoningInput;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.state.AgentState;
import io.agentscope.core.tool.ToolResultMessageBuilder;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Flux;

class ForkSandboxScriptFirstMiddlewareTest {

    @Test
    void reasoningDoesNotInjectPreCompactionReminderIntoHistory() {
        ForkSandboxScriptFirstMiddleware middleware = new ForkSandboxScriptFirstMiddleware();
        AtomicReference<ReasoningInput> seen = new AtomicReference<>();
        middleware
                .onReasoning(
                        mock(Agent.class),
                        RuntimeContext.builder().sessionId("s1").build(),
                        new ReasoningInput(List.of(), List.of(), GenerateOptions.builder().build()),
                        input -> {
                            seen.set(input);
                            return Flux.empty();
                        })
                .collectList()
                .block();
        assertTrue(seen.get().messages().isEmpty());
        assertTrue(ForkSandboxScriptFirstMiddleware.REMINDER.contains("仅限本 Bot 自己职责内的工作"));
    }

    @Test
    void pagedConversationResultKeepsOnlyPreviewForTheModel() {
        ForkSandboxScriptFirstMiddleware middleware = new ForkSandboxScriptFirstMiddleware();
        AgentState state = AgentState.builder().build();
        Agent agent = mock(Agent.class);
        when(agent.getName()).thenReturn("agent");
        when(agent.getAgentState()).thenReturn(state);
        RuntimeContext ctx = RuntimeContext.builder().sessionId("s1").agentState(state).build();
        ToolUseBlock call =
                ToolUseBlock.builder()
                        .id("a")
                        .name("pm__list")
                        .input(Map.of("page", 1, "page_size", 10))
                        .build();
        String full = "{\"total\":816,\"page_size\":10,\"records\":[" + "x".repeat(2000) + "]}";

        middleware
                .onActing(
                        agent,
                        ctx,
                        new ActingInput(List.of(call)),
                        ignored -> {
                            ToolResultBlock result =
                                    ToolResultBlock.text(full)
                                            .withIdAndName(call.getId(), call.getName());
                            state.contextMutable()
                                    .add(
                                            ToolResultMessageBuilder.buildToolResultMsg(
                                                    result, call, "agent"));
                            return Flux.empty();
                        })
                .collectList()
                .block();

        ToolResultBlock stored =
                state.getContext()
                        .get(state.getContext().size() - 1)
                        .getFirstContentBlock(ToolResultBlock.class);
        String text = stored.getOutput().get(0).toString();
        assertTrue(text.contains("preview truncated"));
        assertTrue(text.contains("不要在对话里继续翻页"));
        assertFalse(text.contains("/workspace"));
        assertTrue(text.contains("当前会话工作区"));
        assertTrue(text.contains("相对路径"));
        assertFalse(text.contains("x".repeat(2000)));
    }

    @Test
    void workspaceExecuteIsNotTreatedAsPagedConnectorCall() {
        assertFalse(
                ForkSandboxScriptFirstMiddleware.isPagedConversationCall(
                        ToolUseBlock.builder()
                                .id("e")
                                .name("execute")
                                .input(Map.of("command", "python export.py"))
                                .build()));
        assertTrue(
                ForkSandboxScriptFirstMiddleware.isPagedConversationCall(
                        ToolUseBlock.builder()
                                .id("p")
                                .name("pm__list")
                                .input(Map.of("page", 1))
                                .build()));
    }
}
