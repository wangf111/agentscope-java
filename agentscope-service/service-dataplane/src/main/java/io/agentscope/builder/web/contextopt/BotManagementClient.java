package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.ObjectMapper;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Calls the bot-client adapter internal endpoint {@code POST /internal/bot-management/create-bot}.
 * Authenticates with the same {@code X-Builder-Internal-Token} used by {@code ControlPlaneClient}.
 * The token is never logged.
 */
@Component
public class BotManagementClient {

    static final String INTERNAL_TOKEN_HEADER = "X-Builder-Internal-Token";
    static final String CREATE_PATH = "/api/internal/plaza/bot-management/create-bot";

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final String adapterUrl;
    private final String internalToken;
    private final HttpClient httpClient;

    @Autowired
    public BotManagementClient(
            BotManagementProperties properties,
            @Value("${builder.internal-token:${BUILDER_INTERNAL_TOKEN:}}") String internalToken) {
        this(
                properties.getAdapterUrl(),
                internalToken,
                HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(5)).build());
    }

    BotManagementClient(String adapterUrl, String internalToken, HttpClient httpClient) {
        this.adapterUrl = adapterUrl;
        this.internalToken = internalToken == null ? "" : internalToken;
        this.httpClient = httpClient;
    }

    /** Returns the adapter JSON body; transport failures become a structured {@code ok:false}. */
    public String createBot(
            String sessionId, String name, String description, String systemPrompt) {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("sessionId", sessionId == null ? "" : sessionId);
        body.put("name", name == null ? "" : name);
        body.put("description", description == null ? "" : description);
        body.put("systemPrompt", systemPrompt == null ? "" : systemPrompt);
        try {
            HttpRequest request =
                    HttpRequest.newBuilder(URI.create(adapterUrl + CREATE_PATH))
                            .timeout(Duration.ofSeconds(30))
                            .header("Content-Type", "application/json")
                            .header(INTERNAL_TOKEN_HEADER, internalToken)
                            .POST(
                                    HttpRequest.BodyPublishers.ofString(
                                            MAPPER.writeValueAsString(body)))
                            .build();
            HttpResponse<String> response =
                    httpClient.send(request, HttpResponse.BodyHandlers.ofString());
            String payload = response.body();
            if (payload == null || payload.isBlank()) {
                return errorJson("创建 Bot 失败：HTTP " + response.statusCode());
            }
            return payload;
        } catch (InterruptedException ex) {
            Thread.currentThread().interrupt();
            return errorJson("创建 Bot 请求被中断");
        } catch (Exception ex) {
            return errorJson("Bot 管理服务暂不可用");
        }
    }

    static String errorJson(String message) {
        try {
            Map<String, Object> out = new LinkedHashMap<>();
            out.put("ok", false);
            out.put("error", message);
            return MAPPER.writeValueAsString(out);
        } catch (Exception ex) {
            return "{\"ok\":false,\"error\":\"创建 Bot 失败\"}";
        }
    }
}
