/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package io.agentscope.extensions.channel.dingtalk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import org.junit.jupiter.api.Test;

class DingTalkChannelTest {

    @Test
    void maskSecretHandlesNullEmptyShortAndNormalValues() {
        assertEquals("", DingTalkChannel.maskSecret(null));
        assertEquals("", DingTalkChannel.maskSecret(""));
        assertEquals("", DingTalkChannel.maskSecret("   "));
        assertEquals("****", DingTalkChannel.maskSecret("a"));
        assertEquals("****", DingTalkChannel.maskSecret("1234"));
        assertEquals("****", DingTalkChannel.maskSecret("12345678"));
        assertEquals("****", DingTalkChannel.maskSecret("  12345678  "));
        assertEquals("ding****abcd", DingTalkChannel.maskSecret("ding1234567890abcd"));
        assertEquals("1234****6789", DingTalkChannel.maskSecret("  123456789  "));
    }

    @Test
    void maskedStartupValuesNeverExposeFullSecrets() {
        String appKey = "dingAppKeySecret987654";
        String robotCode = "robotCodeSecret123456";
        String maskedAppKey = DingTalkChannel.maskSecret(appKey);
        String maskedRobotCode = DingTalkChannel.maskSecret(robotCode);

        String formatted =
                String.format(
                        "DingTalk channel '%s' started in %s mode: appKey=%s, robotCode=%s",
                        "ch-test", "STREAM", maskedAppKey, maskedRobotCode);

        assertFalse(formatted.contains(appKey));
        assertFalse(formatted.contains(robotCode));
        assertTrue(formatted.contains("appKey=ding****7654"));
        assertTrue(formatted.contains("robotCode=robo****3456"));
    }
}
