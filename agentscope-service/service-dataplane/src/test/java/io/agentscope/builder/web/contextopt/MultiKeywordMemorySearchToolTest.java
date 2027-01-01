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

import static org.assertj.core.api.Assertions.assertThat;

import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.tool.AgentTool;
import io.agentscope.core.tool.Toolkit;
import io.agentscope.harness.agent.filesystem.remote.store.NamespaceFactory;
import io.agentscope.harness.agent.tool.MemorySaveTool;
import io.agentscope.harness.agent.tool.MemorySearchTool;
import io.agentscope.harness.agent.workspace.WorkspaceManager;
import java.nio.file.Path;
import java.util.List;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class MultiKeywordMemorySearchToolTest {

    @TempDir Path workspace;

    private static final RuntimeContext RC = RuntimeContext.empty();

    private static final String FACTS =
            "- 项目代号 ORION-9981\n- 预算 42 万\n- 负责人 张三\n- Release owner is Alice";

    private WorkspaceManager savedWorkspace() {
        WorkspaceManager wm = new WorkspaceManager(workspace);
        new MemorySaveTool(wm).memorySave(RC, FACTS);
        return wm;
    }

    @Test
    void chineseMultiKeywordFindsFactsSavedOnSeparateLines() {
        WorkspaceManager wm = savedWorkspace();
        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm);
        String upstream = new MemorySearchTool(wm).memorySearch(RC, "项目代号 预算 负责人");
        assertThat(upstream).startsWith("No matching memories found for: ");

        String out = tool.memorySearch(RC, "项目代号 预算 负责人");
        assertThat(out).startsWith("Found ");
        assertThat(out).contains("项目代号 ORION-9981", "预算 42 万", "负责人 张三");
        assertThat(out).doesNotContain("No matching memories found");
    }

    @Test
    void englishCaseInsensitiveAndMixedAndChinesePunctuation() {
        WorkspaceManager wm = savedWorkspace();
        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm);

        String english = tool.memorySearch(RC, "RELEASE alice budget");
        assertThat(english).contains("Release owner is Alice");

        String mixed = tool.memorySearch(RC, "orion-9981 负责人");
        assertThat(mixed).contains("ORION-9981", "负责人 张三");

        String punct = tool.memorySearch(RC, "项目代号、预算；负责人");
        assertThat(punct).contains("项目代号 ORION-9981", "预算 42 万", "负责人 张三");
    }

    @Test
    void ranksWholeQueryFirstThenByMatchedKeywordCountAndDeduplicatesLines() throws Exception {
        WorkspaceManager wm = new WorkspaceManager(workspace);
        wm.writeMemoryFileUtf8(
                RC,
                "MEMORY.md",
                "- alpha only\n- alpha beta\n- alpha beta gamma phrase? no\n- alpha beta gamma\n");
        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm);
        String out = tool.memorySearch(RC, "alpha beta gamma");
        List<String> lines =
                out.substring(out.indexOf("\n\n") + 2).lines().filter(l -> !l.isBlank()).toList();
        assertThat(lines).hasSize(4);
        assertThat(lines.get(0)).contains("alpha beta gamma phrase? no");
        assertThat(lines.get(1)).contains("alpha beta gamma").doesNotContain("phrase");
        assertThat(lines.get(2)).contains("alpha beta").doesNotContain("gamma");
        assertThat(lines.get(3)).contains("alpha only");
        assertThat(out).startsWith("Found 4 matches:");
    }

    @Test
    void noMatchKeepsUpstreamMessage() {
        WorkspaceManager wm = savedWorkspace();
        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm);
        assertThat(tool.memorySearch(RC, "不存在甲 不存在乙"))
                .isEqualTo("No matching memories found for: 不存在甲 不存在乙");
    }

    @Test
    void singleKeywordMatchesUpstreamExactly() {
        WorkspaceManager wm = savedWorkspace();
        MemorySearchTool upstream = new MemorySearchTool(wm);
        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm);
        for (String q :
                List.of(
                        "ORION-9981",
                        "项目代号",
                        "  项目代号  ",
                        "，预算，",
                        ".*",
                        "C++",
                        "[",
                        "\\",
                        "release owner is alice",
                        "项目代号和预算",
                        "missing",
                        "",
                        "   ")) {
            assertThat(tool.memorySearch(RC, q))
                    .as("query=%s", q)
                    .isEqualTo(upstream.memorySearch(RC, q));
        }
        assertThat(tool.memorySearch(RC, null)).isEqualTo(upstream.memorySearch(RC, null));
    }

    @Test
    void regexCharactersInMultiKeywordAreLiteral() {
        WorkspaceManager wm = new WorkspaceManager(workspace);
        new MemorySaveTool(wm)
                .memorySave(RC, "- uses C++ here\n- pattern a.b stored\n- wildcard axb stored");
        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm);
        String out = tool.memorySearch(RC, "C++ a.b");
        assertThat(out).contains("uses C++ here", "pattern a.b stored");
        assertThat(out).doesNotContain("wildcard axb stored");

        String brackets = tool.memorySearch(RC, "[ .*");
        assertThat(brackets).isEqualTo("No matching memories found for: [ .*");
    }

    @Test
    void multiKeywordResultsAreCappedAndTruncationIsNoted() {
        WorkspaceManager wm = new WorkspaceManager(workspace);
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < 30; i++) {
            sb.append("- item ").append(i).append(i % 2 == 0 ? " alpha" : " beta").append('\n');
        }
        wm.writeMemoryFileUtf8(RC, "MEMORY.md", sb.toString());
        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm, 10);
        String out = tool.memorySearch(RC, "alpha beta");
        assertThat(out).startsWith("Found 30 matches:");
        long shown = out.lines().filter(l -> l.startsWith("Source: ")).count();
        assertThat(shown).isEqualTo(10);
        assertThat(out).endsWith("已截断，仅显示前 10 条，共 30 条");

        MultiKeywordMemorySearchTool defaults = new MultiKeywordMemorySearchTool(wm);
        assertThat(defaults.getMaxResults()).isEqualTo(50);
        String capped = defaults.memorySearch(RC, "alpha beta");
        assertThat(capped.lines().filter(l -> l.startsWith("Source: ")).count()).isEqualTo(30);
        assertThat(capped).doesNotContain("已截断");
    }

    @Test
    void defaultCapIsFiftyAndConfiguredCapApplies() {
        WorkspaceManager wm = new WorkspaceManager(workspace);
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < 60; i++) {
            sb.append("- row ").append(i).append(i % 2 == 0 ? " alpha" : " beta").append('\n');
        }
        wm.writeMemoryFileUtf8(RC, "MEMORY.md", sb.toString());

        String def = new MultiKeywordMemorySearchTool(wm).memorySearch(RC, "alpha beta");
        assertThat(def).startsWith("Found 60 matches:");
        assertThat(def.lines().filter(l -> l.startsWith("Source: ")).count()).isEqualTo(50);
        assertThat(def).endsWith("已截断，仅显示前 50 条，共 60 条");

        String configured = new MultiKeywordMemorySearchTool(wm, 7).memorySearch(RC, "alpha beta");
        assertThat(configured.lines().filter(l -> l.startsWith("Source: ")).count()).isEqualTo(7);
        assertThat(configured).endsWith("已截断，仅显示前 7 条，共 60 条");

        String single = new MultiKeywordMemorySearchTool(wm, 7).memorySearch(RC, "alpha");
        assertThat(single).isEqualTo(new MemorySearchTool(wm).memorySearch(RC, "alpha"));
        assertThat(single.lines().filter(l -> l.startsWith("Source: ")).count()).isEqualTo(30);
    }

    @Test
    void nonPositiveConfiguredCapFallsBackToDefault() {
        WorkspaceManager wm = new WorkspaceManager(workspace);
        assertThat(new MultiKeywordMemorySearchTool(wm, 0).getMaxResults()).isEqualTo(50);
        assertThat(new MultiKeywordMemorySearchTool(wm, -3).getMaxResults()).isEqualTo(50);
    }

    @Test
    void registrationKeepsNameDescriptionSchemaAndReadOnly() {
        WorkspaceManager wm = savedWorkspace();
        Toolkit original = new Toolkit();
        original.registerTool(new MemorySearchTool(wm));
        AgentTool before = original.getTool("memory_search");

        Toolkit replaced = new Toolkit();
        replaced.registerTool(new MemorySearchTool(wm));
        assertThat(MultiKeywordMemorySearchTool.replaceIfPresent(replaced, wm, 50)).isTrue();
        AgentTool after = replaced.getTool("memory_search");

        assertThat(after.getName()).isEqualTo(before.getName());
        assertThat(after.getDescription()).isEqualTo(before.getDescription());
        assertThat(after.getParameters()).isEqualTo(before.getParameters());
        assertThat(after.isReadOnly()).isEqualTo(before.isReadOnly()).isTrue();

        io.agentscope.core.message.ToolResultBlock result =
                after.callAsync(
                                io.agentscope.core.tool.ToolCallParam.builder()
                                        .input(java.util.Map.of("query", "项目代号 预算 负责人"))
                                        .runtimeContext(RC)
                                        .build())
                        .block();
        assertThat(result).isNotNull();
        String text =
                result.getOutput().stream()
                        .filter(io.agentscope.core.message.TextBlock.class::isInstance)
                        .map(b -> ((io.agentscope.core.message.TextBlock) b).getText())
                        .reduce("", String::concat);
        assertThat(text).contains("项目代号 ORION-9981", "预算 42 万", "负责人 张三");
    }

    @Test
    void absentMemorySearchIsNotAdded() {
        WorkspaceManager wm = savedWorkspace();
        Toolkit toolkit = new Toolkit();
        assertThat(MultiKeywordMemorySearchTool.replaceIfPresent(toolkit, wm, 50)).isFalse();
        assertThat(toolkit.getTool("memory_search")).isNull();
    }

    @Test
    void usersCannotSeeEachOthersMemories() {
        NamespaceFactory namespace =
                rc -> rc.getUserId() == null ? List.of() : List.of(rc.getUserId());
        WorkspaceManager wm =
                new WorkspaceManager(
                        workspace,
                        new io.agentscope.harness.agent.filesystem.local.LocalFilesystem(
                                workspace, false, 10, namespace),
                        null,
                        namespace);
        RuntimeContext alice = RuntimeContext.builder().userId("alice").build();
        RuntimeContext bob = RuntimeContext.builder().userId("bob").build();
        new MemorySaveTool(wm).memorySave(alice, "- 项目代号 ALICE-ONLY\n- 预算 1 万");
        new MemorySaveTool(wm).memorySave(bob, "- 项目代号 BOB-ONLY\n- 预算 2 万");

        MultiKeywordMemorySearchTool tool = new MultiKeywordMemorySearchTool(wm);
        String aliceOut = tool.memorySearch(alice, "项目代号 预算");
        assertThat(aliceOut).contains("ALICE-ONLY").doesNotContain("BOB-ONLY");
        String bobOut = tool.memorySearch(bob, "项目代号 预算");
        assertThat(bobOut).contains("BOB-ONLY").doesNotContain("ALICE-ONLY");
    }

    @Test
    void splitKeepsHyphenDotSlashAndUnderscore() {
        assertThat(MultiKeywordMemorySearchTool.splitKeywords("ORION-9981 v2.0.5 a/b foo_bar"))
                .containsExactly("ORION-9981", "v2.0.5", "a/b", "foo_bar");
        assertThat(MultiKeywordMemorySearchTool.splitKeywords("项目代号　预算"))
                .containsExactly("项目代号", "预算");
        assertThat(MultiKeywordMemorySearchTool.splitKeywords("Budget budget"))
                .containsExactly("Budget");
    }
}
