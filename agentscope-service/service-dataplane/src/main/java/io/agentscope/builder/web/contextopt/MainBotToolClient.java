package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.ObjectMapper;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.regex.Pattern;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Unified internal HTTP client from dataplane main-Bot tools to bot-client adapter.
 * Every call passes only sessionId + toolName + non-secret args; the adapter resolves the real
 * human user via resolveOwner and enforces main-Bot-only + UI-identical RBAC.
 */
@Component
public class MainBotToolClient {

    private static final Logger log = LoggerFactory.getLogger(MainBotToolClient.class);
    private static final String EXECUTE_PATH = "/api/internal/plaza/main-bot-tools/execute";
    private static final Duration TIMEOUT = Duration.ofSeconds(25);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final Pattern SUSPECTED_SECRET_PATTERN =
            Pattern.compile(
                    "(pm_pat_[A-Za-z0-9._-]{6,}|sk-[A-Za-z0-9]{12,}|ghp_[A-Za-z0-9]{16,}|Bearer\\s+[A-Za-z0-9._-]{12,})",
                    Pattern.CASE_INSENSITIVE);

    private final BotManagementProperties properties;
    private final String internalToken;
    private final HttpClient httpClient;

    @Autowired
    public MainBotToolClient(
            BotManagementProperties properties,
            @Value("${BUILDER_INTERNAL_TOKEN:${AISTIO_INTERNAL_TOKEN:builder-internal-dev-token}}")
                    String internalToken) {
        this(
                properties,
                internalToken,
                HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(5)).build());
    }

    MainBotToolClient(
            BotManagementProperties properties, String internalToken, HttpClient httpClient) {
        this.properties = properties;
        this.internalToken = internalToken == null ? "" : internalToken.trim();
        this.httpClient = httpClient;
    }

    public boolean isEnabled() {
        return properties != null && properties.isEnabled();
    }

    public String execute(String sessionId, String toolName, Map<String, Object> args) {
        if (sessionId == null || sessionId.isBlank()) {
            return MainBotToolResultText.toNaturalLanguage(errorJson("当前会话不可用，无法执行管理操作"));
        }
        if (toolName == null || toolName.isBlank()) {
            return MainBotToolResultText.toNaturalLanguage(errorJson("工具名不能为空"));
        }
        Map<String, Object> safeArgs = args == null ? Map.of() : args;
        if (containsSuspectedSecret(safeArgs)) {
            return MainBotToolResultText.toNaturalLanguage(
                    errorJson("检测到疑似明文密钥或令牌，请改用安全凭证卡片（request_credential）由用户在前端掩码填写"));
        }
        if (!isEnabled()) {
            return MainBotToolResultText.toNaturalLanguage(errorJson("主 Bot 管理工具通道未配置"));
        }
        try {
            Map<String, Object> payload = new LinkedHashMap<>();
            payload.put("sessionId", sessionId);
            payload.put("toolName", toolName);
            payload.put("args", safeArgs);
            String body = MAPPER.writeValueAsString(payload);
            String url = properties.getAdapterUrl() + EXECUTE_PATH;
            HttpRequest req =
                    HttpRequest.newBuilder(URI.create(url))
                            .timeout(TIMEOUT)
                            .header("Content-Type", "application/json")
                            .header("X-Builder-Internal-Token", internalToken)
                            .POST(HttpRequest.BodyPublishers.ofString(body, StandardCharsets.UTF_8))
                            .build();
            HttpResponse<String> resp =
                    httpClient.send(
                            req, HttpResponse.BodyHandlers.ofString(StandardCharsets.UTF_8));
            String respBody = resp.body() == null ? "" : resp.body();
            if (resp.statusCode() >= 200 && resp.statusCode() < 300) {
                return MainBotToolResultText.toNaturalLanguage(
                        respBody.isBlank() ? "{\"ok\":true}" : respBody);
            }
            if (respBody.trim().startsWith("{")) {
                return MainBotToolResultText.toNaturalLanguage(respBody);
            }
            return MainBotToolResultText.toNaturalLanguage(
                    errorJson("操作失败（HTTP " + resp.statusCode() + "）"));
        } catch (Exception e) {
            log.warn("MainBotToolClient execute failed tool={}: {}", toolName, e.getMessage());
            return MainBotToolResultText.toNaturalLanguage(errorJson("调用管理接口失败：" + e.getMessage()));
        }
    }

    static boolean containsSuspectedSecret(Object value) {
        if (value == null) return false;
        if (value instanceof String s) {
            return SUSPECTED_SECRET_PATTERN.matcher(s).find();
        }
        if (value instanceof Map<?, ?> map) {
            for (Map.Entry<?, ?> e : map.entrySet()) {
                if (containsSuspectedSecret(e.getValue())) return true;
            }
        }
        if (value instanceof Iterable<?> it) {
            for (Object item : it) {
                if (containsSuspectedSecret(item)) return true;
            }
        }
        return false;
    }

    static String errorJson(String message) {
        try {
            return MAPPER.writeValueAsString(Map.of("ok", false, "error", message));
        } catch (Exception e) {
            return "{\"ok\":false,\"error\":\"操作失败\"}";
        }
    }
}
