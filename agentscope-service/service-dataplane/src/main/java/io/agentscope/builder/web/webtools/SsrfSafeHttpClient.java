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
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.Inet4Address;
import java.net.Inet6Address;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.URI;
import java.net.URISyntaxException;
import java.net.UnknownHostException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.zip.GZIPInputStream;
import java.util.zip.InflaterInputStream;
import javax.net.ssl.SNIHostName;
import javax.net.ssl.SSLParameters;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;

/**
 * Minimal HTTP/1.1 client with strict SSRF protection, built on pure JDK APIs.
 *
 * <p>Every hop (including each redirect) is validated: scheme must be http/https, no user-info,
 * no local host names, and <b>every</b> resolved address must be a public unicast address. The TCP
 * connection is then opened directly to one of the validated addresses (DNS pinning), so a DNS
 * rebinding answer between validation and connect cannot redirect the socket to an internal host.
 * TLS still uses the original host name for SNI and certificate hostname verification.
 *
 * <p>Some sandboxed / egress-tunnel environments resolve every public name into the RFC 2544
 * benchmarking range {@code 198.18.0.0/15} (fake-IP DNS). That range stays blocked as a connection
 * target; instead, when (and only when) <i>all</i> system-resolved addresses are in {@code
 * 198.18.0.0/15}, the real public addresses are looked up through DNS-over-HTTPS and validated
 * again. If that lookup fails, the request is rejected (fail closed).
 */
public final class SsrfSafeHttpClient {

    /** Resolves a host name to addresses. */
    @FunctionalInterface
    public interface DnsResolver {
        InetAddress[] resolve(String host) throws UnknownHostException;
    }

    /** Looks up the real public addresses of a host whose system answer is a fake-IP. */
    @FunctionalInterface
    interface PublicDnsLookup {
        List<InetAddress> lookup(String host) throws IOException;
    }

    /** Raised when a URL is rejected by the SSRF policy. */
    public static final class SsrfBlockedException extends IOException {
        public SsrfBlockedException(String message) {
            super(message);
        }
    }

    /** Raised when the response content type is not textual. */
    public static final class UnsupportedContentTypeException extends IOException {
        public UnsupportedContentTypeException(String message) {
            super(message);
        }
    }

    /** Final response after following redirects. */
    public record HttpResult(
            int status,
            URI finalUri,
            String contentType,
            byte[] body,
            boolean truncatedByBytes,
            int redirects) {}

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final int MAX_HEADER_BYTES = 64 * 1024;
    private static final String USER_AGENT =
            "Mozilla/5.0 (compatible; AgentScopeBotWebTools/1.0; +intranet)";

    private final WebToolsProperties props;
    private final DnsResolver resolver;
    private final boolean allowLoopbackForTest;
    private final PublicDnsLookup publicDns;

    public SsrfSafeHttpClient(WebToolsProperties props) {
        this(props, InetAddress::getAllByName, false, SsrfSafeHttpClient::dohLookup);
    }

    SsrfSafeHttpClient(
            WebToolsProperties props, DnsResolver resolver, boolean allowLoopbackForTest) {
        this(props, resolver, allowLoopbackForTest, SsrfSafeHttpClient::dohLookup);
    }

    SsrfSafeHttpClient(
            WebToolsProperties props,
            DnsResolver resolver,
            boolean allowLoopbackForTest,
            PublicDnsLookup publicDns) {
        this.props = props == null ? WebToolsProperties.defaults() : props;
        this.resolver = resolver == null ? InetAddress::getAllByName : resolver;
        this.allowLoopbackForTest = allowLoopbackForTest;
        this.publicDns = publicDns;
    }

    public HttpResult get(String url, Map<String, String> headers) throws IOException {
        return execute("GET", url, null, headers, true);
    }

    public HttpResult postJson(String url, String jsonBody, Map<String, String> headers)
            throws IOException {
        return execute("POST", url, jsonBody == null ? "" : jsonBody, headers, true);
    }

