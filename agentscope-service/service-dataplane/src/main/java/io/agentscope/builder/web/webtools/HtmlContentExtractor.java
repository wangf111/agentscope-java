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

import java.net.URI;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Pure JDK HTML/text content extraction for {@code web_fetch} (no third-party HTML library). */
public final class HtmlContentExtractor {

    public static final String TRUNCATION_MARKER = "...(已截断)";
    public static final String SPA_HINT =
            "提示：该页面正文很少且包含前端脚本/挂载节点，可能是需要浏览器执行 JavaScript 才能渲染的单页应用（SPA），以上内容可能不完整。";

    private static final int CI = Pattern.CASE_INSENSITIVE | Pattern.DOTALL;

    private static final Pattern META_CHARSET =
            Pattern.compile(
                    "<meta[^>]+charset\\s*=\\s*[\"']?\\s*([a-zA-Z0-9_\\-:.]+)",
                    Pattern.CASE_INSENSITIVE);
    private static final Pattern TITLE = Pattern.compile("<title[^>]*>(.*?)</title\\s*>", CI);
    private static final Pattern META_TAG = Pattern.compile("<meta\\b[^>]*>", CI);
    private static final Pattern ATTR =
            Pattern.compile(
                    "([a-zA-Z_:][a-zA-Z0-9_:\\-]*)\\s*=\\s*(\"([^\"]*)\"|'([^']*)'|([^\\s\"'>]+))");
    private static final Pattern NOISE =
            Pattern.compile(
                    "<(script|style|noscript|svg|iframe|template)\\b[^>]*>.*?</\\1\\s*>"
                            + "|<(script|style|noscript|svg|iframe|template)\\b[^>]*/?>",
                    CI);
    private static final Pattern COMMENT = Pattern.compile("<!--.*?-->", Pattern.DOTALL);
    private static final Pattern MAIN = Pattern.compile("<main\\b[^>]*>(.*?)</main\\s*>", CI);
    private static final Pattern ARTICLE =
            Pattern.compile("<article\\b[^>]*>(.*?)</article\\s*>", CI);
    private static final Pattern BODY = Pattern.compile("<body\\b[^>]*>(.*?)</body\\s*>", CI);
    private static final Pattern ANCHOR = Pattern.compile("<a\\b([^>]*)>(.*?)</a\\s*>", CI);
    private static final Pattern BLOCK_BREAK =
            Pattern.compile(
                    "</?(p|div|br|tr|li|ul|ol|h[1-6]|section|article|blockquote|pre|table|header|footer|main|dl|dt|dd|hr)\\b[^>]*>",
                    CI);
    private static final Pattern TAG =
            Pattern.compile("<\\/?[a-zA-Z!](?:[^>\"\']|\"[^\"]*\"|'[^']*')*>", CI);
    private static final Pattern ENTITY =
            Pattern.compile("&(#[xX][0-9a-fA-F]+|#[0-9]+|[a-zA-Z][a-zA-Z0-9]{1,31});?");
    private static final Pattern CHROME =
            Pattern.compile("<(nav|header|footer|aside)\\b[^>]*>(.*?)</\\1\\s*>", CI);
    private static final Pattern SCRIPT_OPEN =
            Pattern.compile("<script\\b", Pattern.CASE_INSENSITIVE);
    private static final Pattern MOUNT =
            Pattern.compile("<div\\b[^>]*\\bid\\s*=\\s*[\"']?(root|app|__next|__nuxt)\\b", CI);
    private static final Pattern LOOKS_HTML =
            Pattern.compile("<!doctype\\s+html|<html\\b|<body\\b|<head\\b|<div\\b|<p\\b", CI);

    private static final Map<String, String> NAMED =
            Map.ofEntries(
                    Map.entry("amp", "&"),
                    Map.entry("lt", "<"),
                    Map.entry("gt", ">"),
                    Map.entry("quot", "\""),
                    Map.entry("apos", "'"),
                    Map.entry("nbsp", " "),
                    Map.entry("mdash", "—"),
                    Map.entry("ndash", "–"),
                    Map.entry("hellip", "…"),
                    Map.entry("copy", "©"),
                    Map.entry("reg", "®"),
                    Map.entry("trade", "™"),
                    Map.entry("laquo", "«"),
                    Map.entry("raquo", "»"),
                    Map.entry("ldquo", "“"),
                    Map.entry("rdquo", "”"),
                    Map.entry("lsquo", "‘"),
                    Map.entry("rsquo", "’"),
                    Map.entry("middot", "·"),
                    Map.entry("bull", "•"),
                    Map.entry("times", "×"),
                    Map.entry("ensp", " "),
                    Map.entry("emsp", " "),
                    Map.entry("thinsp", " "));

    private HtmlContentExtractor() {}

    public record Link(String text, String url) {}

    public record ExtractedPage(
            String title,
            String description,
            String text,
            List<Link> links,
            boolean likelySpaShell,
            boolean truncated,
            String charset) {}

