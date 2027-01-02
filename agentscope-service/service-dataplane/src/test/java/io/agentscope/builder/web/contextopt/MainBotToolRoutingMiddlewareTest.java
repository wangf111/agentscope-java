package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.core.model.ToolSchema;
import java.util.List;
import java.util.Set;
import org.junit.jupiter.api.Test;

class MainBotToolRoutingMiddlewareTest {

    private static ToolSchema schema(String name) {
        return ToolSchema.builder().name(name).description(name).build();
    }

    @Test
    void detectsCategoriesFromChinesePrompts() {
        assertTrue(MainBotToolRoutingMiddleware.detectCategories("帮我删除那个测试 Bot").contains("bot"));
        assertTrue(
                MainBotToolRoutingMiddleware.detectCategories("设置连接器白名单只用知识库")
                        .contains("connector"));
        assertTrue(MainBotToolRoutingMiddleware.detectCategories("修改企业钉钉通道配置").contains("channel"));
        assertTrue(
                MainBotToolRoutingMiddleware.detectCategories("帮我切换模型为 deepseek")
                        .contains("model"));
        assertTrue(
                MainBotToolRoutingMiddleware.detectCategories("建一个每天早上9点的定时任务")
                        .contains("schedule"));
    }

    @Test
    void filtersManagementToolsPerTurnWhilePreservingNonManagementTools() {
        List<ToolSchema> all =
                List.of(
                        schema("mcp_kb_search"),
                        schema("create_bot"),
                        schema("delete_bot"),
                        schema("create_sidebar_folder"),
                        schema("update_enterprise_channel"),
                        schema("request_credential"));

        // Normal chat: only non-management + core fallback
        List<ToolSchema> normal = MainBotToolRoutingMiddleware.filterTools(all, Set.of());
        List<String> normalNames = normal.stream().map(ToolSchema::getName).toList();
        assertTrue(normalNames.contains("mcp_kb_search"));
        assertTrue(normalNames.contains("create_bot"));
        assertTrue(normalNames.contains("request_credential"));
        assertFalse(normalNames.contains("delete_bot"));
        assertFalse(normalNames.contains("update_enterprise_channel"));

        // Channel scene: includes channel + credential + non-management + core, excludes unrelated
        // bot tools
        List<ToolSchema> chan = MainBotToolRoutingMiddleware.filterTools(all, Set.of("channel"));
        List<String> chanNames = chan.stream().map(ToolSchema::getName).toList();
        assertTrue(chanNames.contains("mcp_kb_search"));
        assertTrue(chanNames.contains("update_enterprise_channel"));
        assertTrue(chanNames.contains("request_credential"));
        assertFalse(chanNames.contains("create_sidebar_folder"));
        assertEquals(4, chanNames.size());
    }

    @Test
    void clientRejectsSuspectedPlaintextSecrets() {
        assertTrue(MainBotToolClient.containsSuspectedSecret("pm_pat_abc123456"));
        assertTrue(MainBotToolClient.containsSuspectedSecret("sk-1234567890abcdef"));
        assertFalse(MainBotToolClient.containsSuspectedSecret("测试连接器名称"));
    }

    @Test
    void botCreationIntentExposesConnectorAndReferenceTools() {
        Set<String> cats = MainBotToolRoutingMiddleware.detectCategories("帮我建个周报助手，挂上知识库连接器");
        assertTrue(cats.contains("bot"));
        assertTrue(cats.contains("connector"));
        assertTrue(MainBotToolRoutingMiddleware.isBotCreationIntent("帮我建个周报助手"));
        assertFalse(MainBotToolRoutingMiddleware.isBotCreationIntent("帮我删除那个测试 Bot"));
        assertTrue(MainBotToolRoutingMiddleware.detectCategories("把这个链接作为参考资料").contains("bot"));

        List<ToolSchema> all =
                List.of(
                        schema("create_bot"),
                        schema("update_bot_rules"),
                        schema("add_bot_reference_link"),
                        schema("list_global_connectors"),
                        schema("set_bot_connector_allowlist"),
                        schema("update_enterprise_channel"));
        List<String> names =
                MainBotToolRoutingMiddleware.filterTools(
                                all, MainBotToolRoutingMiddleware.detectCategories("帮我建个周报助手"))
                        .stream()
                        .map(ToolSchema::getName)
                        .toList();
        assertTrue(names.contains("create_bot"));
        assertTrue(names.contains("update_bot_rules"));
        assertTrue(names.contains("add_bot_reference_link"));
        assertTrue(names.contains("list_global_connectors"));
        assertTrue(names.contains("set_bot_connector_allowlist"));
        assertFalse(names.contains("update_enterprise_channel"));
        assertEquals(
                "bot",
                MainBotToolMetadata.lookup("add_bot_reference_link").orElseThrow().category());
    }
}
