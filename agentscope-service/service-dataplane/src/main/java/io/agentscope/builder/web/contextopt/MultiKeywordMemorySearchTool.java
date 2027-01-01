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
package io.agentscope.builder.web.contextopt;

import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import io.agentscope.core.tool.Toolkit;
import io.agentscope.harness.agent.tool.MemorySearchTool;
import io.agentscope.harness.agent.workspace.WorkspaceManager;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.StringJoiner;
import java.util.regex.Pattern;

/**
 * Service-layer {@code memory_search} that adds multi-keyword matching.
 *
 * <p>Queries that split into fewer than two keywords are delegated unchanged to the upstream
 * {@link MemorySearchTool}, so single-keyword behaviour stays byte-for-byte identical. Queries with
 * two or more keywords (split on whitespace and list punctuation only) match any keyword (OR) and
 * rank lines by whole-query match first, then by the number of distinct keywords matched, keeping
 * the original file and line order for ties. The multi-keyword path caps the number of returned
 * lines and notes truncation at the end of the result.
 */
public class MultiKeywordMemorySearchTool extends MemorySearchTool {

    public static final String TOOL_NAME = "memory_search";
    public static final int DEFAULT_MAX_RESULTS = 50;

    /** List punctuation treated as a keyword separator. {@code - _ . /} stay inside a keyword. */
    private static final String SEPARATORS = ",，、;；。:：!！?？";

    private final WorkspaceManager workspaceManager;
    private final int maxResults;

    public MultiKeywordMemorySearchTool(WorkspaceManager workspaceManager) {
        this(workspaceManager, DEFAULT_MAX_RESULTS);
    }

    public MultiKeywordMemorySearchTool(WorkspaceManager workspaceManager, int maxResults) {
        super(workspaceManager);
        this.workspaceManager = workspaceManager;
        this.maxResults = maxResults > 0 ? maxResults : DEFAULT_MAX_RESULTS;
    }

    public int getMaxResults() {
        return maxResults;
    }

    /**
     * Replaces the upstream {@code memory_search} only when it is currently registered, so a tool
     * disabled by {@code disableMemoryTools} or removed by the allow/deny filter is not re-added.
     */
    public static boolean replaceIfPresent(
            Toolkit toolkit, WorkspaceManager workspaceManager, int maxResults) {
        if (toolkit == null || workspaceManager == null || toolkit.getTool(TOOL_NAME) == null) {
            return false;
        }
        toolkit.registerTool(new MultiKeywordMemorySearchTool(workspaceManager, maxResults));
        return true;
    }

    @Override
    @Tool(
            name = "memory_search",
            readOnly = true,
            description =
                    "Search through long-term memory files (MEMORY.md and memory/*.md) for"
                            + " relevant information. Use before answering questions about prior"
                            + " work, decisions, dates, people, preferences, or todos.")
    public String memorySearch(
            RuntimeContext runtimeContext,
            @ToolParam(name = "query", description = "Keywords to search for in memory files")
                    String query) {
        if (query == null || query.isBlank()) {
            return super.memorySearch(runtimeContext, query);
        }
        List<String> keywords = splitKeywords(query);
        if (keywords.size() < 2) {
            return super.memorySearch(runtimeContext, query);
        }
        RuntimeContext rc = runtimeContext != null ? runtimeContext : RuntimeContext.empty();
        return multiKeywordSearch(rc, query, keywords);
    }

    /** Splits on whitespace (including ideographic space) and list punctuation; de-duplicates case-insensitively. */
    static List<String> splitKeywords(String query) {
        List<String> out = new ArrayList<>();
        Set<String> seen = new LinkedHashSet<>();
        StringBuilder cur = new StringBuilder();
        for (int i = 0; i < query.length(); ) {
            int cp = query.codePointAt(i);
            i += Character.charCount(cp);
            if (Character.isWhitespace(cp)
                    || Character.isSpaceChar(cp)
                    || (cp <= Character.MAX_VALUE && SEPARATORS.indexOf(cp) >= 0)) {
                addKeyword(cur, out, seen);
            } else {
                cur.appendCodePoint(cp);
            }
        }
        addKeyword(cur, out, seen);
        return out;
    }

    private static void addKeyword(StringBuilder cur, List<String> out, Set<String> seen) {
        if (cur.length() == 0) {
            return;
        }
        String token = cur.toString();
        cur.setLength(0);
        if (seen.add(token.toLowerCase(Locale.ROOT))) {
            out.add(token);
        }
    }

    private record Hit(String text, boolean phrase, int matched, int order) {}

    private String multiKeywordSearch(RuntimeContext rc, String query, List<String> keywords) {
        Pattern phrase = literal(query);
        List<Pattern> patterns = new ArrayList<>(keywords.size());
        for (String k : keywords) {
            patterns.add(literal(k));
        }

        List<Hit> hits = new ArrayList<>();
        int order = 0;
        for (String relativePath : workspaceManager.listMemoryFilePaths(rc)) {
            String content = workspaceManager.readMemoryFileUtf8(rc, relativePath);
            if (content == null || content.isEmpty()) {
                continue;
            }
            String[] lines = content.split("\n", -1);
            for (int i = 0; i < lines.length; i++) {
                String line = lines[i];
                int matched = 0;
                for (Pattern p : patterns) {
                    if (p.matcher(line).find()) {
                        matched++;
                    }
                }
                boolean whole = phrase.matcher(line).find();
                if (matched > 0 || whole) {
                    hits.add(
                            new Hit(
                                    String.format("Source: %s#%d: %s", relativePath, i + 1, line),
                                    whole,
                                    matched,
                                    order));
                }
                order++;
            }
        }

        if (hits.isEmpty()) {
            return "No matching memories found for: " + query;
        }
        hits.sort(
                Comparator.comparing((Hit h) -> !h.phrase())
                        .thenComparing(Comparator.comparingInt(Hit::matched).reversed())
                        .thenComparingInt(Hit::order));

        int total = hits.size();
        int shown = Math.min(total, maxResults);
        StringJoiner results = new StringJoiner("\n");
        for (int i = 0; i < shown; i++) {
            results.add(hits.get(i).text());
        }
        String out = "Found " + total + " matches:\n\n" + results;
        if (shown < total) {
            out += "\n已截断，仅显示前 " + shown + " 条，共 " + total + " 条";
        }
        return out;
    }

    private static Pattern literal(String s) {
        return Pattern.compile(Pattern.quote(s), Pattern.CASE_INSENSITIVE);
    }
}