    /** Like {@link #get} but returns binary/any content type (not used by tools). */
    HttpResult execute(
            String method,
            String url,
            String body,
            Map<String, String> headers,
            boolean textualOnly)
            throws IOException {
        URI current = parse(url);
        String currentMethod = method;
        String currentBody = body;
        Map<String, String> currentHeaders =
                headers == null ? new LinkedHashMap<>() : new LinkedHashMap<>(headers);
        int redirects = 0;
        while (true) {
            ResolvedTarget target = validateAndResolve(current);
            RawResponse resp = send(target, currentMethod, currentBody, currentHeaders);
            int status = resp.status;
            String location = resp.headers.get("location");
            if (isRedirect(status) && location != null && !location.isBlank()) {
                if (redirects >= props.getMaxRedirects()) {
                    throw new IOException("重定向次数超过上限（" + props.getMaxRedirects() + "），已停止访问。");
                }
                URI next;
                try {
                    next = current.resolve(new URI(location.trim()));
                } catch (URISyntaxException | IllegalArgumentException ex) {
                    throw new IOException("重定向地址无效。");
                }
                if (!sameOrigin(current, next)) {
                    currentHeaders = stripSensitive(currentHeaders);
                }
                if (status == 303
                        || ((status == 301 || status == 302) && "POST".equals(currentMethod))) {
                    currentMethod = "GET";
                    currentBody = null;
                }
                current = next;
                redirects++;
                continue;
            }
            String contentType = resp.headers.get("content-type");
            if (textualOnly && !isTextualContentType(contentType)) {
                throw new UnsupportedContentTypeException(
                        "目标内容类型为 " + safeContentType(contentType) + "，不是可读取的文本/网页内容（已拒绝二进制内容）。");
            }
            byte[] decoded = decodeContentEncoding(resp);
            boolean truncated = resp.truncated;
            if (decoded.length > props.getMaxBodyBytes()) {
                byte[] cut = new byte[props.getMaxBodyBytes()];
                System.arraycopy(decoded, 0, cut, 0, cut.length);
                decoded = cut;
                truncated = true;
            }
            return new HttpResult(status, current, contentType, decoded, truncated, redirects);
        }
    }

    private static boolean isRedirect(int status) {
        return status == 301 || status == 302 || status == 303 || status == 307 || status == 308;
    }

    private static boolean sameOrigin(URI a, URI b) {
        return a.getScheme() != null
                && a.getScheme().equalsIgnoreCase(b.getScheme())
                && a.getHost() != null
                && a.getHost().equalsIgnoreCase(b.getHost())
                && effectivePort(a) == effectivePort(b);
    }

    private static int effectivePort(URI u) {
        if (u.getPort() != -1) {
            return u.getPort();
        }
        return "https".equalsIgnoreCase(u.getScheme()) ? 443 : 80;
    }

    private static Map<String, String> stripSensitive(Map<String, String> headers) {
        Map<String, String> out = new LinkedHashMap<>();
        for (Map.Entry<String, String> e : headers.entrySet()) {
            String k = e.getKey().toLowerCase(Locale.ROOT);
            if (k.equals("authorization")
                    || k.equals("cookie")
                    || k.equals("x-api-key")
                    || k.equals("x-subscription-token")) {
                continue;
            }
            out.put(e.getKey(), e.getValue());
        }
        return out;
    }

    static String safeContentType(String contentType) {
        if (contentType == null || contentType.isBlank()) {
            return "(未声明)";
        }
        String t = contentType.split(";")[0].trim();
        return t.length() > 80 ? t.substring(0, 80) : t;
    }

    static boolean isTextualContentType(String contentType) {
        if (contentType == null || contentType.isBlank()) {
            return true;
        }
        String t = contentType.split(";")[0].trim().toLowerCase(Locale.ROOT);
        if (t.startsWith("text/")) {
            return true;
        }
        if (t.equals("application/json")
                || t.equals("application/xml")
                || t.equals("application/xhtml+xml")
                || t.equals("application/rss+xml")
                || t.equals("application/atom+xml")
                || t.equals("application/ld+json")) {
            return true;
        }
        return t.endsWith("+json") || t.endsWith("+xml");
    }

    static URI parse(String url) throws SsrfBlockedException {
        if (url == null || url.isBlank()) {
            throw new SsrfBlockedException("URL 不能为空。");
        }
        try {
            return new URI(url.trim());
        } catch (URISyntaxException ex) {
            throw new SsrfBlockedException("URL 格式无效。");
        }
    }

    record ResolvedTarget(
            URI uri, String host, int port, boolean tls, List<InetAddress> addresses) {}

