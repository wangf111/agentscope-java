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
package io.agentscope.builder.web.managed.dingtalk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.time.Clock;
import java.time.Instant;
import java.time.ZoneOffset;
import org.junit.jupiter.api.Test;

class DingTalkReplyContextStoreTest {

    @Test
    void validatesProductionWebhookUrlAndRejectsNonDingTalkHosts() {
        assertTrue(
                DingTalkReplyContextStore.isAllowedWebhookUrl(
                        "https://oapi.dingtalk.com/robot/sendBySession?session=fake-abc", false));
        assertFalse(
                DingTalkReplyContextStore.isAllowedWebhookUrl(
                        "http://oapi.dingtalk.com/robot/sendBySession?session=fake-abc", false));
        assertFalse(
                DingTalkReplyContextStore.isAllowedWebhookUrl(
                        "https://evil.example.com/robot/sendBySession?session=fake-abc", false));
        assertFalse(
                DingTalkReplyContextStore.isAllowedWebhookUrl(
                        "https://oapi.dingtalk.com/robot/send?access_token=fake-abc", false));
        assertFalse(
                DingTalkReplyContextStore.isAllowedWebhookUrl(
                        "http://127.0.0.1:9999/robot/sendBySession?session=fake-abc", false));
        assertTrue(
                DingTalkReplyContextStore.isAllowedWebhookUrl(
                        "http://127.0.0.1:9999/robot/sendBySession?session=fake-abc", true));
    }

    @Test
    void handlesExpiryConversationMismatchAndBoundedEviction() {
        Clock fixed = Clock.fixed(Instant.ofEpochMilli(100_000L), ZoneOffset.UTC);
        DingTalkReplyContextStore store = new DingTalkReplyContextStore(fixed, 2, true);
        store.put(
                "dt-1",
                "m1",
                "http://127.0.0.1:9999/robot/sendBySession?session=s1",
                90_000L,
                "fake-staff-1",
                "cid-1");
        assertEquals(
                DingTalkReplyContextStore.Status.EXPIRED,
                store.take("dt-1", "m1", "cid-1").status());

        store.put(
                "dt-1",
                "m2",
                "http://127.0.0.1:9999/robot/sendBySession?session=s2",
                200_000L,
                "fake-staff-2",
                "cid-2");
        assertEquals(
                DingTalkReplyContextStore.Status.CONVERSATION_MISMATCH,
                store.take("dt-1", "m2", "cid-other").status());

        store.put(
                "dt-1",
                "m3",
                "http://127.0.0.1:9999/robot/sendBySession?session=s3",
                150_000L,
                "fake-staff-3",
                "cid-3");
        store.put(
                "dt-1",
                "m4",
                "http://127.0.0.1:9999/robot/sendBySession?session=s4",
                160_000L,
                "fake-staff-4",
                "cid-4");
        store.put(
                "dt-1",
                "m5",
                "http://127.0.0.1:9999/robot/sendBySession?session=s5",
                170_000L,
                "fake-staff-5",
                "cid-5");
        assertEquals(2, store.size());
        assertEquals(
                DingTalkReplyContextStore.Status.MISSING,
                store.take("dt-1", "m3", "cid-3").status());
        assertEquals(
                DingTalkReplyContextStore.Status.VALID, store.take("dt-1", "m5", "cid-5").status());
    }
}
