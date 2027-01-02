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

import static org.assertj.core.api.Assertions.assertThat;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyList;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.Model;
import io.agentscope.core.model.ToolSchema;
import io.agentscope.harness.agent.HarnessAgent;
import io.agentscope.harness.agent.IsolationScope;
import io.agentscope.harness.agent.filesystem.AbstractFilesystem;
import io.agentscope.harness.agent.filesystem.RoutedSandboxFilesystem;
import io.agentscope.harness.agent.filesystem.local.LocalFilesystem;
import io.agentscope.harness.agent.filesystem.model.ExecuteResponse;
import io.agentscope.harness.agent.tool.ShellExecuteTool;
import io.agentscope.harness.agent.workspace.WorkspaceConstants;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import reactor.core.publisher.Flux;

class PersonalMemoryRouteSupportTest {

    @TempDir Path root;

    @Test
    void skipReasons_coverGroupNestedAndMissingCaller() {
        ManagedSessionDto personal = session("s1", "owner", "bot-a", null);
        ManagedSessionDto group = session("s2", "owner", "bot-a", "channel:ch1:group:cid-1:msg:m1");

        assertThat(PersonalMemoryRouteSupport.shouldMount("user-1", personal, false)).isTrue();
        assertThat(PersonalMemoryRouteSupport.skipReason("", personal, false))
                .isEqualTo(PersonalMemoryRouteSupport.SKIP_NO_CALLER);
        assertThat(PersonalMemoryRouteSupport.skipReason("user-1", group, false))
                .isEqualTo(PersonalMemoryRouteSupport.SKIP_GROUP);
        assertThat(PersonalMemoryRouteSupport.skipReason("user-1", personal, true))
                .isEqualTo(PersonalMemoryRouteSupport.SKIP_NESTED);
        assertThat(PersonalMemoryRouteSupport.isGroupSession(group)).isTrue();
        assertThat(PersonalMemoryRouteSupport.isGroupSession(personal)).isFalse();
        assertThat(PersonalMemoryRouteSupport.cacheToken("user-1", personal, false))
                .startsWith("user:");
        assertThat(PersonalMemoryRouteSupport.cacheToken("", personal, false))
                .isEqualTo("skip:" + PersonalMemoryRouteSupport.SKIP_NO_CALLER);
    }

    @Test
    void personalFilesystem_hasNoSessionNamespaceAndSharesAcrossSessionContexts() throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(root);
        AbstractFilesystem fs =
                PersonalMemoryRouteSupport.createPersonalMemoryFilesystem(paths, "bot-a", "user-1");
        assertThat(fs).isInstanceOf(LocalFilesystem.class);
        assertThat(((LocalFilesystem) fs).storageNamespace(RuntimeContext.empty())).isEmpty();

        RuntimeContext s1 = RuntimeContext.builder().userId("user-1").sessionId("sess-1").build();
        RuntimeContext s2 = RuntimeContext.builder().userId("user-1").sessionId("sess-2").build();
        assertThat(fs.write(s1, WorkspaceConstants.MEMORY_MD, "shared-fact").isSuccess()).isTrue();
        assertThat(
                        fs.write(s1, WorkspaceConstants.MEMORY_DIR + "/2027-01-02.md", "ledger")
                                .isSuccess())
                .isTrue();

