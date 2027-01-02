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
package io.agentscope.builder.web.modelcfg;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.builder.web.config.ExplicitEndpointValidation;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Locale;
import java.util.Optional;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Resolves effective per-turn model and generation parameters from the control-plane internal
 * endpoint {@code GET /api/internal/plaza/models/resolve} with defense-in-depth SSRF validation
 * and {@code maxTokens} clamping.
 */
@Component
public class ModelConfigResolver {

    private static final Logger log = LoggerFactory.getLogger(ModelConfigResolver.class);
    private static final Duration DEFAULT_TIMEOUT = Duration.ofSeconds(3);

    private final String controlPlaneUrl;
    private final String internalToken;
    private final ObjectMapper objectMapper;
    private final HttpClient httpClient;
    private final Duration requestTimeout;

    @Autowired
    public ModelConfigResolver(
            @Value("${builder.control-plane-url:}") String controlPlaneUrl,
            @Value("${builder.internal-token:${BUILDER_INTERNAL_TOKEN:}}") String internalToken,
            ObjectMapper objectMapper) {
        this(
                ExplicitEndpointValidation.requireHttpUrl(
                        "builder.control-plane-url (BUILDER_CONTROL_URL)", controlPlaneUrl),
                internalToken,
                objectMapper,
                DEFAULT_TIMEOUT);
    }

    public ModelConfigResolver(
            String controlPlaneUrl,
            String internalToken,
            ObjectMapper objectMapper,
            Duration requestTimeout) {
        this.controlPlaneUrl =
                controlPlaneUrl == null ? "" : controlPlaneUrl.trim().replaceAll("/+$", "");
        this.internalToken = internalToken == null ? "" : internalToken.trim();
        this.objectMapper = objectMapper == null ? new ObjectMapper() : objectMapper;
        this.requestTimeout = requestTimeout == null ? DEFAULT_TIMEOUT : requestTimeout;
        this.httpClient = HttpClient.newBuilder().connectTimeout(this.requestTimeout).build();
    }

    /**
     * Fetches the effective model config for the given turn. Returns {@link Optional#empty()} on
     * any non-fatal degradation so conversations are never blocked when control-plane model config
     * is unavailable.
     */
    public Optional<ResolvedModelConfig> resolve(String agentId, String userId, String sessionId) {
        if (controlPlaneUrl.isEmpty() || internalToken.isEmpty()) {
            return Optional.empty();
        }
        try {
            String url =
                    controlPlaneUrl
                            + "/api/internal/plaza/models/resolve?agentId="
                            + encode(agentId)
                            + "&userId="
                            + encode(userId)
                            + "&sessionId="
                            + encode(sessionId);

            HttpRequest req =
                    HttpRequest.newBuilder()
                            .uri(URI.create(url))
                            .timeout(requestTimeout)
                            .header(InternalTokenAuthFilter.INTERNAL_TOKEN_HEADER, internalToken)
                            .GET()
                            .build();

            HttpResponse<String> resp =
                    httpClient.send(
                            req, HttpResponse.BodyHandlers.ofString(StandardCharsets.UTF_8));
            if (resp.statusCode() != 200) {
                log.warn(
                        "Model config resolve returned HTTP {} for agentId={}, falling back to"
                                + " default",
                        resp.statusCode(),
                        agentId);
                return Optional.empty();
            }

            JsonNode root = objectMapper.readTree(resp.body());
            boolean useEnvDefault = root.path("useEnvDefault").asBoolean(true);
            String modelSource = root.path("modelSource").asText("");
            String modelRefId = root.path("modelRefId").asText("");
            String protocol = root.path("protocol").asText("").trim().toLowerCase(Locale.ROOT);
            String modelId = root.path("modelId").asText("").trim();
            String baseUrl = root.path("baseUrl").asText("").trim();
            String apiKey = root.path("apiKey").asText("");
            boolean locked = root.path("locked").asBoolean(false);
            Integer maxTokensLimit = intOrNull(root, "maxTokensLimit");

            JsonNode params = root.path("params");
            Double temperature = doubleOrNull(params, "temperature");
            Double topP = doubleOrNull(params, "topP");
            Integer maxTokens = intOrNull(params, "maxTokens");
            Integer historyRounds = intOrNull(params, "historyRounds");
            Boolean enableThinking = boolOrNull(params, "enableThinking");
            Integer thinkingBudget = intOrNull(params, "thinkingBudget");
            String reasoningEffort = textOrNull(params, "reasoningEffort");

            // Defense-in-depth maxTokens clamp on the data plane side
            if (maxTokens != null
                    && maxTokensLimit != null
                    && maxTokensLimit > 0
                    && maxTokens > maxTokensLimit) {
                maxTokens = maxTokensLimit;
            }

            // Defense-in-depth SSRF validation before constructing any model client
            if (!useEnvDefault) {
                String ssrfErr = validateBaseUrl(protocol, baseUrl);
                if (ssrfErr != null) {
                    log.warn(
                            "Blocked model config for agentId={} due to SSRF check: {}",
                            agentId,
                            ssrfErr);
                    return Optional.empty();
                }
            }

            return Optional.of(
                    new ResolvedModelConfig(
                            useEnvDefault,
                            modelSource,
                            modelRefId,
                            protocol,
                            modelId,
                            baseUrl,
                            apiKey,
                            temperature,
                            topP,
                            maxTokens,
                            maxTokensLimit,
                            historyRounds,
                            enableThinking,
                            thinkingBudget,
                            reasoningEffort,
                            locked));
        } catch (Exception e) {
            log.warn(
                    "Model config resolve failed for agentId={} ({}), falling back to default",
                    agentId,
                    e.getClass().getSimpleName());
            return Optional.empty();
        }
    }

