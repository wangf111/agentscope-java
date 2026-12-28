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
package io.agentscope.builder.web.webtools;

import java.util.Locale;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Configuration for the built-in {@code web_fetch} / {@code web_search} tools
 * ({@code builder.dataplane.web-tools.*}).
 *
 * <p>Search API keys may also come from the standard environment variables {@code TAVILY_API_KEY},
 * {@code BOCHA_API_KEY}, {@code BRAVE_SEARCH_API_KEY}, {@code SERPER_API_KEY} and {@code
 * SEARXNG_URL} when the corresponding property is blank. Keys are never logged or rendered by
 * {@link #toString()}.
 */
@Component
public class WebToolsProperties {

    private final boolean enabled;
    private final int connectTimeoutSeconds;
    private final int readTimeoutSeconds;
    private final int maxBodyBytes;
    private final int maxRedirects;
    private final int defaultMaxChars;
    private final int maxAllowedChars;
    private final int defaultSearchLimit;
    private final int maxSearchLimit;
    private final String searchProvider;
    private final String tavilyApiKey;
    private final String bochaApiKey;
    private final String braveApiKey;
    private final String serperApiKey;
    private final String searxngUrl;

    @Autowired
    public WebToolsProperties(
            @Value("${builder.dataplane.web-tools.enabled:true}") boolean enabled,
            @Value("${builder.dataplane.web-tools.connect-timeout-seconds:10}")
                    int connectTimeoutSeconds,
            @Value("${builder.dataplane.web-tools.read-timeout-seconds:15}") int readTimeoutSeconds,
            @Value("${builder.dataplane.web-tools.max-body-bytes:1048576}") int maxBodyBytes,
            @Value("${builder.dataplane.web-tools.max-redirects:5}") int maxRedirects,
            @Value("${builder.dataplane.web-tools.default-max-chars:8000}") int defaultMaxChars,
            @Value("${builder.dataplane.web-tools.max-allowed-chars:16000}") int maxAllowedChars,
            @Value("${builder.dataplane.web-tools.default-search-limit:5}") int defaultSearchLimit,
            @Value("${builder.dataplane.web-tools.max-search-limit:10}") int maxSearchLimit,
            @Value("${builder.dataplane.web-tools.search-provider:auto}") String searchProvider,
            @Value("${builder.dataplane.web-tools.tavily-api-key:}") String tavilyApiKey,
            @Value("${builder.dataplane.web-tools.bocha-api-key:}") String bochaApiKey,
            @Value("${builder.dataplane.web-tools.brave-api-key:}") String braveApiKey,
            @Value("${builder.dataplane.web-tools.serper-api-key:}") String serperApiKey,
            @Value("${builder.dataplane.web-tools.searxng-url:}") String searxngUrl) {
        this.enabled = enabled;
        this.connectTimeoutSeconds = Math.max(1, connectTimeoutSeconds);
        this.readTimeoutSeconds = Math.max(1, readTimeoutSeconds);
        this.maxBodyBytes = Math.max(1024, maxBodyBytes);
        this.maxRedirects = Math.max(0, maxRedirects);
        this.defaultMaxChars = Math.max(500, defaultMaxChars);
        this.maxAllowedChars = Math.max(this.defaultMaxChars, maxAllowedChars);
        this.defaultSearchLimit = Math.max(1, defaultSearchLimit);
        this.maxSearchLimit = Math.max(this.defaultSearchLimit, maxSearchLimit);
        this.searchProvider = normalizeProvider(searchProvider);
        this.tavilyApiKey = firstNonBlank(tavilyApiKey, env("TAVILY_API_KEY"));
        this.bochaApiKey = firstNonBlank(bochaApiKey, env("BOCHA_API_KEY"));
        this.braveApiKey = firstNonBlank(braveApiKey, env("BRAVE_SEARCH_API_KEY"));
        this.serperApiKey = firstNonBlank(serperApiKey, env("SERPER_API_KEY"));
        this.searxngUrl = firstNonBlank(searxngUrl, env("SEARXNG_URL"));
    }

    private WebToolsProperties(
            boolean enabled,
            String searchProvider,
            String tavilyApiKey,
            String bochaApiKey,
            String braveApiKey,
            String serperApiKey,
            String searxngUrl) {
        this.enabled = enabled;
        this.connectTimeoutSeconds = 10;
        this.readTimeoutSeconds = 15;
        this.maxBodyBytes = 1024 * 1024;
        this.maxRedirects = 5;
        this.defaultMaxChars = 8000;
        this.maxAllowedChars = 16000;
        this.defaultSearchLimit = 5;
        this.maxSearchLimit = 10;
        this.searchProvider = normalizeProvider(searchProvider);
        this.tavilyApiKey = trim(tavilyApiKey);
        this.bochaApiKey = trim(bochaApiKey);
        this.braveApiKey = trim(braveApiKey);
        this.serperApiKey = trim(serperApiKey);
        this.searxngUrl = trim(searxngUrl);
    }

    /** Defaults with no search keys (used when Spring does not provide the bean, and in tests). */
    public static WebToolsProperties defaults() {
        return new WebToolsProperties(true, "auto", "", "", "", "", "");
    }

    /** Copy with explicit search settings, for tests (environment variables are ignored). */
    public WebToolsProperties withSearch(
            String provider,
            String tavily,
            String bocha,
            String brave,
            String serper,
            String searxng) {
        return new WebToolsProperties(enabled, provider, tavily, bocha, brave, serper, searxng);
    }

    private static String normalizeProvider(String provider) {
        return provider == null || provider.isBlank()
                ? "auto"
                : provider.trim().toLowerCase(Locale.ROOT);
    }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }

    private static String env(String name) {
        try {
            return System.getenv(name);
        } catch (SecurityException ex) {
            return null;
        }
    }

    private static String firstNonBlank(String a, String b) {
        if (a != null && !a.isBlank()) {
            return a.trim();
        }
        if (b != null && !b.isBlank()) {
            return b.trim();
        }
        return "";
    }

    public boolean isEnabled() {
        return enabled;
    }

    public int getConnectTimeoutSeconds() {
        return connectTimeoutSeconds;
    }

    public int getReadTimeoutSeconds() {
        return readTimeoutSeconds;
    }

    public int getMaxBodyBytes() {
        return maxBodyBytes;
    }

    public int getMaxRedirects() {
        return maxRedirects;
    }

    public int getDefaultMaxChars() {
        return defaultMaxChars;
    }

    public int getMaxAllowedChars() {
        return maxAllowedChars;
    }

    public int getDefaultSearchLimit() {
        return defaultSearchLimit;
    }

    public int getMaxSearchLimit() {
        return maxSearchLimit;
    }

    public String getSearchProvider() {
        return searchProvider;
    }

    public String getTavilyApiKey() {
        return tavilyApiKey;
    }

    public String getBochaApiKey() {
        return bochaApiKey;
    }

    public String getBraveApiKey() {
        return braveApiKey;
    }

    public String getSerperApiKey() {
        return serperApiKey;
    }

    public String getSearxngUrl() {
        return searxngUrl;
    }

    /** Never renders key material. */
    @Override
    public String toString() {
        return "WebToolsProperties{enabled="
                + enabled
                + ", searchProvider="
                + searchProvider
                + ", tavilyKeyConfigured="
                + !tavilyApiKey.isEmpty()
                + ", bochaKeyConfigured="
                + !bochaApiKey.isEmpty()
                + ", braveKeyConfigured="
                + !braveApiKey.isEmpty()
                + ", serperKeyConfigured="
                + !serperApiKey.isEmpty()
                + ", searxngConfigured="
                + !searxngUrl.isEmpty()
                + "}";
    }
}
