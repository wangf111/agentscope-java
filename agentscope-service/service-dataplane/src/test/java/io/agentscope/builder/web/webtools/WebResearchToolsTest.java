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

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

class WebResearchToolsTest {

    static final String SECRET = "sk-test-secret-do-not-leak-9999";

    private HttpServer server;
    private String base;
    private final List<String> seenAuth = new CopyOnWriteArrayList<>();
    private final List<String> seenPaths = new CopyOnWriteArrayList<>();

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        base = "http://public.test:" + server.getAddress().getPort();
        server.start();
    }

    @AfterEach
    void stop() {
        if (server != null) {
            server.stop(0);
        }
    }

    private SsrfSafeHttpClient testHttp() {
        return new SsrfSafeHttpClient(
                WebToolsProperties.defaults(),
                host -> {
                    if (host.endsWith(".test")) {
                        return new InetAddress[] {InetAddress.getByName("127.0.0.1")};
                    }
                    return InetAddress.getAllByName(host);
                },
                true);
    }

    private WebSearchClient.Endpoints endpoints() {
        return new WebSearchClient.Endpoints(base, base, base, base, base, base, base);
    }

    private WebResearchTools tools(WebToolsProperties props) {
        SsrfSafeHttpClient http = testHttp();
        return new WebResearchTools(props, http, new WebSearchClient(props, http, endpoints()));
    }

    private void route(String path, int status, String contentType, String body) {
        server.createContext(
                path,
                ex -> {
                    seenPaths.add(ex.getRequestURI().toString());
                    String a = ex.getRequestHeaders().getFirst("Authorization");
                    String b = ex.getRequestHeaders().getFirst("X-Subscription-Token");
                    String c = ex.getRequestHeaders().getFirst("X-API-KEY");
                    seenAuth.add(String.valueOf(a) + "|" + b + "|" + c);
                    ex.getRequestBody().readAllBytes();
                    send(ex, status, contentType, body.getBytes(StandardCharsets.UTF_8));
                });
    }

    private static void send(HttpExchange ex, int status, String contentType, byte[] body)
            throws IOException {
        if (contentType != null) {
            ex.getResponseHeaders().add("Content-Type", contentType);
        }
        ex.sendResponseHeaders(status, body.length == 0 ? -1 : body.length);
        try (OutputStream os = ex.getResponseBody()) {
            os.write(body);
        }
        ex.close();
    }

    // ------------------------------------------------------------------ web_fetch

    @Test
    void webFetchHtmlPage() {
        route(
                "/page",
                200,
                "text/html; charset=utf-8",
                "<html><head><title>Hello Page</title><meta name=\"description\" content=\"A"
                        + " demo\"></head><body><script>x()</script><h1>Heading</h1><p>Body text"
                        + " here.</p><a href=\"/next\">Next page</a></body></html>");
        String out = tools(WebToolsProperties.defaults()).webFetch(base + "/page", null);
        assertTrue(out.contains("Hello Page"), out);
        assertTrue(out.contains("A demo"), out);
        assertTrue(out.contains("Body text here."), out);
        assertFalse(out.contains("x()"), out);
        assertTrue(out.contains(base + "/next"), out);
    }

    @Test
    void webFetchJsonPage() {
        route("/data", 200, "application/json", "{\"name\":\"demo\",\"v\":2}");
        String out = tools(WebToolsProperties.defaults()).webFetch(base + "/data", null);
        assertTrue(out.contains("\"name\":\"demo\""), out);
    }

    @Test
    void webFetchTruncatesOversizedPage() {
        route(
                "/big",
                200,
                "text/html",
                "<html><body><p>" + "word ".repeat(5000) + "</p></body></html>");
        String out = tools(WebToolsProperties.defaults()).webFetch(base + "/big", 1000);
        assertTrue(out.contains(HtmlContentExtractor.TRUNCATION_MARKER), out);
        assertTrue(out.contains("已截断"), out);
    }

    @Test
    void webFetchRejectsBinary() {
        route("/bin", 200, "application/octet-stream", "\u0000\u0001binary");
        String out = tools(WebToolsProperties.defaults()).webFetch(base + "/bin", null);
        assertTrue(out.startsWith("web_fetch 失败"), out);
        assertTrue(out.contains("octet-stream"), out);
    }

    @Test
    void webFetchSpaShellHint() {
        route(
                "/spa",
                200,
                "text/html",
                "<html><body><div id=\"app\"></div><script"
                        + " src=\"/bundle.js\"></script></body></html>");
        String out = tools(WebToolsProperties.defaults()).webFetch(base + "/spa", null);
        assertTrue(out.contains("SPA"), out);
    }

    @Test
    void webFetchSsrfRejectedWithProductionClient() {
        WebResearchTools prod = new WebResearchTools(WebToolsProperties.defaults());
        for (String u :
                List.of(
                        "http://127.0.0.1:" + server.getAddress().getPort() + "/",
                        "http://169.254.169.254/latest/meta-data/",
                        "http://10.0.0.1/",
                        "file:///etc/passwd")) {
            String out = prod.webFetch(u, null);
            assertTrue(out.contains("安全策略"), u + " -> " + out);
        }
        String bad = prod.webFetch(null, null);
        assertTrue(bad.contains("不能为空"), bad);
    }

    @Test
    void disabledToolsReturnClosedMessage() {
        WebToolsProperties off =
                new WebToolsProperties(
                        false, 10, 15, 1048576, 5, 8000, 16000, 5, 10, "auto", "", "", "", "", "");
        WebResearchTools t = new WebResearchTools(off);
        assertFalse(t.isEnabled());
        assertTrue(t.webFetch("https://example.com", null).contains("关闭"));
        assertTrue(t.webSearch("x", null).contains("关闭"));
    }

    // ------------------------------------------------------------------ web_search

    @Test
    void searchTavily() {
        route(
                "/search",
                200,
                "application/json",
                "{\"results\":[{\"title\":\"Tavily"
                        + " Hit\",\"url\":\"https://a.example/1\",\"content\":\"snippet t\"}]}");
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("tavily", SECRET, "", "", "", "");
        String out = tools(p).webSearch("hello", 3);
        assertTrue(out.contains("Tavily"), out);
        assertTrue(out.contains("Tavily Hit"), out);
        assertTrue(out.contains("https://a.example/1"), out);
        assertTrue(
                seenAuth.stream().anyMatch(s -> s.startsWith("Bearer " + SECRET)),
                seenAuth.toString());
        assertFalse(out.contains(SECRET), out);
    }

    @Test
    void searchBocha() {
        route(
                "/v1/web-search",
                200,
                "application/json",
                "{\"code\":200,\"data\":{\"webPages\":{\"value\":[{\"name\":\"Bocha"
                        + " Hit\",\"url\":\"https://b.example/2\",\"summary\":\"sum"
                        + " b\",\"snippet\":\"snip\"}]}}}");
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("bocha", "", SECRET, "", "", "");
        String out = tools(p).webSearch("hello", 3);
        assertTrue(out.contains("Bocha Hit"), out);
        assertTrue(out.contains("sum b"), out);
        assertFalse(out.contains(SECRET), out);
    }

    @Test
    void searchBrave() {
        route(
                "/res/v1/web/search",
                200,
                "application/json",
                "{\"web\":{\"results\":[{\"title\":\"Brave"
                    + " <strong>Hit</strong>\",\"url\":\"https://c.example/3\",\"description\":\"desc"
                    + " c\"}]}}");
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("brave", "", "", SECRET, "", "");
        String out = tools(p).webSearch("hello", 3);
        assertTrue(out.contains("Brave Hit"), out);
        assertTrue(out.contains("desc c"), out);
        assertTrue(
                seenAuth.stream().anyMatch(s -> s.contains("|" + SECRET + "|")),
                seenAuth.toString());
        assertFalse(out.contains(SECRET), out);
    }

    @Test
    void searchSerper() {
        route(
                "/search",
                200,
                "application/json",
                "{\"organic\":[{\"title\":\"Serper"
                        + " Hit\",\"link\":\"https://d.example/4\",\"snippet\":\"snip d\"}]}");
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("serper", "", "", "", SECRET, "");
        String out = tools(p).webSearch("hello", 3);
        assertTrue(out.contains("Serper Hit"), out);
        assertTrue(out.contains("https://d.example/4"), out);
        assertTrue(seenAuth.stream().anyMatch(s -> s.endsWith("|" + SECRET)), seenAuth.toString());
        assertFalse(out.contains(SECRET), out);
    }

    @Test
    void searchSearxng() {
        route(
                "/search",
                200,
                "application/json",
                "{\"results\":[{\"title\":\"Searx"
                        + " Hit\",\"url\":\"https://e.example/5\",\"content\":\"content e\"}]}");
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("searxng", "", "", "", "", base);
        String out = tools(p).webSearch("hello", 3);
        assertTrue(out.contains("Searx Hit"), out);
        assertTrue(out.contains("SearXNG"), out);
    }

    @Test
    void searchFallbackWikipediaAndGithub() {
        route(
                "/w/api.php",
                200,
                "application/json",
                "{\"query\":{\"search\":[{\"title\":\"Spring Boot\",\"snippet\":\"<span"
                        + " class=\\\"searchmatch\\\">Spring</span> Boot is a framework\"}]}}");
        route(
                "/search/repositories",
                200,
                "application/json",
                "{\"items\":[{\"full_name\":\"spring-projects/spring-boot\",\"html_url\":\"https://github.com/spring-projects/spring-boot\",\"description\":\"Spring"
                    + " Boot\",\"language\":\"Java\",\"stargazers_count\":70000}]}");
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("fallback", "", "", "", "", "");
        String out = tools(p).webSearch("Spring Boot", 4);
        assertTrue(out.contains("Spring Boot"), out);
        assertTrue(out.contains("https://en.wikipedia.org/wiki/Spring_Boot"), out);
        assertTrue(out.contains("spring-projects/spring-boot"), out);
        assertTrue(out.contains("免 Key 公开知识库兜底引擎（Wikipedia + GitHub）"), out);
        assertTrue(out.contains("TAVILY_API_KEY"), out);
        assertFalse(out.contains("<span"), out);

        String zh = tools(p).webSearch("基因测序", 4);
        assertTrue(zh.contains("维基百科(中文)"), zh);
    }

    @Test
    void autoProviderSelectionOrder() {
        WebToolsProperties d = WebToolsProperties.defaults().withSearch("auto", "", "", "", "", "");
        SsrfSafeHttpClient http = testHttp();
        assertTrue(new WebSearchClient(d, http).resolveProvider().equals("fallback"));
        assertTrue(
                new WebSearchClient(d.withSearch("auto", "", "", "", "", base), http)
                        .resolveProvider()
                        .equals("searxng"));
        assertTrue(
                new WebSearchClient(d.withSearch("auto", "", "", "", "k", base), http)
                        .resolveProvider()
                        .equals("serper"));
        assertTrue(
                new WebSearchClient(d.withSearch("auto", "", "", "k", "k", base), http)
                        .resolveProvider()
                        .equals("brave"));
        assertTrue(
                new WebSearchClient(d.withSearch("auto", "", "k", "k", "k", base), http)
                        .resolveProvider()
                        .equals("bocha"));
        assertTrue(
                new WebSearchClient(d.withSearch("auto", "k", "k", "k", "k", base), http)
                        .resolveProvider()
                        .equals("tavily"));
    }

    @Test
    void noApiKeyLeakageOnProviderErrors() {
        route("/search", 500, "application/json", "{\"error\":\"boom\"}");
        route("/v1/web-search", 401, "application/json", "{}");
        route("/res/v1/web/search", 403, "application/json", "{}");
        for (String provider : List.of("tavily", "serper")) {
            WebToolsProperties p =
                    provider.equals("tavily")
                            ? WebToolsProperties.defaults()
                                    .withSearch(provider, SECRET, "", "", "", "")
                            : WebToolsProperties.defaults()
                                    .withSearch(provider, "", "", "", SECRET, "");
            String out = tools(p).webSearch("hello", 3);
            assertTrue(out.startsWith("web_search 失败"), out);
            assertTrue(out.contains("HTTP 500"), out);
            assertFalse(out.contains(SECRET), out);
        }
        String bocha =
                tools(WebToolsProperties.defaults().withSearch("bocha", "", SECRET, "", "", ""))
                        .webSearch("hello", 3);
        assertFalse(bocha.contains(SECRET), bocha);
        String brave =
                tools(WebToolsProperties.defaults().withSearch("brave", "", "", SECRET, "", ""))
                        .webSearch("hello", 3);
        assertFalse(brave.contains(SECRET), brave);

        // Connection error: point provider at a closed port.
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("tavily", SECRET, "", "", "", "");
        SsrfSafeHttpClient http = testHttp();
        WebSearchClient.Endpoints dead =
                new WebSearchClient.Endpoints(
                        "http://public.test:1", base, base, base, base, base, base);
        String out =
                new WebResearchTools(p, http, new WebSearchClient(p, http, dead)).webSearch("q", 2);
        assertTrue(out.startsWith("web_search 失败"), out);
        assertFalse(out.contains(SECRET), out);

        assertFalse(p.toString().contains(SECRET), p.toString());
    }

    @Test
    void searchLimitIsClampedAndQueryRequired() {
        route("/search/repositories", 200, "application/json", "{\"items\":[]}");
        route("/w/api.php", 200, "application/json", "{\"query\":{\"search\":[]}}");
        WebToolsProperties p =
                WebToolsProperties.defaults().withSearch("fallback", "", "", "", "", "");
        String out = tools(p).webSearch("nothing-here", 999);
        assertTrue(out.contains("未找到相关结果"), out);
        assertTrue(
                seenPaths.stream().anyMatch(s -> s.contains("per_page=10")), seenPaths.toString());
        assertTrue(tools(p).webSearch("  ", 3).contains("不能为空"));
    }
}
