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

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import java.io.IOException;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Public web search with pluggable providers. {@code auto} picks the first configured provider in
 * the order Tavily → Bocha → Brave → Serper → SearXNG, otherwise the zero-key fallback (Wikipedia +
 * GitHub public APIs). API keys are only sent as request headers and never appear in results,
 * errors or logs.
 */
public final class WebSearchClient {

    public static final String FALLBACK_NOTE =
            "当前使用免 Key 公开知识库兜底引擎（Wikipedia + GitHub）；如需全网实时检索，请在环境变量中配置"
                    + " TAVILY_API_KEY / BOCHA_API_KEY / BRAVE_SEARCH_API_KEY / SERPER_API_KEY 或"
                    + " SEARXNG_URL。";

    private static final ObjectMapper MAPPER = new ObjectMapper();

    public record SearchHit(String title, String url, String snippet, String source) {}

    public record SearchResponse(
            String providerLabel, boolean isFallback, List<SearchHit> results, String note) {}

    /** Provider base URLs, overridable for unit tests. */
    public record Endpoints(
            String tavily,
            String bocha,
            String brave,
            String serper,
            String wikipediaZh,
            String wikipediaEn,
            String github) {
        public static Endpoints defaults() {
            return new Endpoints(
                    "https://api.tavily.com",
                    "https://api.bochaai.com",
                    "https://api.search.brave.com",
                    "https://google.serper.dev",
                    "https://zh.wikipedia.org",
                    "https://en.wikipedia.org",
                    "https://api.github.com");
        }
    }

    private final WebToolsProperties props;
    private final SsrfSafeHttpClient http;
    private final Endpoints endpoints;

    public WebSearchClient(WebToolsProperties props, SsrfSafeHttpClient http) {
        this(props, http, Endpoints.defaults());
    }

    public WebSearchClient(WebToolsProperties props, SsrfSafeHttpClient http, Endpoints endpoints) {
        this.props = props == null ? WebToolsProperties.defaults() : props;
        this.http = http;
        this.endpoints = endpoints == null ? Endpoints.defaults() : endpoints;
    }

    /** Resolves which provider will be used for the configured settings. */
    public String resolveProvider() {
        String p = props.getSearchProvider();
        if (!"auto".equals(p)) {
            return p;
        }
        if (!props.getTavilyApiKey().isEmpty()) {
            return "tavily";
        }
        if (!props.getBochaApiKey().isEmpty()) {
            return "bocha";
        }
        if (!props.getBraveApiKey().isEmpty()) {
            return "brave";
        }
        if (!props.getSerperApiKey().isEmpty()) {
            return "serper";
        }
        if (!props.getSearxngUrl().isEmpty()) {
            return "searxng";
        }
        return "fallback";
    }

    public SearchResponse search(String query, int limit) throws IOException {
        String provider = resolveProvider();
        return switch (provider) {
            case "tavily" -> {
                requireKey(props.getTavilyApiKey(), "TAVILY_API_KEY");
                yield new SearchResponse("Tavily", false, tavily(query, limit), "");
            }
            case "bocha" -> {
                requireKey(props.getBochaApiKey(), "BOCHA_API_KEY");
                yield new SearchResponse("博查 Bocha", false, bocha(query, limit), "");
            }
            case "brave" -> {
                requireKey(props.getBraveApiKey(), "BRAVE_SEARCH_API_KEY");
                yield new SearchResponse("Brave Search", false, brave(query, limit), "");
            }
            case "serper" -> {
                requireKey(props.getSerperApiKey(), "SERPER_API_KEY");
                yield new SearchResponse("Serper (Google)", false, serper(query, limit), "");
            }
            case "searxng" -> {
                requireKey(props.getSearxngUrl(), "SEARXNG_URL");
                yield new SearchResponse("SearXNG", false, searxng(query, limit), "");
            }
            case "fallback" -> fallback(query, limit);
            default ->
                    throw new IOException(
                            "未知的搜索引擎配置 search-provider="
                                    + provider
                                    + "，可选 auto/tavily/bocha/brave/serper/searxng/fallback。");
        };
    }

    private static void requireKey(String value, String envName) throws IOException {
        if (value == null || value.isBlank()) {
            throw new IOException("搜索引擎已指定，但未配置 " + envName + "。");
        }
    }

    private JsonNode call(String providerLabel, SsrfSafeHttpClient.HttpResult res)
            throws IOException {
        if (res.status() < 200 || res.status() >= 300) {
            throw new IOException(providerLabel + " 搜索请求失败，HTTP " + res.status() + "。");
        }
        try {
            return MAPPER.readTree(res.body());
        } catch (IOException ex) {
            throw new IOException(providerLabel + " 返回内容不是合法 JSON。");
        }
    }

