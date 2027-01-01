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

import java.util.Map;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RestController;

@RestController
public class DingTalkUserGroupInboundApi {

    private final DingTalkUserGroupInboundHandler handler;

    public DingTalkUserGroupInboundApi(DingTalkUserGroupInboundHandler handler) {
        this.handler = handler;
    }

    @PostMapping("/api/internal/channels/dingtalk/user-group")
    public Map<String, String> receive(@RequestBody UserGroupRequest body) {
        String result =
                handler.handle(
                        new DingTalkUserGroupIntake.Request(
                                body.channelId(),
                                body.conversationId(),
                                body.messageId(),
                                body.senderNick(),
                                body.senderOpenDingTalkId(),
                                body.senderStaffId(),
                                body.text(),
                                body.botDisplayName(),
                                body.botOpenDingTalkId(),
                                body.mentionUserId()));
        return Map.of("result", result);
    }

    public record UserGroupRequest(
            String channelId,
            String conversationId,
            String messageId,
            String senderNick,
            String senderOpenDingTalkId,
            String senderStaffId,
            String text,
            String botDisplayName,
            String botOpenDingTalkId,
            String mentionUserId) {}
}
