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
package io.agentscope.builder.web.config;

import java.net.URI;
import java.util.Locale;

/**
 * Shared startup and runtime validation for explicit cross-plane, database, and sandbox settings.
 * Rejects missing, blank, unresolved placeholder, and non-http(s) values instead of falling back to
 * local/live defaults.
 */
public final class ExplicitEndpointValidation {

    private ExplicitEndpointValidation() {}

    public static String requireHttpUrl(String name, String raw) {
        String trimmed = raw == null ? "" : raw.trim();
        if (trimmed.isEmpty() || looksUnresolvedPlaceholder(trimmed)) {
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
        return stripTrailingSlashes(trimmed);
    }

    public static String requireJdbcUrl(String name, String raw) {
        String trimmed = raw == null ? "" : raw.trim();
        if (trimmed.isEmpty() || looksUnresolvedPlaceholder(trimmed)) {
            throw new IllegalStateException(name + " must be set explicitly to a JDBC URL");
        }
        if (!trimmed.toLowerCase(Locale.ROOT).startsWith("jdbc:") || trimmed.length() <= 5) {
            throw new IllegalStateException(name + " must be a valid JDBC URL");
        }
        return trimmed;
    }

    public static String requireNonBlank(String name, String raw) {
        String trimmed = raw == null ? "" : raw.trim();
        if (trimmed.isEmpty() || looksUnresolvedPlaceholder(trimmed)) {
            throw new IllegalStateException(name + " must be set explicitly");
        }
        return trimmed;
    }

    private static boolean looksUnresolvedPlaceholder(String value) {
        return value.contains("${") && value.contains("}");
    }

    private static String stripTrailingSlashes(String value) {
        String out = value;
        while (out.endsWith("/")) {
            out = out.substring(0, out.length() - 1);
        }
        return out;
    }
}