    /** Validates scheme/host and resolves + checks every address. */
    ResolvedTarget validateAndResolve(URI uri) throws IOException {
        if (uri == null) {
            throw new SsrfBlockedException("URL 不能为空。");
        }
        String scheme = uri.getScheme();
        if (scheme == null) {
            throw new SsrfBlockedException("URL 必须包含 http:// 或 https:// 协议。");
        }
        scheme = scheme.toLowerCase(Locale.ROOT);
        if (!scheme.equals("http") && !scheme.equals("https")) {
            throw new SsrfBlockedException("安全策略拒绝：仅允许 http/https 协议，收到 " + scheme + "。");
        }
        if (uri.getRawUserInfo() != null) {
            throw new SsrfBlockedException("安全策略拒绝：URL 不允许携带用户名/密码信息。");
        }
        String host = uri.getHost();
        if (host == null || host.isBlank()) {
            // URI.getHost() is null for some non-LDH hosts; reject rather than guess.
            throw new SsrfBlockedException("安全策略拒绝：URL 缺少合法主机名。");
        }
        if (host.startsWith("[") && host.endsWith("]")) {
            host = host.substring(1, host.length() - 1);
        }
        String lowerHost = host.toLowerCase(Locale.ROOT);
        if (lowerHost.endsWith(".")) {
            lowerHost = lowerHost.substring(0, lowerHost.length() - 1);
        }
        boolean localName =
                lowerHost.equals("localhost")
                        || lowerHost.endsWith(".localhost")
                        || lowerHost.endsWith(".local")
                        || lowerHost.endsWith(".internal");
        if (localName && !allowLoopbackForTest) {
            throw new SsrfBlockedException("安全策略拒绝：禁止访问本机或内网主机名 " + host + "。");
        }
        InetAddress[] resolved;
        try {
            resolved = resolver.resolve(host);
        } catch (UnknownHostException ex) {
            throw new IOException("无法解析主机名 " + host + "。");
        }
        if (resolved == null || resolved.length == 0) {
            throw new IOException("无法解析主机名 " + host + "。");
        }
        List<InetAddress> addresses = new ArrayList<>(List.of(resolved));
        if (!allowLoopbackForTest && allBenchmarkFakeIp(addresses)) {
            List<InetAddress> real;
            try {
                real = publicDns == null ? List.of() : publicDns.lookup(lowerHost);
            } catch (IOException ex) {
                real = List.of();
            }
            if (real == null || real.isEmpty()) {
                throw new SsrfBlockedException(
                        "安全策略拒绝：主机 " + host + " 解析到保留网段 198.18.0.0/15，且无法确认其公网地址。");
            }
            addresses = new ArrayList<>(real);
        }
        for (InetAddress addr : addresses) {
            String reason = blockedReason(addr);
            if (reason != null) {
                throw new SsrfBlockedException(
                        "安全策略拒绝：主机 " + host + " 解析到" + reason + "地址，禁止访问内网/本机/元数据地址。");
            }
        }
        boolean tls = scheme.equals("https");
        int port = uri.getPort() != -1 ? uri.getPort() : (tls ? 443 : 80);
        return new ResolvedTarget(uri, host, port, tls, addresses);
    }

    private static boolean allBenchmarkFakeIp(List<InetAddress> addresses) {
        for (InetAddress a : addresses) {
            if (!(a instanceof Inet4Address)) {
                return false;
            }
            byte[] b = a.getAddress();
            if (!inRange(b, 198, 18, 15)) {
                return false;
            }
        }
        return true;
    }

    /** Returns a human reason if the address is not a public unicast address, else null. */
    String blockedReason(InetAddress addr) {
        if (addr == null) {
            return "无效";
        }
        if (addr instanceof Inet6Address v6) {
            byte[] b = v6.getAddress();
            InetAddress embedded = embeddedIpv4(b);
            if (embedded != null) {
                String r = blockedIpv4(embedded.getAddress(), embedded);
                if (r != null) {
                    return r;
                }
                // Embedded public IPv4: still apply generic IPv6 checks below only if mapped form
                // was converted by Java; continue with IPv6 checks which are harmless.
            }
            if (v6.isAnyLocalAddress()) {
                return "未指定";
            }
            if (v6.isLoopbackAddress()) {
                return allowLoopbackForTest ? null : "环回";
            }
            if (v6.isLinkLocalAddress()) {
                return "链路本地";
            }
            if (v6.isSiteLocalAddress()) {
                return "内网";
            }
            if (v6.isMulticastAddress()) {
                return "多播";
            }
            int first = b[0] & 0xff;
            if ((first & 0xfe) == 0xfc) {
                return "内网唯一本地";
            }
            if (first == 0xff) {
                return "多播";
            }
            if (first == 0xfe && ((b[1] & 0xc0) == 0x80)) {
                return "链路本地";
            }
            // Discard-only 100::/64 and documentation 2001:db8::/32 are not routable public hosts.
            if (isPrefix(b, new int[] {0x01, 0x00}, 64) && allZero(b, 2, 8)) {
                return "保留";
            }
            return null;
        }
        return blockedIpv4(addr.getAddress(), addr);
    }