    /** Detects charset: HTTP header first, then meta sniff, default UTF-8. */
    public static Charset detectCharset(String contentType, byte[] body) {
        String fromHeader = charsetFromContentType(contentType);
        if (fromHeader != null && !fromHeader.equalsIgnoreCase("iso-8859-1")) {
            Charset cs = charsetOrNull(fromHeader);
            if (cs != null) {
                return cs;
            }
        }
        if (body != null
                && body.length >= 3
                && (body[0] & 0xff) == 0xef
                && (body[1] & 0xff) == 0xbb
                && (body[2] & 0xff) == 0xbf) {
            return StandardCharsets.UTF_8;
        }
        if (body != null) {
            int n = Math.min(body.length, 4096);
            String head = new String(body, 0, n, StandardCharsets.ISO_8859_1);
            Matcher m = META_CHARSET.matcher(head);
            if (m.find()) {
                Charset cs = charsetOrNull(m.group(1));
                if (cs != null) {
                    return cs;
                }
            }
        }
        if (fromHeader != null) {
            Charset cs = charsetOrNull(fromHeader);
            if (cs != null && !fromHeader.equalsIgnoreCase("iso-8859-1")) {
                return cs;
            }
        }
        return StandardCharsets.UTF_8;
    }

    static String charsetFromContentType(String contentType) {
        if (contentType == null) {
            return null;
        }
        Matcher m =
                Pattern.compile(
                                "charset\\s*=\\s*[\"']?\\s*([a-zA-Z0-9_\\-:.]+)",
                                Pattern.CASE_INSENSITIVE)
                        .matcher(contentType);
        return m.find() ? m.group(1) : null;
    }

    private static Charset charsetOrNull(String name) {
        try {
            String n = name.trim();
            if (n.equalsIgnoreCase("gb2312") || n.equalsIgnoreCase("gbk")) {
                return Charset.forName("GBK");
            }
            return Charset.forName(n);
        } catch (Exception ex) {
            return null;
        }
    }

    public static ExtractedPage extract(
            byte[] body, String contentType, URI finalUri, int maxChars) {
        Charset cs = detectCharset(contentType, body);
        String raw = body == null ? "" : new String(body, cs);
        if (!raw.isEmpty() && raw.charAt(0) == '\ufeff') {
            raw = raw.substring(1);
        }
        String ct =
                contentType == null
                        ? ""
                        : contentType.split(";")[0].trim().toLowerCase(Locale.ROOT);
        boolean html =
                ct.contains("html")
                        || ((ct.isEmpty() || ct.equals("text/plain"))
                                && LOOKS_HTML.matcher(raw).find())
                        || (ct.isEmpty() && raw.contains("<") && LOOKS_HTML.matcher(raw).find());
        if (!ct.isEmpty() && !ct.contains("html") && !ct.equals("text/plain")) {
            html = false;
        }
        if (!html) {
            String text = normalizeWhitespace(decodeEntities(raw));
            boolean truncated = text.length() > maxChars;
            if (truncated) {
                text = truncate(text, maxChars);
            }
            return new ExtractedPage("", "", text, List.of(), false, truncated, cs.name());
        }
        return extractHtml(raw, finalUri, maxChars, cs.name());
    }

    static ExtractedPage extractHtml(String raw, URI finalUri, int maxChars, String charset) {
        String title = "";
        Matcher tm = TITLE.matcher(raw);
        if (tm.find()) {
            title = normalizeInline(decodeEntities(TAG.matcher(tm.group(1)).replaceAll("")));
        }
        String description = "";
        Matcher mm = META_TAG.matcher(raw);
        while (mm.find()) {
            Map<String, String> attrs = attributes(mm.group());
            String name = attrs.getOrDefault("name", attrs.getOrDefault("property", ""));
            if (name.equalsIgnoreCase("description") || name.equalsIgnoreCase("og:description")) {
                String c = attrs.get("content");
                if (c != null && !c.isBlank()) {
                    description = normalizeInline(decodeEntities(c));
                    if (name.equalsIgnoreCase("description")) {
                        break;
                    }
                }
            }
        }

        boolean hadScript = SCRIPT_OPEN.matcher(raw).find();
        boolean hadMount = MOUNT.matcher(raw).find();

        String cleaned = COMMENT.matcher(raw).replaceAll(" ");
        cleaned = NOISE.matcher(cleaned).replaceAll(" ");
        for (int i = 0; i < 3; i++) {
            cleaned = CHROME.matcher(cleaned).replaceAll(" ");
        }

        String region = null;
        Matcher main = MAIN.matcher(cleaned);
        if (main.find() && textOf(main.group(1)).length() >= 120) {
            region = main.group(1);
        }
        if (region == null) {
            Matcher art = ARTICLE.matcher(cleaned);
            StringBuilder arts = new StringBuilder();
            while (art.find()) {
                arts.append(art.group(1)).append('\n');
            }
            if (textOf(arts.toString()).length() >= 120) {
                region = arts.toString();
            }
        }
        if (region == null) {
            Matcher body = BODY.matcher(cleaned);
            region = body.find() ? body.group(1) : cleaned;
        }
        String text = textOf(region);

        boolean spa = text.length() < 80 && (hadScript || hadMount);

        List<Link> links = extractLinks(cleaned, finalUri);

        boolean truncated = text.length() > maxChars;
        if (truncated) {
            text = truncate(text, maxChars);
        }
        return new ExtractedPage(title, description, text, links, spa, truncated, charset);
    }

