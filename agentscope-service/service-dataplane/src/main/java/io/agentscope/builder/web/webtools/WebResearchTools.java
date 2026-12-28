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

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.ArrayList;
import java.util.List;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;

/**
 * Built-in read-only web research tools: {@code web_fetch} (public web page text extraction) and
 * {@code web_search} (public search). All outbound requests go through {@link SsrfSafeHttpClient}.
 */
@Component
public final class WebResearchTools {

    public static final String FETCH_TOOL_NAME = "web_fetch";
    public static final String SEARCH_TOOL_NAME = "web_search";
    private static final int MIN_MAX_CHARS = 500;

    private final WebToolsProperties props;
    private final SsrfSafeHttpClient http;
    private final WebSearchClient searchClient;

    @Autowired
    public WebResearchTools(WebToolsProperties props) {
        this(props, new SsrfSafeHttpClient(props), null);
    }

    WebResearchTools(
            WebToolsProperties props, SsrfSafeHttpClient http, WebSearchClient searchClient) {
        this.props = props == null ? WebToolsProperties.defaults() : props;
        this.http = http;
        this.searchClient =
                searchClient == null ? new WebSearchClient(this.props, http) : searchClient;
    }

    public boolean isEnabled() {
        return props.isEnabled();
    }

    @Tool(
            name = FETCH_TOOL_NAME,
            readOnly = true,
            description =
                    "只读抓取一个公网 http/https 网页，返回标题、描述、正文文本与关键链接（已去除脚本/样式噪声）。"
                            + "适用于阅读用户给出的链接、查阅公开文档或资料。仅支持文本类内容，不能访问内网/本机地址；"
                            + "需要 JavaScript 渲染的单页应用可能只能返回少量内容。")
    public String webFetch(
            @ToolParam(name = "url", description = "要抓取的公网网页 URL（http/https）") String url,
            @ToolParam(
                            name = "max_chars",
                            description = "正文最多返回字符数（默认 8000，范围 500-16000）",
                            required = false)
                    Integer maxChars) {
        if (!props.isEnabled()) {
            return "网页浏览工具已被管理员关闭。";
        }
        if (url == null || url.isBlank()) {
            return "web_fetch 失败：url 不能为空。";
        }
        int budget = maxChars == null || maxChars <= 0 ? props.getDefaultMaxChars() : maxChars;
        budget = Math.max(MIN_MAX_CHARS, Math.min(budget, props.getMaxAllowedChars()));
        try {
            SsrfSafeHttpClient.HttpResult res = http.get(url.trim(), null);
            if (res.status() < 200 || res.status() >= 300) {
                return "web_fetch 失败：目标返回 HTTP " + res.status() + "（" + res.finalUri() + "）。";
            }
            HtmlContentExtractor.ExtractedPage page =
                    HtmlContentExtractor.extract(
                            res.body(), res.contentType(), res.finalUri(), budget);
            StringBuilder sb = new StringBuilder();
            sb.append("# 网页抓取结果\n");
            sb.append("- URL: ").append(url.trim()).append('\n');
            if (!res.finalUri().toString().equals(url.trim())) {
                sb.append("- 最终 URL: ").append(res.finalUri()).append('\n');
            }
            sb.append("- HTTP 状态: ").append(res.status()).append('\n');
            sb.append("- 内容类型: ")
                    .append(SsrfSafeHttpClient.safeContentType(res.contentType()))
                    .append('\n');
            if (!page.title().isEmpty()) {
                sb.append("- 标题: ").append(page.title()).append('\n');
            }
            if (!page.description().isEmpty()) {
                sb.append("- 描述: ").append(page.description()).append('\n');
            }
            sb.append("\n## 正文\n");
            sb.append(page.text().isEmpty() ? "（未提取到正文文本）" : page.text()).append('\n');
            List<String> notes = new ArrayList<>();
            if (page.truncated()) {
                notes.add(
                        "正文超过 "
                                + budget
                                + " 字符预算，已截断；可调大 max_chars（最大 "
                                + props.getMaxAllowedChars()
                                + "）后重试。");
            }
            if (res.truncatedByBytes()) {
                notes.add("原始响应超过 " + props.getMaxBodyBytes() + " 字节上限，仅读取了前一部分。");
            }
            if (page.likelySpaShell()) {
                notes.add(HtmlContentExtractor.SPA_HINT);
            }
            if (!notes.isEmpty()) {
                sb.append("\n## 说明\n");
                for (String n : notes) {
                    sb.append("- ").append(n).append('\n');
                }
            }
            if (!page.links().isEmpty()) {
                sb.append("\n## 关键链接\n");
                int i = 1;
                for (HtmlContentExtractor.Link l : page.links()) {
                    sb.append(i++)
                            .append(". [")
                            .append(l.text())
                            .append("](")
                            .append(l.url())
                            .append(")\n");
                }
            }
            return sb.toString().trim();
        } catch (SsrfSafeHttpClient.SsrfBlockedException ex) {
            return "web_fetch 被安全策略拦截：" + safeMessage(ex);
        } catch (Exception ex) {
            return "web_fetch 失败：" + safeMessage(ex);
        }
    }

