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

import java.net.URI;
import java.time.Clock;
import java.util.Comparator;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Bounded, expiring in-memory store for short-lived DingTalk inbound reply context ({@code
 * sessionWebhook}, {@code sessionWebhookExpiredTime}, {@code senderStaffId}).
 *
 * <p>Kept strictly inside the scheduler process and never placed into {@code Msg.metadata} so
 * credentialed webhook URLs cannot leak into control-plane payloads, prompts, or logs.
 */
public final class DingTalkReplyContextStore {

    private static final Logger log = LoggerFactory.getLogger(DingTalkReplyContextStore.class);
    static final long DEFAULT_TTL_MS = 90L * 60L * 1000L;
    static final int DEFAULT_MAX_ENTRIES = 4096;

    public record ReplyContext(
            String sessionWebhook, long expiredAtMs, String senderStaffId, String conversationId) {}

    public enum Status {
        VALID,
        MISSING,
        EXPIRED,
        CONVERSATION_MISMATCH
    }

    public record TakeResult(Status status, ReplyContext context) {
        static TakeResult valid(ReplyContext context) {
            return new TakeResult(Status.VALID, context);
        }

        static TakeResult of(Status status) {
            return new TakeResult(status, null);
        }
    }

    private final ConcurrentHashMap<String, ReplyContext> entries = new ConcurrentHashMap<>();
    private final Clock clock;
    private final int maxEntries;
    private final boolean allowLoopback;

    public DingTalkReplyContextStore(boolean allowLoopback) {
        this(Clock.systemUTC(), DEFAULT_MAX_ENTRIES, allowLoopback);
    }

    DingTalkReplyContextStore(Clock clock, int maxEntries, boolean allowLoopback) {
        this.clock = clock == null ? Clock.systemUTC() : clock;
        this.maxEntries = Math.max(1, maxEntries);
        this.allowLoopback = allowLoopback;
    }

    public void put(
            String channelId,
            String messageId,
            String sessionWebhook,
            long expiredAtMs,
            String senderStaffId,
            String conversationId) {
        String key = keyOf(channelId, messageId);
        if (key.isEmpty() || sessionWebhook == null || sessionWebhook.isBlank()) {
            return;
        }
        String trimmedWebhook = sessionWebhook.trim();
        if (!isAllowedWebhookUrl(trimmedWebhook, allowLoopback)) {
            log.warn("DingTalk reply context skipped: reason=invalid_webhook_url");
            return;
        }
        long now = clock.millis();
        long effectiveExpiry = expiredAtMs > 0L ? expiredAtMs : now + DEFAULT_TTL_MS;
        pruneIfNeeded(now);
        entries.put(
                key,
                new ReplyContext(
                        trimmedWebhook,
                        effectiveExpiry,
                        senderStaffId == null ? "" : senderStaffId.trim(),
                        conversationId == null ? "" : conversationId.trim()));
    }

    public TakeResult take(String channelId, String messageId, String expectedConversationId) {
        String key = keyOf(channelId, messageId);
        if (key.isEmpty()) {
            return TakeResult.of(Status.MISSING);
        }
        ReplyContext ctx = entries.remove(key);
        if (ctx == null) {
            return TakeResult.of(Status.MISSING);
        }
        String expected = expectedConversationId == null ? "" : expectedConversationId.trim();
        if (!expected.isEmpty()
                && !ctx.conversationId().isEmpty()
                && !expected.equals(ctx.conversationId())) {
            return TakeResult.of(Status.CONVERSATION_MISMATCH);
        }
        if (ctx.expiredAtMs() <= clock.millis()) {
            return TakeResult.of(Status.EXPIRED);
        }
        return TakeResult.valid(ctx);
    }

    public void remove(String channelId, String messageId) {
        String key = keyOf(channelId, messageId);
        if (!key.isEmpty()) {
            entries.remove(key);
        }
    }

    public int size() {
        return entries.size();
    }

    public void pruneExpired() {
        long now = clock.millis();
        entries.entrySet().removeIf(e -> e.getValue().expiredAtMs() <= now);
    }

    private void pruneIfNeeded(long now) {
        if (entries.size() < maxEntries) {
            return;
        }
        entries.entrySet().removeIf(e -> e.getValue().expiredAtMs() <= now);
        while (entries.size() >= maxEntries) {
            Map.Entry<String, ReplyContext> oldest =
                    entries.entrySet().stream()
                            .min(Comparator.comparingLong(e -> e.getValue().expiredAtMs()))
                            .orElse(null);
            if (oldest == null) {
                break;
            }
            entries.remove(oldest.getKey(), oldest.getValue());
        }
    }

    private static String keyOf(String channelId, String messageId) {
        if (channelId == null || channelId.isBlank() || messageId == null || messageId.isBlank()) {
            return "";
        }
        return channelId.trim() + "|" + messageId.trim();
    }

    public static boolean isLoopbackApiBase(String apiBase) {
        if (apiBase == null || apiBase.isBlank()) {
            return false;
        }
        try {
            URI uri = URI.create(apiBase.trim());
            String scheme = uri.getScheme();
            String host = uri.getHost();
            return "http".equalsIgnoreCase(scheme)
                    && ("127.0.0.1".equals(host) || "localhost".equalsIgnoreCase(host));
        } catch (IllegalArgumentException ex) {
            return false;
        }
    }

    public static boolean isAllowedWebhookUrl(String rawUrl, boolean allowLoopback) {
        if (rawUrl == null || rawUrl.isBlank()) {
            return false;
        }
        try {
            URI uri = URI.create(rawUrl.trim());
            if (uri.getRawUserInfo() != null) {
                return false;
            }
            String scheme = uri.getScheme();
            String host = uri.getHost();
            String path = uri.getPath();
            int port = uri.getPort();
            if (scheme == null || host == null || path == null) {
                return false;
            }
            if (!"/robot/sendBySession".equals(path)) {
                return false;
            }
            if ("https".equalsIgnoreCase(scheme)
                    && "oapi.dingtalk.com".equalsIgnoreCase(host)
                    && (port == -1 || port == 443)
                    && uri.getRawQuery() != null
                    && !uri.getRawQuery().isBlank()) {
                return true;
            }
            return allowLoopback
                    && "http".equalsIgnoreCase(scheme)
                    && ("127.0.0.1".equals(host) || "localhost".equalsIgnoreCase(host));
        } catch (IllegalArgumentException ex) {
            return false;
        }
    }
}
