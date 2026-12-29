package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.JsonNode;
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
 * Evaluates main-Bot management tool approval via the adapter internal endpoint
 * {@code POST /internal/bot-management/tool-approval/evaluate}.
 * The adapter resolves the real logged-in user via {@code resolveOwner(sessionId)},
 * so model-supplied arguments can never spoof identity or bypass hard boundaries.
 */
@Component
public class ToolApprovalClient {

    static final String INTERNAL_TOKEN_HEADER = "X-Builder-Internal-Token";
    static final String EVALUATE_PATH = "/internal/bot-management/tool-approval/evaluate";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    public record Decision(
            String decision, // "allow" | "ask" | "deny"
            String source,
            String reason,
            String displayName,
            String impactScope,
            boolean hardBoundary) {

        public boolean isAllow() {
            return "allow".equalsIgnoreCase(decision);
        }

        public boolean isAsk() {
            return "ask".equalsIgnoreCase(decision);
        }

        public boolean isDeny() {
            return "deny".equalsIgnoreCase(decision);
        }
    }

    private final String adapterUrl;
    private final String internalToken;
    private final HttpClient httpClient;

    @Autowired
    public ToolApprovalClient(
            BotManagementProperties properties,
            @Value("${builder.internal-token:${BUILDER_INTERNAL_TOKEN:}}") String internalToken) {
        this(
                properties.getAdapterUrl(),
                internalToken,
                HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(5)).build());
    }

    public ToolApprovalClient(String adapterUrl, String internalToken, HttpClient httpClient) {
        this.adapterUrl = adapterUrl;
        this.internalToken = internalToken == null ? "" : internalToken;
        this.httpClient = httpClient;
    }

    public Decision evaluate(
            String sessionId, MainBotToolMetadata.Entry meta, Map<String, Object> rawArgs) {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("sessionId", sessionId == null ? "" : sessionId);
        body.put("toolName", meta.toolName());
        body.put("toolCategory", meta.category());
        body.put("defaultApproval", meta.defaultApproval().wire());
        body.put("hardBoundary", meta.hardBoundary());
        body.put("requiredRole", meta.requiredRole());
        body.put("resourceScope", meta.impactScope());
        body.put("argsSummary", MainBotToolMetadata.sanitizeInput(rawArgs));
        try {
            HttpRequest req =
                    HttpRequest.newBuilder(URI.create(adapterUrl + EVALUATE_PATH))
                            .timeout(Duration.ofSeconds(15))
                            .header("Content-Type", "application/json")
                            .header(INTERNAL_TOKEN_HEADER, internalToken)
                            .POST(
                                    HttpRequest.BodyPublishers.ofString(
                                            MAPPER.writeValueAsString(body)))
                            .build();
            HttpResponse<String> resp = httpClient.send(req, HttpResponse.BodyHandlers.ofString());
            if (resp.statusCode() >= 200 && resp.statusCode() < 300 && resp.body() != null) {
                JsonNode node = MAPPER.readTree(resp.body());
                String dec = node.path("decision").asText("");
                if ("allow".equals(dec) || "ask".equals(dec) || "deny".equals(dec)) {
                    return new Decision(
                            dec,
                            node.path("source").asText("policy"),
                            node.path("reason").asText(""),
                            node.path("displayName").asText(meta.displayName()),
                            node.path("impactScope").asText(meta.impactScope()),
                            node.path("hardBoundary").asBoolean(meta.hardBoundary()));
                }
            }
        } catch (InterruptedException ex) {
            Thread.currentThread().interrupt();
        } catch (Exception ignored) {
            // Fail closed below.
        }
        // Fail closed: hard boundaries and always_ask/auto_review ask; never_ask only if non-admin
        // & non-hard-boundary
        if (meta.hardBoundary()
                || meta.defaultApproval() != MainBotToolMetadata.DefaultApproval.NEVER_ASK
                || "admin".equals(meta.requiredRole())) {
            return new Decision(
                    "admin".equals(meta.requiredRole()) ? "deny" : "ask",
                    "fail_closed",
                    "审批服务暂不可用，按安全默认策略拦截",
                    meta.displayName(),
                    meta.impactScope(),
                    meta.hardBoundary());
        }
        return new Decision(
                "allow",
                "default_class",
                "默认只读/低风险操作",
                meta.displayName(),
                meta.impactScope(),
                false);
    }
}
