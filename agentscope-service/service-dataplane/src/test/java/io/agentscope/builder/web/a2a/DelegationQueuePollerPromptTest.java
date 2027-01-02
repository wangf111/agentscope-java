package io.agentscope.builder.web.a2a;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

class DelegationQueuePollerPromptTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void childTaskPromptKeepsRelativePathsAndMentionsAutomaticHandoff() {
        String plain = DelegationQueuePoller.buildStepPrompt("整理数据", java.util.List.of());
        assertTrue(plain.contains("用相对路径写在当前会话工作区"), plain);
        assertTrue(plain.contains("自动把这些文件交接给派活方"), plain);
        assertFalse(plain.contains("/workspace"), plain);

        String withPrior =
                DelegationQueuePoller.buildStepPrompt("继续处理", java.util.List.of("reports/a.csv"));
        assertTrue(withPrior.contains("reports/a.csv"), withPrior);
        assertTrue(withPrior.contains("read_file"), withPrior);
        assertTrue(withPrior.contains("list_files"), withPrior);
        assertFalse(withPrior.contains("/workspace"), withPrior);
    }

    @Test
    void wakeMessageTellsParentToReadHandedOffFilesByRelativePath() throws Exception {
        String wake =
                DelegationQueuePoller.buildWakeMessage(
                        MAPPER.readTree(
                                """
                                {"id":"dlg-1","chainId":"dlg-1","roundNo":1,"maxRounds":6,
                                 "steps":[{"targetBotName":"Helper","status":"completed",
                                   "outputSummary":"done\\n[已交付文件] reports/a.csv"}]}
                                """));
        assertTrue(wake.contains("[已交付文件] reports/a.csv"), wake);
        assertTrue(wake.contains("read_file"), wake);
        assertTrue(wake.contains("list_files"), wake);
        assertTrue(wake.contains("相对路径"), wake);
        assertFalse(wake.contains("/workspace"), wake);
    }
}
