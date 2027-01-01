package io.agentscope.builder.web.a2a;

import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.core.env.Environment;
import org.springframework.stereotype.Component;

/**
 * Delegation step timeout. The primary limit is inactivity: a step fails only when its session has
 * produced no new events for the inactivity window. A separate absolute cap bounds the whole step.
 * The legacy key {@code builder.delegation.step-timeout-ms} remains an alias of the absolute cap.
 * Both layers can be overridden per Bot.
 */
@Component
public class DelegationTimeoutProperties {

    public static final String PROPERTY_KEY = "builder.delegation.step-timeout-ms";
    public static final long DEFAULT_STEP_TIMEOUT_MS = 3_600_000L;
    public static final long DEFAULT_INACTIVITY_TIMEOUT_MS = 600_000L;
    public static final long MIN_STEP_TIMEOUT_MS = 10_000L;
    private static final long LEASE_BUFFER_MS = 60_000L;

    public record Limits(Duration inactivity, Duration absolute) {}

    private final Duration inactivity;
    private final Duration absolute;
    private final Map<String, Limits> perBot;

    public DelegationTimeoutProperties() {
        this(DEFAULT_INACTIVITY_TIMEOUT_MS, DEFAULT_STEP_TIMEOUT_MS, Map.of());
    }

    public DelegationTimeoutProperties(long absoluteTimeoutMs) {
        this(DEFAULT_INACTIVITY_TIMEOUT_MS, absoluteTimeoutMs, Map.of());
    }

    DelegationTimeoutProperties(long inactivityMs, long absoluteMs, Map<String, Limits> perBot) {
        this.inactivity = Duration.ofMillis(Math.max(1L, inactivityMs));
        this.absolute = Duration.ofMillis(Math.max(MIN_STEP_TIMEOUT_MS, absoluteMs));
        this.perBot = perBot == null ? Map.of() : Map.copyOf(perBot);
    }

    @Autowired
    public DelegationTimeoutProperties(Environment env) {
        this(
                millis(
                        env,
                        "builder.delegation.step-inactivity-timeout-ms",
                        DEFAULT_INACTIVITY_TIMEOUT_MS),
                absoluteFrom(env),
                parseBotLimits(env.getProperty("builder.delegation.bot-timeouts", "")));
    }

    private static long absoluteFrom(Environment env) {
        String explicit = env.getProperty("builder.delegation.step-absolute-timeout-ms");
        if (explicit != null && !explicit.isBlank()) {
            return parseLong(explicit, DEFAULT_STEP_TIMEOUT_MS);
        }
        String legacy = env.getProperty(PROPERTY_KEY);
        if (legacy != null && !legacy.isBlank()) {
            return parseLong(legacy, DEFAULT_STEP_TIMEOUT_MS);
        }
        return DEFAULT_STEP_TIMEOUT_MS;
    }

    private static long millis(Environment env, String key, long fallback) {
        String raw = env.getProperty(key);
        if (raw == null || raw.isBlank()) {
            return fallback;
        }
        return parseLong(raw, fallback);
    }

    private static long parseLong(String raw, long fallback) {
        try {
            return Long.parseLong(raw.trim());
        } catch (NumberFormatException ex) {
            return fallback;
        }
    }

    static Map<String, Limits> parseBotLimits(String raw) {
        Map<String, Limits> out = new LinkedHashMap<>();
        if (raw == null || raw.isBlank()) {
            return out;
        }
        for (String part : raw.split(",")) {
            String item = part.trim();
            int eq = item.indexOf('=');
            if (eq <= 0) {
                continue;
            }
            String bot = item.substring(0, eq).trim();
            String spec = item.substring(eq + 1).trim();
            if (bot.isEmpty() || spec.isEmpty()) {
                continue;
            }
            String[] bits = spec.split(":");
            long inactivitySec = parseLong(bits[0], DEFAULT_INACTIVITY_TIMEOUT_MS / 1000L);
            long absoluteSec =
                    bits.length > 1
                            ? parseLong(bits[1], DEFAULT_STEP_TIMEOUT_MS / 1000L)
                            : DEFAULT_STEP_TIMEOUT_MS / 1000L;
            out.put(
                    bot,
                    new Limits(
                            Duration.ofSeconds(Math.max(1L, inactivitySec)),
                            Duration.ofSeconds(Math.max(1L, absoluteSec))));
        }
        return out;
    }

    public Duration stepTimeout() {
        return absolute;
    }

    public long stepTimeoutMs() {
        return absolute.toMillis();
    }

    public Duration inactivityTimeout() {
        return inactivity;
    }

    public Limits limitsFor(String botId) {
        if (botId != null && perBot.containsKey(botId.trim())) {
            return perBot.get(botId.trim());
        }
        return new Limits(inactivity, absolute);
    }

    /** Longest absolute cap across the global setting and every per-Bot override. */
    public Duration maxAbsoluteTimeout() {
        Duration max = absolute;
        for (Limits limits : perBot.values()) {
            if (limits.absolute().compareTo(max) > 0) {
                max = limits.absolute();
            }
        }
        return max;
    }

    public long leaseMs() {
        return Math.max(LEASE_BUFFER_MS, maxAbsoluteTimeout().toMillis() + LEASE_BUFFER_MS);
    }

    public static Duration resolveOrDefault(Duration candidate) {
        if (candidate == null || candidate.isNegative() || candidate.isZero()) {
            return Duration.ofMillis(DEFAULT_STEP_TIMEOUT_MS);
        }
        return candidate;
    }
}
