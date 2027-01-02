package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.Map;
import org.junit.jupiter.api.Test;

class MainBotReferenceToolsTest {

    @Test
    void forwardsReferenceLinkToExecutionChannel() {
        String[] captured = new String[2];
        MainBotToolClient client =
                new MainBotToolClient(null, "", null) {
                    @Override
                    public String execute(
                            String sessionId, String toolName, Map<String, Object> args) {
                        captured[0] = sessionId;
                        captured[1] =
                                toolName
                                        + "|"
                                        + args.get("bot")
                                        + "|"
                                        + args.get("url")
                                        + "|"
                                        + args.get("title");
                        return "ok";
                    }
                };
        MainBotReferenceTools tools = new MainBotReferenceTools(client, "sess-9");
        assertEquals("ok", tools.addBotReferenceLink("ag-1", "https://example.com/a", "资料"));
        assertEquals("sess-9", captured[0]);
        assertEquals("add_bot_reference_link|ag-1|https://example.com/a|资料", captured[1]);
        assertTrue(MainBotToolMetadata.lookup("add_bot_reference_link").isPresent());
    }
}
