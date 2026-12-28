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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

class SsrfSafeHttpClientTest {

    private HttpServer server;
    private int port;

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        port = server.getAddress().getPort();
        server.start();
    }

    @AfterEach
    void stop() {
        if (server != null) {
            server.stop(0);
        }
    }

    private static SsrfSafeHttpClient production() {
        return new SsrfSafeHttpClient(WebToolsProperties.defaults());
    }

    /** Test client: loopback allowed, and host "public.test" resolves to loopback mock server. */
    private static SsrfSafeHttpClient testClient(WebToolsProperties props) {
        return new SsrfSafeHttpClient(
                props,
                host -> {
                    if (host.equals("public.test") || host.equals("other.test")) {
                        return new InetAddress[] {InetAddress.getByName("127.0.0.1")};
                    }
                    return InetAddress.getAllByName(host);
                },
                true);
    }

    private void respond(
            String path, int status, String contentType, byte[] body, String location) {
        server.createContext(
                path,
                ex -> {
                    if (contentType != null) {
                        ex.getResponseHeaders().add("Content-Type", contentType);
                    }
                    if (location != null) {
                        ex.getResponseHeaders().add("Location", location);
                    }
                    if (status >= 300 && status < 400) {
                        ex.sendResponseHeaders(status, -1);
                    } else {
                        ex.sendResponseHeaders(status, body.length == 0 ? -1 : body.length);
                        try (OutputStream os = ex.getResponseBody()) {
                            os.write(body);
                        }
                    }
                    ex.close();
                });
    }

    @Test
    void blocksInternalLoopbackMetadataAndNonHttpTargets() {
        SsrfSafeHttpClient c = production();
        List<String> blocked =
                List.of(
                        "http://127.0.0.1/",
                        "http://localhost/",
                        "http://10.0.0.1/",
                        "http://172.16.0.1/",
                        "http://192.168.1.1/",
                        "http://169.254.169.254/latest/meta-data/",
                        "http://100.64.0.1/",
                        "http://0.0.0.0/",
                        "http://224.0.0.1/",
                        "http://240.0.0.1/",
                        "http://198.18.0.1/",
                        "http://[::1]/",
                        "http://[::]/",
                        "http://[fc00::1]/",
                        "http://[fe80::1]/",
                        "http://[ff02::1]/",
                        "http://[::ffff:127.0.0.1]/",
                        "http://[::ffff:169.254.169.254]/",
                        "http://[::ffff:10.0.0.1]/",
                        "http://foo.internal/",
                        "http://printer.local/",
                        "file:///etc/passwd",
                        "ftp://example.com/",
                        "http://user:pass@example.com/");
        for (String url : blocked) {
            assertThrows(
                    SsrfSafeHttpClient.SsrfBlockedException.class,
                    () -> c.validateAndResolve(new URI(url)),
                    "should block " + url);
        }
    }

    @Test
    void blocksHostnameWhoseDnsResolvesToPrivateAddress() {
        SsrfSafeHttpClient c =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host -> new InetAddress[] {InetAddress.getByName("10.1.2.3")},
                        false);
        assertThrows(
                SsrfSafeHttpClient.SsrfBlockedException.class,
                () -> c.validateAndResolve(URI.create("https://evil.example/")));
    }

    @Test
    void blocksWhenAnyResolvedAddressIsPrivate() throws Exception {
        SsrfSafeHttpClient c =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host ->
                                new InetAddress[] {
                                    InetAddress.getByName("93.184.216.34"),
                                    InetAddress.getByName("192.168.0.9")
                                },
                        false);
        assertThrows(
                SsrfSafeHttpClient.SsrfBlockedException.class,
                () -> c.validateAndResolve(URI.create("https://mixed.example/")));
    }

    @Test
    void allowsPublicAddress() throws Exception {
        SsrfSafeHttpClient c =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host -> new InetAddress[] {InetAddress.getByName("93.184.216.34")},
                        false);
        assertEquals(
                1, c.validateAndResolve(URI.create("https://example.com/")).addresses().size());
    }

    @Test
    void fakeIpDnsAnswerIsReResolvedViaPublicLookupAndRevalidated() throws Exception {
        // System DNS returns RFC2544 fake-IP; public lookup returns real public address.
        SsrfSafeHttpClient ok =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host -> new InetAddress[] {InetAddress.getByName("198.18.128.23")},
                        false,
                        host -> List.of(InetAddress.getByName("172.66.147.243")));
        assertEquals(
                "172.66.147.243",
                ok.validateAndResolve(URI.create("https://example.com/"))
                        .addresses()
                        .get(0)
                        .getHostAddress());
        // Public lookup returning an internal address is still rejected.
        SsrfSafeHttpClient bad =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host -> new InetAddress[] {InetAddress.getByName("198.18.128.23")},
                        false,
                        host -> List.of(InetAddress.getByName("127.0.0.1")));
        assertThrows(
                SsrfSafeHttpClient.SsrfBlockedException.class,
                () -> bad.validateAndResolve(URI.create("https://example.com/")));
        // Public lookup failure => fail closed.
        SsrfSafeHttpClient fail =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host -> new InetAddress[] {InetAddress.getByName("198.18.128.23")},
                        false,
                        host -> {
                            throw new IOException("offline");
                        });
        assertThrows(
                SsrfSafeHttpClient.SsrfBlockedException.class,
                () -> fail.validateAndResolve(URI.create("https://example.com/")));
    }

    @Test
    void fetchesLocalMockServerWhenLoopbackAllowedForTest() throws Exception {
        respond(
                "/hello",
                200,
                "text/plain; charset=utf-8",
                "hello world".getBytes(StandardCharsets.UTF_8),
                null);
        SsrfSafeHttpClient.HttpResult res =
                testClient(WebToolsProperties.defaults())
                        .get("http://public.test:" + port + "/hello", null);
        assertEquals(200, res.status());
        assertEquals("hello world", new String(res.body(), StandardCharsets.UTF_8));
        assertFalse(res.truncatedByBytes());
    }

    @Test
    void productionClientBlocksLoopbackMockServer() {
        respond("/hello", 200, "text/plain", "x".getBytes(StandardCharsets.UTF_8), null);
        assertThrows(
                SsrfSafeHttpClient.SsrfBlockedException.class,
                () -> production().get("http://127.0.0.1:" + port + "/hello", null));
    }

    @Test
    void blocksRedirectFromPublicHostIntoMetadataOrLoopback() {
        respond("/r1", 302, null, new byte[0], "http://127.0.0.1:" + port + "/secret");
        respond("/r2", 301, null, new byte[0], "http://169.254.169.254/latest/meta-data/");
        respond("/r3", 307, null, new byte[0], "http://[::ffff:10.0.0.1]/");
        respond("/secret", 200, "text/plain", "SECRET".getBytes(StandardCharsets.UTF_8), null);
        SsrfSafeHttpClient c = testClient(WebToolsProperties.defaults());
        // Loopback is allowed in test mode, so use a production-policy client whose resolver maps
        // public.test to the loopback mock but still forbids loopback targets: emulate by checking
        // metadata / mapped targets which are never allowed.
        for (String p : List.of("/r2", "/r3")) {
            assertThrows(
                    SsrfSafeHttpClient.SsrfBlockedException.class,
                    () -> c.get("http://public.test:" + port + p, null),
                    "redirect " + p);
        }
        SsrfSafeHttpClient strict =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host -> new InetAddress[] {InetAddress.getByName("127.0.0.1")},
                        false);
        // strict client cannot even reach the mock (loopback blocked) — validate redirect target
        // instead.
        assertThrows(
                SsrfSafeHttpClient.SsrfBlockedException.class,
                () ->
                        strict.validateAndResolve(
                                URI.create("http://127.0.0.1:" + port + "/secret")));
    }

    @Test
    void blocksRedirectIntoLoopbackWhenLoopbackNotAllowlisted() throws Exception {
        // allowLoopbackForTest only whitelists loopback; simulate redirect to loopback from a
        // client that allows loopback for the first hop only via resolver mapping, then verify
        // production policy rejects the Location by direct validation.
        respond("/r1", 302, null, new byte[0], "http://localhost:" + port + "/secret");
        SsrfSafeHttpClient prod =
                new SsrfSafeHttpClient(
                        WebToolsProperties.defaults(),
                        host -> new InetAddress[] {InetAddress.getByName("93.184.216.34")},
                        false);
        assertThrows(
                SsrfSafeHttpClient.SsrfBlockedException.class,
                () -> prod.validateAndResolve(URI.create("http://localhost:" + port + "/secret")));
    }

    @Test
    void followsRelativeRedirect() throws Exception {
        respond("/go", 302, null, new byte[0], "/dest");
        respond(
                "/dest",
                200,
                "text/html",
                "<html><body>arrived</body></html>".getBytes(StandardCharsets.UTF_8),
                null);
        SsrfSafeHttpClient.HttpResult res =
                testClient(WebToolsProperties.defaults())
                        .get("http://public.test:" + port + "/go", null);
        assertEquals(200, res.status());
        assertEquals(1, res.redirects());
        assertTrue(res.finalUri().getPath().equals("/dest"));
    }

    @Test
    void enforcesMaxRedirects() {
        AtomicInteger hits = new AtomicInteger();
        server.createContext(
                "/loop",
                ex -> {
                    hits.incrementAndGet();
                    ex.getResponseHeaders().add("Location", "/loop");
                    ex.sendResponseHeaders(302, -1);
                    ex.close();
                });
        IOException ex =
                assertThrows(
                        IOException.class,
                        () ->
                                testClient(WebToolsProperties.defaults())
                                        .get("http://public.test:" + port + "/loop", null));
        assertTrue(ex.getMessage().contains("重定向次数超过上限"), ex.getMessage());
        assertEquals(6, hits.get());
    }

    @Test
    void truncatesOversizedBody() throws Exception {
        byte[] big = new byte[3 * 1024 * 1024];
        java.util.Arrays.fill(big, (byte) 'a');
        respond("/big", 200, "text/plain", big, null);
        SsrfSafeHttpClient.HttpResult res =
                testClient(WebToolsProperties.defaults())
                        .get("http://public.test:" + port + "/big", null);
        assertTrue(res.truncatedByBytes());
        assertEquals(1024 * 1024, res.body().length);
    }

    @Test
    void truncatesOversizedChunkedBody() throws Exception {
        server.createContext(
                "/chunked",
                ex -> {
                    ex.getResponseHeaders().add("Content-Type", "text/plain");
                    ex.sendResponseHeaders(200, 0);
                    byte[] chunk = new byte[64 * 1024];
                    java.util.Arrays.fill(chunk, (byte) 'b');
                    try (OutputStream os = ex.getResponseBody()) {
                        for (int i = 0; i < 40; i++) {
                            os.write(chunk);
                        }
                    }
                    ex.close();
                });
        SsrfSafeHttpClient.HttpResult res =
                testClient(WebToolsProperties.defaults())
                        .get("http://public.test:" + port + "/chunked", null);
        assertTrue(res.truncatedByBytes());
        assertEquals(1024 * 1024, res.body().length);
    }

    @Test
    void rejectsBinaryContentTypes() {
        respond("/bin", 200, "application/octet-stream", new byte[] {1, 2, 3}, null);
        respond("/img", 200, "image/png", new byte[] {1, 2, 3}, null);
        respond("/pdf", 200, "application/pdf", new byte[] {1, 2, 3}, null);
        SsrfSafeHttpClient c = testClient(WebToolsProperties.defaults());
        for (String p : List.of("/bin", "/img", "/pdf")) {
            assertThrows(
                    SsrfSafeHttpClient.UnsupportedContentTypeException.class,
                    () -> c.get("http://public.test:" + port + p, null),
                    p);
        }
    }

    @Test
    void postsJson() throws Exception {
        server.createContext(
                "/post",
                ex -> {
                    byte[] in = ex.getRequestBody().readAllBytes();
                    ex.getResponseHeaders().add("Content-Type", "application/json");
                    ex.sendResponseHeaders(200, in.length);
                    try (OutputStream os = ex.getResponseBody()) {
                        os.write(in);
                    }
                    ex.close();
                });
        SsrfSafeHttpClient.HttpResult res =
                testClient(WebToolsProperties.defaults())
                        .postJson("http://public.test:" + port + "/post", "{\"q\":1}", null);
        assertEquals("{\"q\":1}", new String(res.body(), StandardCharsets.UTF_8));
    }
}
