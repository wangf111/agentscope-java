package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import org.junit.jupiter.api.Test;

class MainBotToolResultTextTest {
    @Test
    void connectorTestJsonBecomesNaturalLanguage() {
        String raw =
                "{\"tested\":true,\"ok\":true,\"testStatus\":\"passed\",\"testMessage\":\"连通正常 · 2"
                        + " 个工具\",\"toolCount\":2}";
        String text = MainBotToolResultText.toNaturalLanguage(raw);
        assertFalse(text.contains("{"));
        assertFalse(text.contains("tested"));
        assertTrue(text.contains("连通性测试通过"));
    }

    @Test
    void pendingCredentialKeepsFormId() {
        String text =
                MainBotToolResultText.toNaturalLanguage(
                        "{\"ok\":true,\"status\":\"pending\",\"form_id\":\"cref_abc123\"}");
        assertFalse(text.contains("{"));
        assertTrue(text.contains("cref_abc123"));
        assertTrue(text.contains("安全凭证卡片"));
    }

    @Test
    void plainTextPassesThrough() {
        assertTrue(MainBotToolResultText.toNaturalLanguage("已创建定时任务。").contains("已创建定时任务"));
    }
}