        assertThat(fs.read(s2, WorkspaceConstants.MEMORY_MD, 0, 0).fileData().content())
                .contains("shared-fact");
        Path onDisk =
                paths.resolveUserBotMemoryPath("bot-a", "user-1")
                        .resolve(WorkspaceConstants.MEMORY_MD);
        assertThat(Files.readString(onDisk)).contains("shared-fact");
        assertThat(onDisk.toString()).doesNotContain("sess-1");
        assertThat(onDisk.toString()).doesNotContain("sess-2");
    }

    @Test
    void rulingA_localRoutesKeepExecuteToolViaRoutedSandboxFilesystem() throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(root);
        Path sessionWs = root.resolve("sessions/s1");
        Files.createDirectories(sessionWs);

        AbstractFilesystem personal =
                PersonalMemoryRouteSupport.createPersonalMemoryFilesystem(paths, "bot-a", "user-1");
        Map<String, AbstractFilesystem> routes = new LinkedHashMap<>();
        PersonalMemoryRouteSupport.putPersonalMemoryRoutes(routes, personal);

        HarnessAgent.Builder b =
                HarnessAgent.builder()
                        .name("pmem-shell")
                        .agentId("pmem-shell-" + UUID.randomUUID())
                        .workspace(sessionWs)
                        .model(stubModel("ok"))
                        .disableMemoryHooks()
                        .stateStore(new io.agentscope.core.state.InMemoryAgentStateStore());
        PersonalMemoryRouteSupport.applyLocalPrimaryWithRoutes(
                b, IsolationScope.SESSION, sessionWs, routes);

        try (HarnessAgent agent = b.build()) {
            AbstractFilesystem fs = agent.getWorkspaceManager().getFilesystem();
            assertThat(fs).isInstanceOf(RoutedSandboxFilesystem.class);
            List<String> tools =
                    agent.getDelegate().getToolkit().getToolSchemas().stream()
                            .map(ToolSchema::getName)
                            .toList();
            assertThat(tools).contains(ShellExecuteTool.NAME);

            RuntimeContext rc =
                    RuntimeContext.builder().userId("user-1").sessionId("sess-old").build();
            agent.getWorkspaceManager()
                    .writeMemoryFileUtf8(rc, WorkspaceConstants.MEMORY_MD, "from-old-session");
            assertThat(agent.getWorkspaceManager().readMemoryMd(rc)).contains("from-old-session");
            Path shared =
                    paths.resolveUserBotMemoryPath("bot-a", "user-1")
                            .resolve(WorkspaceConstants.MEMORY_MD);
            assertThat(shared).exists();
            assertThat(Files.readString(shared)).contains("from-old-session");

            ExecuteResponse exec = ((RoutedSandboxFilesystem) fs).execute(rc, "echo shell-ok", 10);
            assertThat(exec.isSuccess()).isTrue();
            assertThat(exec.output()).contains("shell-ok");
        }
    }

    @Test
    void differentUsersAndBots_doNotShareDirectory() throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(root);
        AbstractFilesystem a1 =
                PersonalMemoryRouteSupport.createPersonalMemoryFilesystem(paths, "bot-a", "user-1");
        AbstractFilesystem a2 =
                PersonalMemoryRouteSupport.createPersonalMemoryFilesystem(paths, "bot-a", "user-2");
        AbstractFilesystem b1 =
                PersonalMemoryRouteSupport.createPersonalMemoryFilesystem(paths, "bot-b", "user-1");
        RuntimeContext rc = RuntimeContext.empty();
        assertThat(a1.write(rc, WorkspaceConstants.MEMORY_MD, "secret-a1").isSuccess()).isTrue();
        assertThat(a2.read(rc, WorkspaceConstants.MEMORY_MD, 0, 0).isSuccess()).isFalse();
        assertThat(b1.read(rc, WorkspaceConstants.MEMORY_MD, 0, 0).isSuccess()).isFalse();
        assertThat(paths.resolveUserBotMemoryPath("bot-a", "user-1"))
                .isNotEqualTo(paths.resolveUserBotMemoryPath("bot-a", "user-2"));
        assertThat(paths.resolveUserBotMemoryPath("bot-a", "user-1"))
                .isNotEqualTo(paths.resolveUserBotMemoryPath("bot-b", "user-1"));
    }

    @Test
    void resolveNestedDelegation_failClosedOnBlankOrError() {
        assertThat(PersonalMemoryRouteSupport.resolveNestedDelegation(null, "s1").skipMount())
                .isTrue();
        assertThat(
                        PersonalMemoryRouteSupport.resolveNestedDelegation((m, path) -> null, "s1")
                                .skipMount())
                .isTrue();
        assertThat(
                        PersonalMemoryRouteSupport.resolveNestedDelegation((m, path) -> "", "s1")
                                .skipMount())
                .isTrue();
        assertThat(
                        PersonalMemoryRouteSupport.resolveNestedDelegation(
                                        (m, path) -> {
                                            throw new RuntimeException("boom");
                                        },
                                        "s1")
                                .skipMount())
                .isTrue();
        assertThat(
                        PersonalMemoryRouteSupport.resolveNestedDelegation(
                                        (m, path) -> "{\"nested\":true}", "s1")
                                .reason())
                .isEqualTo(PersonalMemoryRouteSupport.SKIP_NESTED);
        assertThat(
                        PersonalMemoryRouteSupport.resolveNestedDelegation(
                                        (m, path) -> "{\"nested\":false}", "s1")
                                .skipMount())
                .isFalse();
    }

    @Test
    void selfHostedEnvironment_skipsPersonalMemory() {
        EnvironmentDto selfHosted =
                new EnvironmentDto(
                        "e1",
                        "self",
                        EnvironmentTypes.TYPE_SELF_HOSTED,
                        Map.of(),
                        "o",
                        null,
                        0L,
                        0L,
                        null);
        ManagedSessionDto personal = session("s1", "owner", "bot-a", null);
        assertThat(
                        PersonalMemoryRouteSupport.skipReason(
                                "user-1",
                                personal,
                                new PersonalMemoryRouteSupport.NestedProbe(false, null),
                                selfHosted))
                .isEqualTo(PersonalMemoryRouteSupport.SKIP_SELF_HOSTED);
    }

    private static ManagedSessionDto session(
            String id, String ownerId, String agentId, String externalKey) {
        return new ManagedSessionDto(
                id,
                ownerId,
                agentId,
                ownerId,
                1,
                "agent",
                null,
                null,
                externalKey,
                List.of(),
                List.of(),
                List.of(),
                "active",
                null,
                0L,
                0L,
                null);
    }

    private static Model stubModel(String assistantText) {
        Model model = mock(Model.class);
        when(model.getModelName()).thenReturn("stub-model");
        ChatResponse chunk =
                new ChatResponse(
                        "stub-id",
                        List.of(TextBlock.builder().text(assistantText).build()),
                        null,
                        Map.of(),
                        "stop");
        when(model.stream(anyList(), any(), any())).thenReturn(Flux.just(chunk));
        return model;
    }

    @Test
    void putReferenceRoutesMountsOnlyReferences() throws Exception {
        Path root = Files.createTempDirectory("refs-fs");
        SharedWorkspacePaths paths = new SharedWorkspacePaths(root);
        var fs = PersonalMemoryRouteSupport.createReferencesFilesystem(paths, "bot-a", "user-1");
        Map<String, AbstractFilesystem> routes = new HashMap<>();
        PersonalMemoryRouteSupport.putReferenceRoutes(routes, fs);
        assertThat(routes.keySet()).containsExactly("references/");
        assertThat(
                        Files.isDirectory(
                                paths.resolveUserBotMemoryPath("bot-a", "user-1")
                                        .resolve("references")))
                .isTrue();
    }

    @Test
    void putPersonalMemoryRoutesIncludesReferences() throws Exception {
        Path root = Files.createTempDirectory("mem-fs");
        SharedWorkspacePaths paths = new SharedWorkspacePaths(root);
        var fs =
                PersonalMemoryRouteSupport.createPersonalMemoryFilesystem(paths, "bot-a", "user-1");
        Map<String, AbstractFilesystem> routes = new HashMap<>();
        PersonalMemoryRouteSupport.putPersonalMemoryRoutes(routes, fs);
        assertThat(routes.keySet()).contains("references/");
    }
}