    private String blockedIpv4(byte[] b, InetAddress addr) {
        boolean loopback = (b[0] & 0xff) == 127;
        if (loopback || addr.isLoopbackAddress()) {
            return allowLoopbackForTest ? null : "环回";
        }
        if (allowLoopbackForTest && addr.isLoopbackAddress()) {
            return null;
        }
        int a0 = b[0] & 0xff;
        int a1 = b[1] & 0xff;
        if (a0 == 0) {
            return "未指定/保留";
        }
        if (a0 == 10) {
            return "内网";
        }
        if (a0 == 100 && a1 >= 64 && a1 <= 127) {
            return "运营商级 NAT";
        }
        if (a0 == 169 && a1 == 254) {
            return "链路本地/云元数据";
        }
        if (a0 == 172 && a1 >= 16 && a1 <= 31) {
            return "内网";
        }
        if (a0 == 192 && a1 == 168) {
            return "内网";
        }
        if (a0 == 192 && a1 == 0 && (b[2] & 0xff) == 0) {
            return "保留";
        }
        if (a0 == 198 && (a1 == 18 || a1 == 19)) {
            return "基准测试保留";
        }
        if (a0 >= 224 && a0 <= 239) {
            return "多播";
        }
        if (a0 >= 240) {
            return "保留/广播";
        }
        if (addr.isAnyLocalAddress()
                || addr.isLinkLocalAddress()
                || addr.isSiteLocalAddress()
                || addr.isMulticastAddress()) {
            return "非公网";
        }
        return null;
    }

    /** Extracts embedded IPv4 from mapped, compatible, NAT64 or 6to4 IPv6 addresses. */
    static InetAddress embeddedIpv4(byte[] b) {
        if (b.length != 16) {
            return null;
        }
        boolean first10Zero = true;
        for (int i = 0; i < 10; i++) {
            if (b[i] != 0) {
                first10Zero = false;
                break;
            }
        }
        byte[] v4 = null;
        if (first10Zero && (b[10] & 0xff) == 0xff && (b[11] & 0xff) == 0xff) {
            v4 = new byte[] {b[12], b[13], b[14], b[15]}; // ::ffff:a.b.c.d
        } else if (first10Zero && b[10] == 0 && b[11] == 0) {
            boolean allZero = true;
            for (int i = 0; i < 16; i++) {
                if (b[i] != 0) {
                    allZero = false;
                }
            }
            boolean loop = true;
            for (int i = 0; i < 15; i++) {
                if (b[i] != 0) {
                    loop = false;
                }
            }
            if (!allZero && !(loop && b[15] == 1)) {
                v4 = new byte[] {b[12], b[13], b[14], b[15]}; // ::a.b.c.d (deprecated)
            }
        } else if ((b[0] & 0xff) == 0x00
                && (b[1] & 0xff) == 0x64
                && (b[2] & 0xff) == 0xff
                && (b[3] & 0xff) == 0x9b) {
            boolean zeros = true;
            for (int i = 4; i < 12; i++) {
                if (b[i] != 0) {
                    zeros = false;
                }
            }
            if (zeros) {
                v4 = new byte[] {b[12], b[13], b[14], b[15]}; // 64:ff9b::/96
            }
        } else if ((b[0] & 0xff) == 0x20 && (b[1] & 0xff) == 0x02) {
            v4 = new byte[] {b[2], b[3], b[4], b[5]}; // 2002::/16 6to4
        }
        if (v4 == null) {
            return null;
        }
        try {
            return InetAddress.getByAddress(v4);
        } catch (UnknownHostException ex) {
            return null;
        }
    }

