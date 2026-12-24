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
package io.agentscope.builder.web.managed;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/** Helpers for MCP Apps tool metadata, resource CSP, and Streamable HTTP payloads. */
public final class ForkMcpAppSupport {

    public static final String MCP_APP_MIME = "text/html;profile=mcp-app";

    private ForkMcpAppSupport() {}

    public record PrefixedTool(String serverName, String remoteToolName) {}

    public static PrefixedTool splitToolName(String toolName, Set<String> serverNames) {
        if (toolName == null || toolName.isBlank()) {
            return new PrefixedTool(null, toolName);
        }
        int sep = toolName.indexOf("__");
        if (sep > 0 && sep < toolName.length() - 2) {
            String server = toolName.substring(0, sep);
            if (serverNames == null || serverNames.isEmpty() || serverNames.contains(server)) {
                return new PrefixedTool(server, toolName.substring(sep + 2));
            }
        }
        return new PrefixedTool(null, toolName);
    }

    public static String uiResourceUri(JsonNode tool) {
        if (tool == null || tool.isMissingNode() || tool.isNull()) {
            return null;
        }
        JsonNode meta = firstObject(tool, "_meta", "meta");
        if (meta == null) {
            return null;
        }
        JsonNode ui = meta.get("ui");
        String uri = text(ui, "resourceUri");
        if (uri == null) {
            uri = text(meta, "ui/resourceUri");
        }
        if (uri == null || uri.isBlank() || !uri.startsWith("ui://")) {
            return null;
        }
        if (!visibleToApp(ui)) {
            return null;
        }
        return uri;
    }

    public static boolean visibleToApp(JsonNode ui) {
        if (ui == null || ui.isMissingNode() || ui.isNull()) {
            return true;
        }
        JsonNode visibility = ui.get("visibility");
        if (visibility == null || visibility.isNull() || visibility.isMissingNode()) {
            return true;
        }
        if (visibility.isTextual()) {
            return visibility.asText().toLowerCase(Locale.ROOT).contains("app");
        }
        if (visibility.isArray()) {
            for (JsonNode item : visibility) {
                if (item != null && "app".equalsIgnoreCase(item.asText())) {
                    return true;
                }
            }
            return false;
        }
        return true;
    }

    public static List<String> normalizeDomains(Object raw) {
        LinkedHashSet<String> out = new LinkedHashSet<>();
        collectDomains(raw, out);
        return new ArrayList<>(out);
    }

    public static JsonNode parseJsonRpcBody(ObjectMapper mapper, String contentType, String body)
            throws Exception {
        if (body == null || body.isBlank()) {
            return mapper.createObjectNode();
        }
        String type = contentType == null ? "" : contentType.toLowerCase(Locale.ROOT);
        if (type.contains("text/event-stream") || looksLikeSse(body)) {
            String data = lastSseData(body);
            if (data == null || data.isBlank()) {
                throw new IllegalStateException("MCP SSE response contained no data");
            }
            return mapper.readTree(data);
        }
        return mapper.readTree(body);
    }

    public static String lastSseData(String body) {
        StringBuilder current = new StringBuilder();
        String last = null;
        for (String line : body.split("\\r?\\n", -1)) {
            if (line.startsWith("data:")) {
                if (current.length() > 0) {
                    current.append('\n');
                }
                current.append(line.substring(5).stripLeading());
            } else if (line.isEmpty()) {
                if (current.length() > 0) {
                    last = current.toString();
                    current.setLength(0);
                }
            }
        }
        if (current.length() > 0) {
            last = current.toString();
        }
        return last;
    }

    public static String htmlFromResource(JsonNode result) {
        if (result == null) {
            return null;
        }
        JsonNode contents = result.get("contents");
        if (contents == null || !contents.isArray()) {
            return text(result, "text");
        }
        for (JsonNode item : contents) {
            String mime = text(item, "mimeType");
            String html = text(item, "text");
            if (html == null || html.isBlank()) {
                continue;
            }
            if (mime == null
                    || mime.isBlank()
                    || mime.toLowerCase(Locale.ROOT).contains("text/html")) {
                return html;
            }
        }
        return null;
    }

    public static JsonNode resourceMeta(JsonNode result) {
        if (result == null) {
            return null;
        }
        JsonNode contents = result.get("contents");
        if (contents != null && contents.isArray()) {
            for (JsonNode item : contents) {
                JsonNode meta = firstObject(item, "_meta", "meta");
                if (meta != null) {
                    return meta;
                }
            }
        }
        return firstObject(result, "_meta", "meta");
    }

    public static List<String> cspDomains(JsonNode meta, String field) {
        if (meta == null) {
            return List.of();
        }
        JsonNode ui = meta.get("ui");
        JsonNode csp = ui != null ? ui.get("csp") : meta.get("csp");
        if (csp == null || csp.isNull()) {
            return List.of();
        }
        JsonNode value = csp.get(field);
        if (value == null || value.isNull()) {
            return List.of();
        }
        if (value.isArray()) {
            List<String> out = new ArrayList<>();
            for (JsonNode item : value) {
                out.addAll(normalizeDomains(item.asText()));
            }
            return out;
        }
        return normalizeDomains(value.asText());
    }

    private static void collectDomains(Object raw, Set<String> out) {
        if (raw == null) {
            return;
        }
        if (raw instanceof JsonNode node) {
            if (node.isArray()) {
                for (JsonNode item : node) {
                    collectDomains(item.asText(), out);
                }
                return;
            }
            collectDomains(node.asText(), out);
            return;
        }
        if (raw instanceof Iterable<?> iterable) {
            for (Object item : iterable) {
                collectDomains(item, out);
            }
            return;
        }
        String text = String.valueOf(raw).trim();
        if (text.isEmpty() || "null".equals(text)) {
            return;
        }
        for (String part : text.split("[,\\s]+")) {
            if (!part.isBlank()) {
                out.add(part.trim());
            }
        }
    }

    private static boolean looksLikeSse(String body) {
        String trimmed = body.stripLeading();
        return trimmed.startsWith("event:")
                || trimmed.startsWith("data:")
                || trimmed.startsWith(":");
    }

    private static JsonNode firstObject(JsonNode node, String... fields) {
        if (node == null) {
            return null;
        }
        for (String field : fields) {
            JsonNode value = node.get(field);
            if (value != null && value.isObject()) {
                return value;
            }
        }
        return null;
    }

    private static String text(JsonNode node, String field) {
        if (node == null || field == null) {
            return null;
        }
        JsonNode value = node.get(field);
        if (value == null || value.isNull() || !value.isValueNode()) {
            return null;
        }
        String text = value.asText();
        return text == null || text.isBlank() ? null : text;
    }

    static String headerIgnoreCase(Map<String, List<String>> headers, String name) {
        if (headers == null || name == null) {
            return null;
        }
        for (Map.Entry<String, List<String>> entry : headers.entrySet()) {
            if (entry.getKey() != null && name.equalsIgnoreCase(entry.getKey())) {
                List<String> values = entry.getValue();
                if (values != null && !values.isEmpty()) {
                    return values.get(0);
                }
            }
        }
        return null;
    }
}
