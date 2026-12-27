package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.builder.control.ControlPlaneClient.ColdMemoryHit;
import io.agentscope.builder.control.ControlPlaneClient.UserMemorySearchResult;
import java.util.List;
import org.junit.jupiter.api.Test;

class UserMemorySearchToolTest {

    @Test
    void returnsFormattedColdMemoryAndCapsOutputLength() {
        String bigContent = "基因测序质控平台设计方案核心要点。".repeat(200);
        UserMemorySearchTool tool =
                new UserMemorySearchTool(
                        (q, limit) ->
                                new UserMemorySearchResult(
                                        "sess-1",
                                        "admin",
                                        "bot-1",
                                        true,
                                        q,
                                        3,
                                        true,
                                        List.of(
                                                new ColdMemoryHit(
                                                        "project_fact", "1", "项目背景", bigContent, 4),
                                                new ColdMemoryHit(
                                                        "shared_kb",
                                                        "2",
                                                        "SOP / guide.md",
                                                        "发布前必须做独立复验",
                                                        2))));

        String out = tool.searchUserMemory("基因测序", 6);
        assertTrue(out.contains("项目背景"));
        assertTrue(out.length() <= 3000, "tool result must be bounded, got " + out.length());
    }

    @Test
    void handlesDisabledOrEmptyGracefully() {
        UserMemorySearchTool disabledTool =
                new UserMemorySearchTool((q, limit) -> UserMemorySearchResult.empty());
        assertTrue(disabledTool.searchUserMemory("test", 5).contains("未开启"));
    }
}