    private static boolean inRange(byte[] b, int first, int secondStart, int prefixIgnored) {
        return (b[0] & 0xff) == first
                && ((b[1] & 0xff) == secondStart || (b[1] & 0xff) == secondStart + 1);
    }

    private static boolean allZero(byte[] b, int from, int to) {
        for (int i = from; i < to; i++) {
            if (b[i] != 0) {
                return false;
            }
        }
        return true;
    }

    private static boolean isPrefix(byte[] b, int[] prefix, int bits) {
        return (b[0] & 0xff) == prefix[0] && (b[1] & 0xff) == prefix[1];
    }

    // ---------------------------------------------------------------- DNS over HTTPS

    static List<InetAddress> dohLookup(String host) throws IOException {
        List<InetAddress> out = new ArrayList<>();
        for (String type : List.of("A", "AAAA")) {
            try {
                out.addAll(dohQuery(host, type));
            } catch (IOException ex) {
                if (type.equals("A")) {
                    throw ex;
                }
            }
        }
        return out;
    }

    private static List<InetAddress> dohQuery(String host, String type) throws IOException {
        String url =
                "https://cloudflare-dns.com/dns-query?name="
                        + java.net.URLEncoder.encode(host, StandardCharsets.UTF_8)
                        + "&type="
                        + type;
        java.net.HttpURLConnection conn =
                (java.net.HttpURLConnection) URI.create(url).toURL().openConnection();
        conn.setConnectTimeout(5000);
        conn.setReadTimeout(5000);
        conn.setInstanceFollowRedirects(false);
        conn.setRequestProperty("Accept", "application/dns-json");
        try {
            if (conn.getResponseCode() != 200) {
                throw new IOException("DoH status " + conn.getResponseCode());
            }
            byte[] data;
            try (InputStream in = conn.getInputStream()) {
                data = in.readNBytes(64 * 1024);
            }
            JsonNode root = MAPPER.readTree(data);
            List<InetAddress> out = new ArrayList<>();
            JsonNode answers = root.get("Answer");
            if (answers != null && answers.isArray()) {
                for (JsonNode a : answers) {
                    int t = a.path("type").asInt();
                    if (t == 1 || t == 28) {
                        String ip = a.path("data").asText("");
                        if (!ip.isBlank() && ip.matches("[0-9a-fA-F:.]+")) {
                            out.add(InetAddress.getByName(ip));
                        }
                    }
                }
            }
            return out;
        } finally {
            conn.disconnect();
        }
    }

    // ---------------------------------------------------------------- transport

    private static final class RawResponse {
        int status;
        Map<String, String> headers = new LinkedHashMap<>();
        byte[] body = new byte[0];
        boolean truncated;
    }

    private RawResponse send(
            ResolvedTarget target, String method, String body, Map<String, String> headers)
            throws IOException {
        IOException last = null;
        for (InetAddress addr : target.addresses()) {
            try {
                return sendTo(target, addr, method, body, headers);
            } catch (IOException ex) {
                last = ex;
            }
        }
        throw last == null ? new IOException("连接失败。") : last;
    }

    private RawResponse sendTo(
            ResolvedTarget target,
            InetAddress addr,
            String method,
            String body,
            Map<String, String> headers)
            throws IOException {
        int connectMs = props.getConnectTimeoutSeconds() * 1000;
        int readMs = props.getReadTimeoutSeconds() * 1000;
        Socket plain = new Socket();
        Socket socket = plain;
        try {
            plain.connect(new InetSocketAddress(addr, target.port()), connectMs);
            plain.setSoTimeout(readMs);
            if (target.tls()) {
                SSLSocketFactory factory = (SSLSocketFactory) SSLSocketFactory.getDefault();
                SSLSocket ssl =
                        (SSLSocket) factory.createSocket(plain, target.host(), target.port(), true);
                SSLParameters params = ssl.getSSLParameters();
                params.setEndpointIdentificationAlgorithm("HTTPS");
                if (!isIpLiteral(target.host())) {
                    try {
                        params.setServerNames(List.of(new SNIHostName(target.host())));
                    } catch (IllegalArgumentException ignored) {
                        // non-ASCII host; leave default SNI
                    }
                }
                ssl.setSSLParameters(params);
                ssl.setSoTimeout(readMs);
                ssl.startHandshake();
                socket = ssl;
            }
            writeRequest(socket.getOutputStream(), target, method, body, headers);
            return readResponse(socket.getInputStream(), "HEAD".equals(method));
        } finally {
            try {
                socket.close();
            } catch (IOException ignored) {
                // ignore
            }
            try {
                plain.close();
            } catch (IOException ignored) {
                // ignore
            }
        }
    }