    /**
     * Validates model protocol and baseUrl against SSRF rules. Returns {@code null} when valid, or
     * a rejection reason string when invalid.
     */
    public static String validateBaseUrl(String protocol, String rawBaseUrl) {
        String proto = protocol == null ? "" : protocol.trim().toLowerCase(Locale.ROOT);
        if (!"openai".equals(proto) && !"dashscope".equals(proto)) {
            return "unsupported protocol: " + proto;
        }
        String cleaned = rawBaseUrl == null ? "" : rawBaseUrl.trim();
        if (cleaned.isEmpty()) {
            return "dashscope".equals(proto) ? null : "openai protocol requires non-empty baseUrl";
        }
        URI uri;
        try {
            uri = URI.create(cleaned);
        } catch (IllegalArgumentException e) {
            return "invalid baseUrl syntax";
        }
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ROOT);
        if (!"http".equals(scheme) && !"https".equals(scheme)) {
            return "baseUrl scheme must be http or https";
        }
        if (uri.getRawUserInfo() != null) {
            return "baseUrl must not contain userinfo";
        }
        String host = uri.getHost();
        if (host == null || host.isBlank()) {
            return "baseUrl must contain a valid host";
        }
        String normalizedHost = host.trim().toLowerCase(Locale.ROOT);
        if (normalizedHost.startsWith("[") && normalizedHost.endsWith("]")) {
            normalizedHost = normalizedHost.substring(1, normalizedHost.length() - 1);
        }
        boolean allowLoopback = isLoopbackAllowed(normalizedHost);
        if ("localhost".equals(normalizedHost) || normalizedHost.endsWith(".localhost")) {
            return allowLoopback ? null : "loopback host is forbidden";
        }
        try {
            InetAddress[] addresses = InetAddress.getAllByName(normalizedHost);
            if (addresses == null || addresses.length == 0) {
                return "failed to resolve host";
            }
            for (InetAddress addr : addresses) {
                String err = validateAddress(addr, allowLoopback);
                if (err != null) {
                    return err;
                }
            }
            return null;
        } catch (Exception e) {
            return "failed to resolve host";
        }
    }

    static String validateAddress(InetAddress addr, boolean allowLoopback) {
        if (addr == null) {
            return "null address";
        }
        if (addr.isAnyLocalAddress()) {
            return "unspecified address is forbidden";
        }
        if (addr instanceof Inet4Address) {
            byte[] b = addr.getAddress();
            if ((b[0] & 0xFF) == 0) {
                return "0.0.0.0/8 address is forbidden";
            }
        }
        if (addr.isLinkLocalAddress() || addr.isMulticastAddress()) {
            return "link-local or multicast address is forbidden";
        }
        if (addr.isLoopbackAddress()) {
            return allowLoopback ? null : "loopback address is forbidden";
        }
        // RFC1918 site-local addresses and public addresses are allowed
        return null;
    }

    private static boolean isLoopbackAllowed(String host) {
        String env = System.getenv("MODEL_CONFIG_ALLOW_LOOPBACK");
        if (env != null) {
            String v = env.trim().toLowerCase(Locale.ROOT);
            if ("1".equals(v) || "true".equals(v) || "yes".equals(v)) {
                return true;
            }
        }
        String prop = System.getProperty("model.config.allow.loopback");
        if (prop != null) {
            String v = prop.trim().toLowerCase(Locale.ROOT);
            if ("1".equals(v) || "true".equals(v) || "yes".equals(v)) {
                return true;
            }
        }
        String allowedHosts = System.getenv("MODEL_CONFIG_ALLOWED_HOSTS");
        if (allowedHosts != null && !allowedHosts.isBlank()) {
            for (String item : allowedHosts.split(",")) {
                if (item.trim().equalsIgnoreCase(host)) {
                    return true;
                }
            }
        }
        return false;
    }

    private static String encode(String v) {
        return URLEncoder.encode(v == null ? "" : v, StandardCharsets.UTF_8);
    }

    private static Double doubleOrNull(JsonNode node, String field) {
        if (node == null || !node.has(field) || node.get(field).isNull()) {
            return null;
        }
        return node.get(field).asDouble();
    }

    private static Integer intOrNull(JsonNode node, String field) {
        if (node == null || !node.has(field) || node.get(field).isNull()) {
            return null;
        }
        return node.get(field).asInt();
    }

    private static Boolean boolOrNull(JsonNode node, String field) {
        if (node == null || !node.has(field) || node.get(field).isNull()) {
            return null;
        }
        return node.get(field).asBoolean();
    }

    private static String textOrNull(JsonNode node, String field) {
        if (node == null || !node.has(field) || node.get(field).isNull()) {
            return null;
        }
        String v = node.get(field).asText("").trim();
        return v.isEmpty() ? null : v;
    }
}
