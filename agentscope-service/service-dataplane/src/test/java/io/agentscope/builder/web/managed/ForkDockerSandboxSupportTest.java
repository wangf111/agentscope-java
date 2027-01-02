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

import io.agentscope.builder.web.config.BuilderE2bProperties;
import io.agentscope.harness.agent.HarnessAgent;
import io.agentscope.harness.agent.sandbox.impl.docker.DockerFilesystemSpec;
import java.nio.file.Path;
import java.util.Map;
import java.util.Optional;
import org.junit.jupiter.api.Test;

class ForkDockerSandboxSupportTest {

    @Test
    void dockerBackendIsDetectedFromEnvironmentConfig() {
        assertThat(ForkDockerSandboxSupport.enabled(Map.of("backend", "docker"))).isTrue();
        assertThat(ForkDockerSandboxSupport.enabled(Map.of("backend", "e2b"))).isFalse();
        assertThat(ForkDockerSandboxSupport.enabled(Map.of())).isFalse();
    }

    @Test
    void dockerSandboxSpecUsesPythonImageAndSharedWorkspaceVolume() {
        Path workspace = Path.of("/data/workspaces/sessions/owner/session");
        DockerFilesystemSpec spec =
                ForkDockerSandboxSupport.buildSpec(
                        workspace,
                        Map.of(
                                "backend",
                                "docker",
                                "image",
                                "agentscope-python-sandbox:local",
                                "network",
                                "test-sandbox-net"),
                        "agentscope-python-sandbox:local",
                        "agentscope-service_data-workspaces");

        assertThat(spec).isInstanceOf(DockerFilesystemSpec.class);
        assertThat(ForkDockerSandboxSupport.imageOf(spec))
                .isEqualTo("agentscope-python-sandbox:local");
        assertThat(ForkDockerSandboxSupport.workspaceRootOf(spec)).isEqualTo("/workspace");
        assertThat(ForkDockerSandboxSupport.runArgsOf(spec))
                .contains(
                        "-v",
                        "agentscope-service_data-workspaces:/data",
                        "--mount",
                        "type=volume,source=agentscope-service_data-workspaces,target=/workspace,volume-subpath=workspaces/sessions/owner/session");
    }

    @Test
    void dockerSandboxJoinsComposeNetworkAndInjectsToolProxyEnv() {
        Path workspace = Path.of("/data/workspaces/sessions/owner/session");
        DockerFilesystemSpec spec =
                ForkDockerSandboxSupport.buildSpec(
                        workspace,
                        Map.of("backend", "docker", "network", "test-sandbox-net"),
                        "agentscope-python-sandbox:local",
                        "agentscope-service_data-workspaces");
        ForkDockerSandboxSupport.attachToolProxy(spec, "http://data:8082", "sandbox-token-1");

        assertThat(ForkDockerSandboxSupport.networkOf(spec)).isEqualTo("test-sandbox-net");
        assertThat(ForkDockerSandboxSupport.runArgsOf(spec))
                .contains(
                        "-e",
                        "AGENTSCOPE_TOOL_PROXY_URL=http://data:8082",
                        "-e",
                        "AGENTSCOPE_TOOL_TOKEN=sandbox-token-1");
    }

    @Test
    void sandboxEnvironmentWithDockerBackendDoesNotRequireE2bKey() {
        EnvironmentSpecFactory factory =
                new EnvironmentSpecFactory(
                        Optional.empty(), Optional.empty(), new BuilderE2bProperties());
        HarnessAgent.Builder builder = HarnessAgent.builder();

        factory.applyEnvironment(
                builder,
                new EnvironmentDto(
                        "env_docker",
                        "local-docker",
                        "sandbox",
                        Map.of(
                                "backend", "docker",
                                "volume", "test_data-workspaces",
                                "network", "test-sandbox-net",
                                "toolProxyUrl", "http://data.test:8082"),
                        "owner",
                        null,
                        0,
                        0,
                        null));
    }

    @Test
    void dockerSandboxFailsFastWhenExplicitVolumeNetworkOrProxyUrlMissing() {
        HarnessAgent.Builder builder = HarnessAgent.builder();
        Path workspace = Path.of("/data/workspaces/sessions/owner/session");
        org.assertj.core.api.Assertions.assertThatThrownBy(
                        () ->
                                ForkDockerSandboxSupport.apply(
                                        builder, Map.of("backend", "docker"), workspace, "tok"))
                .isInstanceOf(IllegalStateException.class);
        org.assertj.core.api.Assertions.assertThatThrownBy(
                        () ->
                                ForkDockerSandboxSupport.attachToolProxy(
                                        ForkDockerSandboxSupport.buildSpec(
                                                workspace,
                                                Map.of("backend", "docker", "network", "test-net"),
                                                "agentscope-python-sandbox:local",
                                                "test-vol"),
                                        "",
                                        "tok"))
                .isInstanceOf(IllegalStateException.class);
    }

    @Test
    void dockerSandboxMountsConfiguredToolchainsReadOnly(@org.junit.jupiter.api.io.TempDir Path tmp)
            throws Exception {
        DockerFilesystemSpec spec =
                ForkDockerSandboxSupport.buildSpec(
                        Path.of("/data/workspaces/sessions/owner/session"),
                        Map.of("backend", "docker", "network", "test-sandbox-net"),
                        "agentscope-python-sandbox:local",
                        "agentscope-service_data-workspaces");
        ForkDockerSandboxSupport.attachToolchainMounts(
                spec,
                "/workspace/agentscope-toolchains",
                "/opt/toolchains/python/bin:/opt/toolchains/jdk/bin,/opt/toolchains/go/bin;/opt/toolchains/node/bin:/opt/toolchains/maven/bin");
        assertThat(ForkDockerSandboxSupport.runArgsOf(spec))
                .contains(
                        "-v",
                        "/workspace/agentscope-toolchains/python:/opt/toolchains/python:ro",
                        "/workspace/agentscope-toolchains/jdk:/opt/toolchains/jdk:ro",
                        "/workspace/agentscope-toolchains/go:/opt/toolchains/go:ro",
                        "/workspace/agentscope-toolchains/node:/opt/toolchains/node:ro",
                        "/workspace/agentscope-toolchains/maven:/opt/toolchains/maven:ro");
        assertThat(ForkDockerSandboxSupport.runArgsOf(spec)).allMatch(arg -> !arg.endsWith(":rw"));
    }

    @Test
    void dockerSandboxSkipsToolchainMountsWhenNoneConfigured() {
        DockerFilesystemSpec spec =
                ForkDockerSandboxSupport.buildSpec(
                        Path.of("/data/workspaces/sessions/owner/session"),
                        Map.of("backend", "docker", "network", "test-sandbox-net"),
                        "agentscope-python-sandbox:local",
                        "agentscope-service_data-workspaces");
        ForkDockerSandboxSupport.attachToolchainMounts(
                spec, "/workspace/agentscope-toolchains", "");
        assertThat(ForkDockerSandboxSupport.runArgsOf(spec))
                .noneMatch(arg -> arg.contains("/opt/toolchains/"));
    }
}