    private static boolean isIpLiteral(String host) {
        return host.indexOf(':') >= 0 || host.matches("[0-9.]+");
    }

    private static void writeRequest(
            OutputStream out,
            ResolvedTarget target,
            String method,
            String body,
            Map<String, String> headers)
            throws IOException {
        URI uri = target.uri();
        String path = uri.getRawPath();
        if (path == null || path.isEmpty()) {
            path = "/";
        }
        if (uri.getRawQuery() != null) {
            path += "?" + uri.getRawQuery();
        }
        String hostHeader =
                target.host().indexOf(':') >= 0 ? "[" + target.host() + "]" : target.host();
        int defaultPort = target.tls() ? 443 : 80;
        if (target.port() != defaultPort) {
            hostHeader += ":" + target.port();
        }
        StringBuilder sb = new StringBuilder();
        sb.append(method).append(' ').append(path).append(" HTTP/1.1\r\n");
        sb.append("Host: ").append(hostHeader).append("\r\n");
        sb.append("User-Agent: ").append(USER_AGENT).append("\r\n");
        sb.append(
                "Accept:"
                    + " text/html,application/xhtml+xml,application/json,application/xml;q=0.9,text/plain;q=0.8,*/*;q=0.5\r\n");
        sb.append("Accept-Encoding: gzip, deflate\r\n");
        sb.append("Accept-Language: zh-CN,zh;q=0.9,en;q=0.8\r\n");
        sb.append("Connection: close\r\n");
        for (Map.Entry<String, String> e : headers.entrySet()) {
            String k = e.getKey();
            String v = e.getValue();
            if (k == null || v == null || k.matches(".*[\\r\\n:].*") || v.matches(".*[\\r\\n].*")) {
                continue;
            }
            String lk = k.toLowerCase(Locale.ROOT);
            if (lk.equals("host") || lk.equals("connection") || lk.equals("content-length")) {
                continue;
            }
            sb.append(k).append(": ").append(v).append("\r\n");
        }
        byte[] payload = null;
        if ("POST".equals(method)) {
            payload = (body == null ? "" : body).getBytes(StandardCharsets.UTF_8);
            boolean hasCt =
                    headers.keySet().stream().anyMatch(k -> k.equalsIgnoreCase("content-type"));
            if (!hasCt) {
                sb.append("Content-Type: application/json\r\n");
            }
            sb.append("Content-Length: ").append(payload.length).append("\r\n");
        }
        sb.append("\r\n");
        out.write(sb.toString().getBytes(StandardCharsets.ISO_8859_1));
        if (payload != null) {
            out.write(payload);
        }
        out.flush();
    }

    private RawResponse readResponse(InputStream in, boolean headOnly) throws IOException {
        RawResponse resp = new RawResponse();
        String statusLine = readLine(in, MAX_HEADER_BYTES);
        if (statusLine == null || !statusLine.startsWith("HTTP/")) {
            throw new IOException("目标返回了无效的 HTTP 响应。");
        }
        String[] parts = statusLine.split(" ", 3);
        if (parts.length < 2) {
            throw new IOException("目标返回了无效的 HTTP 状态行。");
        }
        try {
            resp.status = Integer.parseInt(parts[1].trim());
        } catch (NumberFormatException ex) {
            throw new IOException("目标返回了无效的 HTTP 状态码。");
        }
        int headerBytes = statusLine.length();
        while (true) {
            String line = readLine(in, MAX_HEADER_BYTES);
            if (line == null || line.isEmpty()) {
                break;
            }
            headerBytes += line.length();
            if (headerBytes > MAX_HEADER_BYTES) {
                throw new IOException("响应头过大。");
            }
            int colon = line.indexOf(':');
            if (colon <= 0) {
                continue;
            }
            String name = line.substring(0, colon).trim().toLowerCase(Locale.ROOT);
            String value = line.substring(colon + 1).trim();
            resp.headers.merge(name, value, (a, b) -> a + ", " + b);
        }
        if (headOnly || resp.status == 204 || resp.status == 304 || isRedirect(resp.status)) {
            // Redirect bodies are irrelevant; do not spend budget on them.
            if (!isRedirect(resp.status)) {
                return resp;
            }
        }
        int cap = props.getMaxBodyBytes();
        String te = resp.headers.getOrDefault("transfer-encoding", "").toLowerCase(Locale.ROOT);
        if (te.contains("chunked")) {
            readChunked(in, resp, cap);
        } else {
            String cl = resp.headers.get("content-length");
            long limit = cap + 1L;
            if (cl != null) {
                try {
                    limit = Math.min(limit, Long.parseLong(cl.trim()));
                } catch (NumberFormatException ignored) {
                    // fall back to read-until-close
                }
            }
            ByteArrayOutputStream buf = new ByteArrayOutputStream();
            byte[] tmp = new byte[8192];
            long remaining = limit;
            while (remaining > 0) {
                int n = in.read(tmp, 0, (int) Math.min(tmp.length, remaining));
                if (n < 0) {
                    break;
                }
                buf.write(tmp, 0, n);
                remaining -= n;
            }
            resp.body = buf.toByteArray();
            if (resp.body.length > cap) {
                resp.body = java.util.Arrays.copyOf(resp.body, cap);
                resp.truncated = true;
            }
        }
        return resp;
    }

