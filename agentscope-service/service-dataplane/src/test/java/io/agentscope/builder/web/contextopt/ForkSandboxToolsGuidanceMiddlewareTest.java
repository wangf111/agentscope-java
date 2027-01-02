package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import org.junit.jupiter.api.Test;

class ForkSandboxToolsGuidanceMiddlewareTest {

    @Test
    void guidanceMakesBatchWorkWriteAndRunScriptsByDefault() {
        String guidance = ForkSandboxToolsGuidanceMiddleware.GUIDANCE;
        assertTrue(guidance.contains(ForkSandboxToolsGuidanceMiddleware.MARKER));
        assertTrue(guidance.contains("批量任务默认写脚本执行"));
        assertTrue(guidance.contains("agentscope_tools.list_tools()"));
        assertTrue(guidance.contains("agentscope_tools.call_tool(name, arguments)"));
        assertFalse(guidance.contains("/workspace"));
        assertTrue(guidance.contains("当前会话工作区"));
        assertTrue(guidance.contains("相对路径"));
        assertFalse(guidance.contains("fetch_all"));
        assertFalse(guidance.contains("data_project_ls"));
    }

    @Test
    void appendsGuidanceOnce() {
        ForkSandboxToolsGuidanceMiddleware middleware = new ForkSandboxToolsGuidanceMiddleware();
        String first = middleware.onSystemPrompt(null, null, "base").block();
        String second = middleware.onSystemPrompt(null, null, first).block();
        assertTrue(first.contains("base"));
        assertTrue(first.contains(ForkSandboxToolsGuidanceMiddleware.MARKER));
        assertTrue(second.equals(first));
    }
}
