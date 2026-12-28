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
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.net.URI;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import org.junit.jupiter.api.Test;

class HtmlContentExtractorTest {

    private static HtmlContentExtractor.ExtractedPage html(String html, int max) {
        return HtmlContentExtractor.extract(
                html.getBytes(StandardCharsets.UTF_8),
                "text/html; charset=utf-8",
                URI.create("https://example.com/docs/page.html"),
                max);
    }

    @Test
    void stripsScriptsStylesNoscriptSvgAndComments() {
        String h =
                "<html><head><title>T</title><style>.a{color:red}</style></head><body>"
                        + "<script>var secretNoise = 1;</script><noscript>enable js</noscript>"
                        + "<svg><text>svgnoise</text></svg><!-- comment noise -->"
                        + "<p>Visible paragraph</p></body></html>";
        HtmlContentExtractor.ExtractedPage p = html(h, 8000);
        assertTrue(p.text().contains("Visible paragraph"), p.text());
        for (String noise :
                new String[] {
                    "secretNoise", "color:red", "enable js", "svgnoise", "comment noise"
                }) {
            assertFalse(p.text().contains(noise), "noise leaked: " + noise + " in " + p.text());
        }
    }

    @Test
    void extractsTitleDescriptionPrefersMainAndResolvesLinks() {
        String h =
                "<html><head><title> My &amp; Title </title><meta content=\"Desc here\""
                        + " name=\"description\"></head><body><nav>Navigation menu links here that"
                        + " should be dropped when main exists</nav><main><h1>Heading</h1><p>"
                        + "Main content sentence. ".repeat(10)
                        + "</p><a href=\"../other.html\">Other</a>"
                        + "<a href=\"/abs\">Abs</a><a href=\"#top\">Top</a>"
                        + "<a href=\"javascript:void(0)\">JS</a><a href=\"mailto:a@b.c\">Mail</a>"
                        + "<a href=\"/abs\">Abs duplicate</a></main>"
                        + "<footer>Footer text</footer></body></html>";
        HtmlContentExtractor.ExtractedPage p = html(h, 8000);
        assertEquals("My & Title", p.title());
        assertEquals("Desc here", p.description());
        assertTrue(p.text().contains("Main content sentence."), p.text());
        assertFalse(p.text().contains("Navigation menu"), p.text());
        assertFalse(p.text().contains("Footer text"), p.text());
        assertEquals(2, p.links().size(), p.links().toString());
        assertEquals("https://example.com/other.html", p.links().get(0).url());
        assertEquals("https://example.com/abs", p.links().get(1).url());
    }

    @Test
    void detectsCharsetFromHeaderAndMetaGbk() {
        String text =
                "<html><head><meta"
                    + " charset=\"GBK\"><title>中文标题</title></head><body><p>你好，世界</p></body></html>";
        byte[] gbk = text.getBytes(Charset.forName("GBK"));
        assertEquals("GBK", HtmlContentExtractor.detectCharset("text/html", gbk).name());
        HtmlContentExtractor.ExtractedPage p =
                HtmlContentExtractor.extract(
                        gbk, "text/html", URI.create("https://example.com/"), 8000);
        assertEquals("中文标题", p.title());
        assertTrue(p.text().contains("你好，世界"), p.text());

        byte[] utf = "<html><body>中文UTF</body></html>".getBytes(StandardCharsets.UTF_8);
        assertEquals(
                "UTF-8",
                HtmlContentExtractor.detectCharset("text/html; charset=UTF-8", utf).name());
        HtmlContentExtractor.ExtractedPage p2 =
                HtmlContentExtractor.extract(
                        utf, "text/html; charset=UTF-8", URI.create("https://example.com/"), 8000);
        assertTrue(p2.text().contains("中文UTF"));
        // Header ISO-8859-1 is treated as unreliable; meta/default wins.
        assertEquals(
                "UTF-8",
                HtmlContentExtractor.detectCharset("text/html; charset=ISO-8859-1", utf).name());
    }

    @Test
    void decodesNamedDecimalAndHexEntities() {
        assertEquals("中文", HtmlContentExtractor.decodeEntities("&#20013;&#x6587;"));
        assertEquals(
                "<a> & \" ' — – … © ® « »",
                HtmlContentExtractor.decodeEntities(
                        "&lt;a&gt; &amp; &quot; &apos; &mdash; &ndash; &hellip; &copy; &reg;"
                                + " &laquo; &raquo;"));
        assertEquals("😀", HtmlContentExtractor.decodeEntities("&#x1F600;"));
        HtmlContentExtractor.ExtractedPage p =
                html("<html><body><p>A &amp; B &#20013;&#x6587;</p></body></html>", 8000);
        assertTrue(p.text().contains("A & B 中文"), p.text());
    }

    @Test
    void detectsSpaEmptyShell() {
        HtmlContentExtractor.ExtractedPage p =
                html(
                        "<html><head><title>App</title></head><body><div id=\"root\"></div><script"
                                + " src=\"app.js\"></script></body></html>",
                        8000);
        assertTrue(p.likelySpaShell());
        HtmlContentExtractor.ExtractedPage normal =
                html(
                        "<html><body><p>Short but static page without scripts.</p></body></html>",
                        8000);
        assertFalse(normal.likelySpaShell());
    }

    @Test
    void truncatesAtMaxChars() {
        String h = "<html><body><p>" + "abcdefghij".repeat(300) + "</p></body></html>";
        HtmlContentExtractor.ExtractedPage p = html(h, 500);
        assertTrue(p.truncated());
        assertTrue(p.text().length() <= 500, "len=" + p.text().length());
        assertTrue(p.text().endsWith(HtmlContentExtractor.TRUNCATION_MARKER));
    }

    @Test
    void returnsJsonAndPlainTextDirectly() {
        HtmlContentExtractor.ExtractedPage p =
                HtmlContentExtractor.extract(
                        "{\"a\": 1}".getBytes(StandardCharsets.UTF_8),
                        "application/json",
                        URI.create("https://example.com/a.json"),
                        8000);
        assertEquals("{\"a\": 1}", p.text());
    }

    @Test
    void collapsesWhitespaceAndConvertsBlocksToNewlines() {
        HtmlContentExtractor.ExtractedPage p =
                html(
                        "<html><body><p>one</p>\n\n\n\n"
                                + "<p>two    words</p><ul><li>a</li><li>b</li></ul></body></html>",
                        8000);
        assertFalse(p.text().contains("\n\n\n"), p.text());
        assertTrue(p.text().contains("two words"), p.text());
        assertTrue(p.text().matches("(?s)one\n+two.*"), p.text());
    }
}