    private static String json(ObjectNode node) {
        return node.toString();
    }

    private List<SearchHit> tavily(String query, int limit) throws IOException {
        ObjectNode body = MAPPER.createObjectNode();
        body.put("query", query);
        body.put("max_results", limit);
        JsonNode root =
                call(
                        "Tavily",
                        http.postJson(
                                endpoints.tavily() + "/search",
                                json(body),
                                Map.of(
                                        "Authorization",
                                        "Bearer " + props.getTavilyApiKey(),
                                        "Content-Type",
                                        "application/json")));
        List<SearchHit> out = new ArrayList<>();
        for (JsonNode n : root.path("results")) {
            add(out, text(n, "title"), text(n, "url"), text(n, "content"), "Tavily", limit);
        }
        return out;
    }

    private List<SearchHit> bocha(String query, int limit) throws IOException {
        ObjectNode body = MAPPER.createObjectNode();
        body.put("query", query);
        body.put("count", limit);
        body.put("summary", true);
        JsonNode root =
                call(
                        "博查",
                        http.postJson(
                                endpoints.bocha() + "/v1/web-search",
                                json(body),
                                Map.of(
                                        "Authorization",
                                        "Bearer " + props.getBochaApiKey(),
                                        "Content-Type",
                                        "application/json")));
        if (root.has("code") && root.path("code").asInt(200) != 200) {
            throw new IOException("博查 搜索请求失败，业务码 " + root.path("code").asInt() + "。");
        }
        JsonNode data = root.has("data") ? root.path("data") : root;
        List<SearchHit> out = new ArrayList<>();
        for (JsonNode n : data.path("webPages").path("value")) {
            String snippet = text(n, "summary");
            if (snippet.isEmpty()) {
                snippet = text(n, "snippet");
            }
            add(out, text(n, "name"), text(n, "url"), snippet, "博查", limit);
        }
        return out;
    }

    private List<SearchHit> brave(String query, int limit) throws IOException {
        String url = endpoints.brave() + "/res/v1/web/search?q=" + enc(query) + "&count=" + limit;
        JsonNode root =
                call(
                        "Brave",
                        http.get(
                                url,
                                Map.of(
                                        "X-Subscription-Token",
                                        props.getBraveApiKey(),
                                        "Accept",
                                        "application/json")));
        List<SearchHit> out = new ArrayList<>();
        for (JsonNode n : root.path("web").path("results")) {
            add(out, text(n, "title"), text(n, "url"), text(n, "description"), "Brave", limit);
        }
        return out;
    }

    private List<SearchHit> serper(String query, int limit) throws IOException {
        ObjectNode body = MAPPER.createObjectNode();
        body.put("q", query);
        body.put("num", limit);
        JsonNode root =
                call(
                        "Serper",
                        http.postJson(
                                endpoints.serper() + "/search",
                                json(body),
                                Map.of(
                                        "X-API-KEY",
                                        props.getSerperApiKey(),
                                        "Content-Type",
                                        "application/json")));
        List<SearchHit> out = new ArrayList<>();
        for (JsonNode n : root.path("organic")) {
            add(out, text(n, "title"), text(n, "link"), text(n, "snippet"), "Serper", limit);
        }
        return out;
    }

    private List<SearchHit> searxng(String query, int limit) throws IOException {
        String base = props.getSearxngUrl().trim();
        while (base.endsWith("/")) {
            base = base.substring(0, base.length() - 1);
        }
        String url = base + "/search?q=" + enc(query) + "&format=json";
        JsonNode root = call("SearXNG", http.get(url, Map.of("Accept", "application/json")));
        List<SearchHit> out = new ArrayList<>();
        for (JsonNode n : root.path("results")) {
            add(out, text(n, "title"), text(n, "url"), text(n, "content"), "SearXNG", limit);
        }
        return out;
    }

