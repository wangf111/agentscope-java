package io.agentscope.builder.web.contextopt;

import io.agentscope.builder.web.config.ExplicitEndpointValidation;
import java.net.URI;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Configuration for the conversational {@code create_bot} tool
 * ({@code builder.dataplane.bot-management.*}).
 *
 * <p>Adapter URL resolution order: explicit {@code adapter-url} /
 * {@code BUILDER_BOT_MANAGEMENT_ADAPTER_URL}, then the origin of {@code PLAZA_BOT_COMM_MCP_URL}.
 * There is no default fallback; when enabled, an explicit http(s) URL must be configured.
 */
@Component
public class BotManagementProperties {

    private final boolean enabled;
    private final String adapterUrl;

    @Autowired
    public BotManagementProperties(
            @Value("${builder.dataplane.bot-management.enabled:true}") boolean enabled,
            @Value(
                            "${builder.dataplane.bot-management.adapter-url:${BUILDER_BOT_MANAGEMENT_ADAPTER_URL:}}")
                    String adapterUrl,
            @Value("${PLAZA_BOT_COMM_MCP_URL:}") String botCommMcpUrl) {
        this.enabled = enabled;
        String resolved = resolveAdapterUrl(adapterUrl, botCommMcpUrl);
        this.adapterUrl =
                enabled
                        ? ExplicitEndpointValidation.requireHttpUrl(
                                "builder.dataplane.bot-management.adapter-url"
                                        + " (BUILDER_BOT_MANAGEMENT_ADAPTER_URL or"
                                        + " PLAZA_BOT_COMM_MCP_URL)",
                                resolved)
                        : resolved;
    }

    BotManagementProperties(boolean enabled, String adapterUrl) {
        this.enabled = enabled;
        this.adapterUrl = adapterUrl == null ? "" : stripTrailingSlash(adapterUrl.trim());
    }

    public boolean isEnabled() {
        return enabled;
    }

    public String getAdapterUrl() {
        return adapterUrl;
    }

    static String resolveAdapterUrl(String explicit, String botCommMcpUrl) {
        if (explicit != null && !explicit.isBlank()) {
            return stripTrailingSlash(explicit.trim());
        }
        String origin = originOf(botCommMcpUrl);
        return origin != null ? origin : "";
    }

    static String originOf(String url) {
        if (url == null || url.isBlank()) {
            return null;
        }
        try {
            URI uri = URI.create(url.trim());
            if (uri.getScheme() == null || uri.getHost() == null) {
                return null;
            }
            String origin = uri.getScheme() + "://" + uri.getHost();
            if (uri.getPort() > 0) {
                origin += ":" + uri.getPort();
            }
            return origin;
        } catch (IllegalArgumentException ex) {
            return null;
        }
    }

    private static String stripTrailingSlash(String value) {
        String out = value;
        while (out.endsWith("/")) {
            out = out.substring(0, out.length() - 1);
        }
        return out;
    }
}