    @Tool(
            name = SEARCH_TOOL_NAME,
            readOnly = true,
            description =
                    "只读检索公网资料，返回标题、链接与摘要列表，并标注所用搜索引擎。"
                            + "适用于查找最新公开信息、文档、开源项目；拿到链接后可用 web_fetch 阅读正文。")
    public String webSearch(
            @ToolParam(name = "query", description = "搜索关键词") String query,
            @ToolParam(name = "limit", description = "最多返回条数（默认 5，最大 10）", required = false)
                    Integer limit) {
        if (!props.isEnabled()) {
            return "网页浏览工具已被管理员关闭。";
        }
        if (query == null || query.isBlank()) {
            return "web_search 失败：query 不能为空。";
        }
        int n = limit == null || limit <= 0 ? props.getDefaultSearchLimit() : limit;
        n = Math.max(1, Math.min(n, props.getMaxSearchLimit()));
        try {
            WebSearchClient.SearchResponse resp = searchClient.search(query.trim(), n);
            StringBuilder sb = new StringBuilder();
            sb.append("# 搜索结果：").append(query.trim()).append('\n');
            sb.append("- 搜索引擎: ").append(resp.providerLabel()).append('\n');
            if (resp.note() != null && !resp.note().isBlank()) {
                sb.append("- 说明: ").append(resp.note()).append('\n');
            }
            if (resp.results().isEmpty()) {
                sb.append("\n未找到相关结果。\n");
                return sb.toString().trim();
            }
            sb.append('\n');
            int i = 1;
            for (WebSearchClient.SearchHit h : resp.results()) {
                sb.append(i++)
                        .append(". ")
                        .append(h.title().isEmpty() ? "(无标题)" : h.title())
                        .append('\n');
                if (!h.url().isEmpty()) {
                    sb.append("   ").append(h.url()).append('\n');
                }
                if (!h.snippet().isEmpty()) {
                    String sn = h.snippet();
                    sb.append("   ")
                            .append(sn.length() > 400 ? sn.substring(0, 400) + "…" : sn)
                            .append('\n');
                }
                if (!h.source().isEmpty()) {
                    sb.append("   来源: ").append(h.source()).append('\n');
                }
            }
            return sb.toString().trim();
        } catch (SsrfSafeHttpClient.SsrfBlockedException ex) {
            return "web_search 被安全策略拦截：" + safeMessage(ex);
        } catch (Exception ex) {
            return "web_search 失败：" + safeMessage(ex);
        }
    }

    /** Error message with any configured credential scrubbed. */
    String safeMessage(Throwable ex) {
        String msg = ex.getMessage();
        if (msg == null || msg.isBlank()) {
            msg = ex.getClass().getSimpleName();
        }
        for (String secret :
                List.of(
                        props.getTavilyApiKey(),
                        props.getBochaApiKey(),
                        props.getBraveApiKey(),
                        props.getSerperApiKey())) {
            if (secret != null && secret.length() >= 4) {
                msg = msg.replace(secret, "***");
            }
        }
        return msg.length() > 500 ? msg.substring(0, 500) + "…" : msg;
    }
}
