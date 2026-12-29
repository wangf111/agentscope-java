package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.ObjectMapper;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Calls adapter internal endpoints for M3 secure credential form cards and connector connectivity
 * testing. Never carries or logs plaintext credentials.
 */
@Component
public class CredentialFormClient {

    static final String INTERNAL_TOKEN_HEADER = "X-Builder-Internal-Token";
    static final String FORMS_PATH = "/internal/bot-management/credential-forms";
    static final String CONNECTOR_TEST_PATH = "/internal/bot-management/connectors/test";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final String adapterUrl;
    private final String internalToken;
    private final HttpClient httpClient;

    @Autowired
    public CredentialFormClient(
            BotManagementProperties properties,
            @Value("${builder.internal-token:${BUILDER_INTERNAL_TOKEN:}}") String internalToken) {
        this(
                properties.getAdapterUrl(),
                internalToken,
                HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(5)).build());
    }

    public CredentialFormClient(String adapterUrl, String internalToken, HttpClient httpClient) {
        this.adapterUrl = adapterUrl;
        this.internalToken = internalToken == null ? "" : internalToken;
        this.httpClient = httpClient;
    }

    public String createForm(Map<String, Object> payload) {
        return postJson(FORMS_PATH, payload);
    }

    public String getStatus(String sessionId, String formId) {
        String encodedForm =
                URLEncoder.encode(formId == null ? "" : formId, StandardCharsets.UTF_8);
        String encodedSess =
                URLEncoder.encode(sessionId == null ? "" : sessionId, StandardCharsets.UTF_8);
        String path = FORMS_PATH + "/" + encodedForm + "/status?sessionId=" + encodedSess;
        try {
            HttpRequest request =
                    HttpRequest.newBuilder(URI.create(adapterUrl + path))
                            .timeout(Duration.ofSeconds(15))
                            .header(INTERNAL_TOKEN_HEADER, internalToken)
                            .GET()
                            .build();
            HttpResponse<String> resp =
                    httpClient.send(request, HttpResponse.BodyHandlers.ofString());
            return resp.body() == null || resp.body().isBlank()
                    ? errorJson("查询凭证状态失败：HTTP " + resp.statusCode())
                    : resp.body();
        } catch (InterruptedException ex) {
            Thread.currentThread().interrupt();
            return errorJson("查询凭证状态被中断");
        } catch (Exception ex) {
            return errorJson("凭证表单服务暂不可用");
        }
    }

    public String testConnector(String sessionId, String connectorId) {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("sessionId", sessionId == null ? "" : sessionId);
        body.put("connectorId", connectorId == null ? "" : connectorId);
        return postJson(CONNECTOR_TEST_PATH, body);
    }

    private String postJson(String path, Map<String, Object> body) {
        try {
            HttpRequest request =
                    HttpRequest.newBuilder(URI.create(adapterUrl + path))
                            .timeout(Duration.ofSeconds(30))
                            .header("Content-Type", "application/json")
                            .header(INTERNAL_TOKEN_HEADER, internalToken)
                            .POST(
                                    HttpRequest.BodyPublishers.ofString(
                                            MAPPER.writeValueAsString(body)))
                            .build();
            HttpResponse<String> resp =
                    httpClient.send(request, HttpResponse.BodyHandlers.ofString());
            return resp.body() == null || resp.body().isBlank()
                    ? errorJson("请求失败：HTTP " + resp.statusCode())
                    : resp.body();
        } catch (InterruptedException ex) {
            Thread.currentThread().interrupt();
            return errorJson("请求被中断");
        } catch (Exception ex) {
            return errorJson("凭证表单服务暂不可用");
        }
    }

    static String errorJson(String message) {
        try {
            Map<String, Object> out = new LinkedHashMap<>();
            out.put("ok", false);
            out.put("error", message);
            return MAPPER.writeValueAsString(out);
        } catch (Exception ex) {
            return "{\"ok\":false,\"error\":\"凭证表单服务暂不可用\"}";
        }
    }
}
