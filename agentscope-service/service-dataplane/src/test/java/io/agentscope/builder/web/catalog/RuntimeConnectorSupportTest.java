/*
 * Copyright 2024-2026 the original author or authors.
 * Licensed under the Apache License, Version 2.0.
 */
package io.agentscope.builder.web.catalog;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.McpServerSpec;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.harness.agent.tools.ToolsConfig;
import java.util.List;
import org.junit.jupiter.api.Test;

class RuntimeConnectorSupportTest {

    private static ManagedSessionDto sampleSession() {
        return new ManagedSessionDto(
                "sess_test_1",
                "user-a",
                "bot-a",
                "user-a",
                null,
                null,
                null,
                null,
                null,
                null,
                null,
                null,
                null,
                null,
                0L,
                0L,
                null);
    }

    @Test
    void appendBuiltinBotCommMcpNoopWhenUrlBlank() {
        List<McpServerSpec> out =
                RuntimeConnectorSupport.appendBuiltinBotCommMcp(
                        List.of(), sampleSession(), "bot-a", "", "secret");
        assertTrue(out.isEmpty());
    }

    @Test
    void appendBuiltinBotCommMcpAddsSignedOptionalServer() {
        List<McpServerSpec> out =
                RuntimeConnectorSupport.appendBuiltinBotCommMcp(
                        List.of(),
                        sampleSession(),
                        "bot-a",
                        "http://localhost:55775/mcp/bot-comm",
                        "unit-test-hmac-secret");
        assertEquals(1, out.size());
        McpServerSpec spec = out.get(0);
        assertEquals(RuntimeConnectorSupport.BOT_COMM_MCP_NAME, spec.name());
        assertEquals("http", spec.transport());
        assertEquals(Boolean.FALSE, spec.required());
        assertNotNull(spec.headers());
        String token = spec.headers().get("X-Bot-Comm-Token");
        assertNotNull(token);
        assertTrue(token.contains("."));
        assertFalse(spec.headers().containsKey("Authorization"));

        ToolsConfig merged =
                RuntimeConnectorSupport.mergeRuntimeConnectors(List.of(), List.of(), out);
        assertNotNull(merged.getMcpServers());
        assertTrue(merged.getMcpServers().containsKey("bot-comm"));
    }
}
