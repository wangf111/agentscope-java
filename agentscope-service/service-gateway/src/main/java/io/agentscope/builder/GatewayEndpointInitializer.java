package io.agentscope.builder;

import java.net.URI;
import java.util.Locale;
import org.springframework.context.ApplicationContextInitializer;
import org.springframework.context.ConfigurableApplicationContext;
import org.springframework.core.env.Environment;

/** Fails fast before route table initialization when required gateway upstream URLs are unset. */
public class GatewayEndpointInitializer
        implements ApplicationContextInitializer<ConfigurableApplicationContext> {

    @Override
    public void initialize(ConfigurableApplicationContext applicationContext) {
        Environment env = applicationContext.getEnvironment();
        requireHttpUrl(
                "builder.control-plane-url (BUILDER_CONTROL_URL)",
                env.getProperty("builder.control-plane-url"));
        requireHttpUrl(
                "builder.data-plane-url (BUILDER_DATA_URL)",
                env.getProperty("builder.data-plane-url"));
        requireHttpUrl(
                "builder.scheduler-plane-url (BUILDER_SCHEDULER_URL)",
                env.getProperty("builder.scheduler-plane-url"));
    }

    static String requireHttpUrl(String name, String raw) {
        String trimmed = raw == null ? "" : raw.trim();
        if (trimmed.isEmpty() || (trimmed.contains("${") && trimmed.contains("}"))) {
            throw new IllegalStateException(name + " must be set explicitly to an http(s) URL");
        }
        URI uri;
        try {
            uri = URI.create(trimmed);
        } catch (IllegalArgumentException ex) {
            throw new IllegalStateException(name + " must be a valid http(s) URL: " + trimmed, ex);
        }
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ROOT);
        if ((!"http".equals(scheme) && !"https".equals(scheme))
                || uri.getHost() == null
                || uri.getHost().isBlank()) {
            throw new IllegalStateException(name + " must be a valid http(s) URL: " + trimmed);
        }
        return trimmed.replaceAll("/+$", "");
    }
}