    private static Map<String, String> attributes(String tag) {
        Map<String, String> out = new java.util.HashMap<>();
        Matcher m = ATTR.matcher(tag);
        while (m.find()) {
            String v =
                    m.group(3) != null ? m.group(3) : m.group(4) != null ? m.group(4) : m.group(5);
            out.putIfAbsent(m.group(1).toLowerCase(Locale.ROOT), v == null ? "" : v);
        }
        return out;
    }

    static String textOf(String html) {
        String s = BLOCK_BREAK.matcher(html).replaceAll("\n");
        s = TAG.matcher(s).replaceAll("");
        s = decodeEntities(s);
        return normalizeWhitespace(s);
    }

    private static List<Link> extractLinks(String html, URI base) {
        List<Link> out = new ArrayList<>();
        LinkedHashSet<String> seen = new LinkedHashSet<>();
        Matcher m = ANCHOR.matcher(html);
        while (m.find() && out.size() < 10) {
            Map<String, String> attrs = attributes(m.group(1));
            String href = attrs.get("href");
            if (href == null) {
                continue;
            }
            href = decodeEntities(href).trim();
            String lower = href.toLowerCase(Locale.ROOT);
            if (href.isEmpty()
                    || href.startsWith("#")
                    || lower.startsWith("javascript:")
                    || lower.startsWith("mailto:")
                    || lower.startsWith("tel:")
                    || lower.startsWith("data:")) {
                continue;
            }
            String text = normalizeInline(decodeEntities(TAG.matcher(m.group(2)).replaceAll("")));
            if (text.isEmpty()) {
                continue;
            }
            String resolved = href;
            if (base != null) {
                try {
                    resolved = base.resolve(new URI(href)).toString();
                } catch (Exception ex) {
                    continue;
                }
            }
            String rl = resolved.toLowerCase(Locale.ROOT);
            if (!rl.startsWith("http://") && !rl.startsWith("https://")) {
                continue;
            }
            if (!seen.add(resolved)) {
                continue;
            }
            if (text.length() > 120) {
                text = text.substring(0, 120) + "…";
            }
            out.add(new Link(text, resolved));
        }
        return out;
    }

    public static String decodeEntities(String s) {
        if (s == null || s.indexOf('&') < 0) {
            return s == null ? "" : s;
        }
        Matcher m = ENTITY.matcher(s);
        StringBuilder sb = new StringBuilder();
        while (m.find()) {
            String e = m.group(1);
            String rep = null;
            try {
                if (e.startsWith("#x") || e.startsWith("#X")) {
                    rep = codePoint(Integer.parseInt(e.substring(2), 16));
                } else if (e.startsWith("#")) {
                    rep = codePoint(Integer.parseInt(e.substring(1)));
                } else {
                    rep = NAMED.get(e);
                    if (rep == null) {
                        rep = NAMED.get(e.toLowerCase(Locale.ROOT));
                    }
                }
            } catch (NumberFormatException ignored) {
                rep = null;
            }
            m.appendReplacement(sb, Matcher.quoteReplacement(rep == null ? m.group() : rep));
        }
        m.appendTail(sb);
        return sb.toString();
    }

    private static String codePoint(int cp) {
        if (cp <= 0 || cp > Character.MAX_CODE_POINT || (cp >= 0xd800 && cp <= 0xdfff)) {
            return null;
        }
        if (cp == 0xa0) {
            return " ";
        }
        return new String(Character.toChars(cp));
    }

    static String normalizeWhitespace(String s) {
        String t = s.replace('\r', '\n').replace('\u00a0', ' ');
        t = t.replaceAll("[\\t\\f\\x0B ]+", " ");
        t = t.replaceAll(" *\n *", "\n");
        t = t.replaceAll("\n{3,}", "\n\n");
        return t.trim();
    }

    static String normalizeInline(String s) {
        return s.replace('\u00a0', ' ').replaceAll("\\s+", " ").trim();
    }

    static String truncate(String text, int maxChars) {
        if (text.length() <= maxChars) {
            return text;
        }
        int cut = Math.max(0, maxChars - TRUNCATION_MARKER.length());
        if (cut > 0 && Character.isHighSurrogate(text.charAt(cut - 1))) {
            cut--;
        }
        return text.substring(0, cut) + TRUNCATION_MARKER;
    }
}
