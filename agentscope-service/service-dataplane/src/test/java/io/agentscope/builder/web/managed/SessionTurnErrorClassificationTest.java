package io.agentscope.builder.web.managed;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.net.ConnectException;
import java.net.http.HttpTimeoutException;
import org.junit.jupiter.api.Test;

class SessionTurnErrorClassificationTest {

    @Test
    void classifiesAuthRateLimitTimeoutNetworkAndOther() {
        var auth =
                SessionTurnRunner.classifyTurnError(new RuntimeException("HTTP 401 InvalidApiKey"));
        assertEquals("auth", auth.category());
        assertTrue(auth.userMessage().contains("401"));
        assertTrue(auth.retryable());

        var rate =
                SessionTurnRunner.classifyTurnError(new RuntimeException("429 Too Many Requests"));
        assertEquals("rate_limit", rate.category());
        assertTrue(rate.userMessage().contains("429"));

        var timeout =
                SessionTurnRunner.classifyTurnError(new HttpTimeoutException("request timed out"));
        assertEquals("timeout", timeout.category());
        assertTrue(timeout.userMessage().contains("超时"));

        var net =
                SessionTurnRunner.classifyTurnError(
                        new RuntimeException(
                                "call failed", new ConnectException("Connection refused")));
        assertEquals("network", net.category());
        assertTrue(net.userMessage().contains("网络"));

        var other =
                SessionTurnRunner.classifyTurnError(new IllegalStateException("unexpected boom"));
        assertEquals("other", other.category());
        assertTrue(other.retryable());
    }

    @Test
    void sanitizesSecretsFromRawErrorMessage() {
        String raw =
                "Authorization: Bearer secret-token-value-12345 api_key=my_secret sk-abcdef123456";
        String out = SessionTurnRunner.sanitizeErrorMessage(raw);
        assertFalse(out.contains("secret-token-value-12345"));
        assertFalse(out.contains("my_secret"));
        assertFalse(out.contains("sk-abcdef123456"));
    }
}