    private static void readChunked(InputStream in, RawResponse resp, int cap) throws IOException {
        ByteArrayOutputStream buf = new ByteArrayOutputStream();
        while (true) {
            String sizeLine = readLine(in, 1024);
            if (sizeLine == null) {
                break;
            }
            int semi = sizeLine.indexOf(';');
            String hex = (semi >= 0 ? sizeLine.substring(0, semi) : sizeLine).trim();
            long size;
            try {
                size = Long.parseLong(hex, 16);
            } catch (NumberFormatException ex) {
                throw new IOException("分块传输编码无效。");
            }
            if (size == 0) {
                break;
            }
            long toRead = size;
            byte[] tmp = new byte[8192];
            while (toRead > 0) {
                int want = (int) Math.min(tmp.length, toRead);
                int n = in.read(tmp, 0, want);
                if (n < 0) {
                    toRead = 0;
                    break;
                }
                toRead -= n;
                int room = cap + 1 - buf.size();
                if (room > 0) {
                    buf.write(tmp, 0, Math.min(n, room));
                }
                if (buf.size() > cap) {
                    resp.body = java.util.Arrays.copyOf(buf.toByteArray(), cap);
                    resp.truncated = true;
                    return;
                }
            }
            readLine(in, 16); // CRLF after chunk
        }
        resp.body = buf.toByteArray();
    }

    private static String readLine(InputStream in, int max) throws IOException {
        ByteArrayOutputStream buf = new ByteArrayOutputStream();
        int prev = -1;
        while (true) {
            int c = in.read();
            if (c < 0) {
                return buf.size() == 0 && prev == -1
                        ? null
                        : buf.toString(StandardCharsets.ISO_8859_1);
            }
            if (c == '\n') {
                byte[] bytes = buf.toByteArray();
                int len = bytes.length;
                if (len > 0 && bytes[len - 1] == '\r') {
                    len--;
                }
                return new String(bytes, 0, len, StandardCharsets.ISO_8859_1);
            }
            buf.write(c);
            prev = c;
            if (buf.size() > max) {
                throw new IOException("响应行过长。");
            }
        }
    }

    private byte[] decodeContentEncoding(RawResponse resp) throws IOException {
        String enc =
                resp.headers.getOrDefault("content-encoding", "").trim().toLowerCase(Locale.ROOT);
        if (enc.isEmpty() || enc.equals("identity")) {
            return resp.body;
        }
        int cap = props.getMaxBodyBytes();
        InputStream decoded;
        if (enc.equals("gzip") || enc.equals("x-gzip")) {
            decoded = new GZIPInputStream(new ByteArrayInputStream(resp.body));
        } else if (enc.equals("deflate")) {
            decoded = new InflaterInputStream(new ByteArrayInputStream(resp.body));
        } else {
            return resp.body;
        }
        try (InputStream in = decoded) {
            byte[] data = in.readNBytes(cap + 1);
            if (data.length > cap) {
                resp.truncated = true;
            }
            return data;
        } catch (IOException ex) {
            if (resp.truncated) {
                return resp.body; // truncated compressed stream; return raw bytes best-effort
            }
            throw new IOException("响应解压失败。");
        }
    }
}