    private SearchResponse fallback(String query, int limit) throws IOException {
        List<SearchHit> out = new ArrayList<>();
        List<String> errors = new ArrayList<>();
        boolean cjk = containsCjk(query);
        List<String[]> wikis = new ArrayList<>();
        if (cjk) {
            wikis.add(new String[] {endpoints.wikipediaZh(), "zh.wikipedia.org", "维基百科(中文)"});
            wikis.add(new String[] {endpoints.wikipediaEn(), "en.wikipedia.org", "Wikipedia(EN)"});
        } else {
            wikis.add(new String[] {endpoints.wikipediaEn(), "en.wikipedia.org", "Wikipedia(EN)"});
        }
        // Reserve at least one slot for GitHub results when more than one result is requested.
        int wikiQuota = limit <= 1 ? 1 : Math.max(1, Math.min(limit - 1, (limit + 1) / 2));
        LinkedHashSet<String> seen = new LinkedHashSet<>();
        for (String[] w : wikis) {
            if (out.size() >= Math.min(limit, wikiQuota)) {
                break;
            }
            try {
                String url =
                        w[0]
                                + "/w/api.php?action=query&list=search&format=json&utf8=1&srlimit="
                                + limit
                                + "&srsearch="
                                + enc(query);
                SsrfSafeHttpClient.HttpResult res =
                        http.get(url, Map.of("Accept", "application/json"));
                if (res.status() != 200) {
                    errors.add(w[2] + " HTTP " + res.status());
                    continue;
                }
                JsonNode root = MAPPER.readTree(res.body());
                if (root.has("error")) {
                    errors.add(w[2] + " 暂时不可用");
                    continue;
                }
                for (JsonNode n : root.path("query").path("search")) {
                    if (out.size() >= Math.min(limit, wikiQuota)) {
                        break;
                    }
                    String title = text(n, "title");
                    if (title.isEmpty()) {
                        continue;
                    }
                    String link =
                            "https://"
                                    + w[1]
                                    + "/wiki/"
                                    + enc(title.replace(' ', '_')).replace("+", "%20");
                    if (!seen.add(link)) {
                        continue;
                    }
                    out.add(new SearchHit(title, link, cleanSnippet(text(n, "snippet")), w[2]));
                }
            } catch (IOException | RuntimeException ex) {
                errors.add(w[2] + " 请求失败");
            }
        }
        try {
            String url =
                    endpoints.github()
                            + "/search/repositories?q="
                            + enc(query)
                            + "&per_page="
                            + limit;
            SsrfSafeHttpClient.HttpResult res =
                    http.get(
                            url,
                            Map.of(
                                    "Accept",
                                    "application/vnd.github+json",
                                    "X-GitHub-Api-Version",
                                    "2022-11-28"));
            if (res.status() == 200) {
                JsonNode root = MAPPER.readTree(res.body());
                for (JsonNode n : root.path("items")) {
                    if (out.size() >= limit) {
                        break;
                    }
                    String link = text(n, "html_url");
                    if (link.isEmpty() || !seen.add(link)) {
                        continue;
                    }
                    String desc = text(n, "description");
                    String stars = n.path("stargazers_count").asText("");
                    String lang = text(n, "language");
                    StringBuilder sn = new StringBuilder(desc);
                    if (!lang.isEmpty()) {
                        sn.append(sn.length() > 0 ? " | " : "").append("语言: ").append(lang);
                    }
                    if (!stars.isEmpty()) {
                        sn.append(sn.length() > 0 ? " | " : "").append("Stars: ").append(stars);
                    }
                    out.add(new SearchHit(text(n, "full_name"), link, sn.toString(), "GitHub"));
                }
            } else {
                errors.add("GitHub HTTP " + res.status());
            }
        } catch (IOException | RuntimeException ex) {
            errors.add("GitHub 请求失败");
        }
        if (out.isEmpty() && errors.size() >= wikis.size() + 1) {
            throw new IOException("免 Key 兜底检索失败：" + String.join("；", errors) + "。");
        }
        String note = FALLBACK_NOTE;
        if (!errors.isEmpty()) {
            note += "（部分来源异常：" + String.join("；", errors) + "）";
        }
        return new SearchResponse("免 Key 公开知识库兜底（Wikipedia + GitHub）", true, out, note);
    }

    private static void add(
            List<SearchHit> out,
            String title,
            String url,
            String snippet,
            String source,
            int limit) {
        if (out.size() >= limit || (title.isEmpty() && url.isEmpty())) {
            return;
        }
        out.add(new SearchHit(cleanSnippet(title), url, cleanSnippet(snippet), source));
    }

    static String cleanSnippet(String s) {
        if (s == null) {
            return "";
        }
        String t = s.replaceAll("<[^>]*>", "");
        t = HtmlContentExtractor.decodeEntities(t);
        return t.replaceAll("\\s+", " ").trim();
    }

    static boolean containsCjk(String s) {
        if (s == null) {
            return false;
        }
        return s.codePoints()
                .anyMatch(
                        cp -> {
                            Character.UnicodeScript sc = Character.UnicodeScript.of(cp);
                            return sc == Character.UnicodeScript.HAN
                                    || sc == Character.UnicodeScript.HIRAGANA
                                    || sc == Character.UnicodeScript.KATAKANA
                                    || sc == Character.UnicodeScript.HANGUL;
                        });
    }

    private static String text(JsonNode n, String field) {
        JsonNode v = n.get(field);
        return v == null || v.isNull() ? "" : v.asText("").trim();
    }

    private static String enc(String s) {
        return URLEncoder.encode(s, StandardCharsets.UTF_8);
    }

    static String lower(String s) {
        return s == null ? "" : s.toLowerCase(Locale.ROOT);
    }
}
