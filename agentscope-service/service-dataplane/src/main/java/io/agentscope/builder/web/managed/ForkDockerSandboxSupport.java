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

import io.agentscope.builder.web.config.ExplicitEndpointValidation;
import io.agentscope.harness.agent.HarnessAgent;
import io.agentscope.harness.agent.IsolationScope;
import io.agentscope.harness.agent.sandbox.impl.docker.DockerFilesystemSpec;
import io.agentscope.harness.agent.sandbox.impl.docker.DockerSandboxClientOptions;
import io.agentscope.harness.agent.sandbox.snapshot.LocalSnapshotSpec;
import java.lang.reflect.Field;
import java.nio.file.Path;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/**
 * Fork-only Docker sandbox wiring for local development. Managed {@code type=sandbox} stays on E2B
 * unless the environment config or {@code BUILDER_SANDBOX_BACKEND} selects Docker.
 */
public final class ForkDockerSandboxSupport {

    public static final String DEFAULT_IMAGE = "agentscope-python-sandbox:local";

    private ForkDockerSandboxSupport() {}

    public static boolean enabled(Map<String, Object> config) {
        String fromConfig = stringConfig(config, "backend");
        if (fromConfig != null && !fromConfig.isBlank()) {
            return "docker".equals(fromConfig.trim().toLowerCase(Locale.ROOT));
        }
        String fromEnv = System.getenv("BUILDER_SANDBOX_BACKEND");
        return fromEnv != null && "docker".equals(fromEnv.trim().toLowerCase(Locale.ROOT));
    }

    public static boolean enabled(EnvironmentDto environment) {
        return environment != null
                && EnvironmentTypes.TYPE_SANDBOX.equalsIgnoreCase(environment.type())
                && enabled(environment.config());
    }

    public static void apply(
            HarnessAgent.Builder builder, EnvironmentDto environment, Path workspace) {
        apply(builder, environment == null ? Map.of() : environment.config(), workspace, null);
    }

    public static void apply(
            HarnessAgent.Builder builder,
            EnvironmentDto environment,
            Path workspace,
            String sandboxToolToken) {
        apply(
                builder,
                environment == null ? Map.of() : environment.config(),
                workspace,
                sandboxToolToken);
    }

    public static void apply(
            HarnessAgent.Builder builder, Map<String, Object> config, Path workspace) {
        apply(builder, config, workspace, null);
    }

    public static void apply(
            HarnessAgent.Builder builder,
            Map<String, Object> config,
            Path workspace,
            String sandboxToolToken) {
        if (!enabled(config)) {
            return;
        }
        IsolationScope scope = IsolationScope.SESSION;
        if (config != null && config.get("isolationScope") != null) {
            try {
                scope =
                        IsolationScope.valueOf(
                                String.valueOf(config.get("isolationScope"))
                                        .trim()
                                        .toUpperCase(Locale.ROOT));
            } catch (IllegalArgumentException ignored) {
                scope = IsolationScope.SESSION;
            }
        }
        String volume =
                ExplicitEndpointValidation.requireNonBlank(
                        "BUILDER_DOCKER_SANDBOX_VOLUME (or environment config volume)",
                        firstNonBlank(
                                stringConfig(config, "volume"),
                                System.getenv("BUILDER_DOCKER_SANDBOX_VOLUME")));
        String proxyUrl =
                ExplicitEndpointValidation.requireHttpUrl(
                        "BUILDER_SANDBOX_TOOL_PROXY_URL (or environment config toolProxyUrl)",
                        firstNonBlank(
                                stringConfig(config, "toolProxyUrl"),
                                System.getenv("BUILDER_SANDBOX_TOOL_PROXY_URL")));
        DockerFilesystemSpec spec =
                buildSpec(
                        workspace,
                        config,
                        firstNonBlank(
                                stringConfig(config, "image"),
                                System.getenv("BUILDER_DOCKER_SANDBOX_IMAGE"),
                                DEFAULT_IMAGE),
                        volume,
                        scope);
        attachToolProxy(spec, proxyUrl, sandboxToolToken);
        attachToolchainMounts(spec);
        builder.filesystem(spec);
    }

    public static DockerFilesystemSpec buildSpec(
            Path workspace, Map<String, Object> config, String image, String volume) {
        return buildSpec(workspace, config, image, volume, IsolationScope.SESSION);
    }

    static DockerFilesystemSpec buildSpec(
            Path workspace,
            Map<String, Object> config,
            String image,
            String volume,
            IsolationScope scope) {
        DockerFilesystemSpec spec =
                new DockerFilesystemSpec()
                        .image(firstNonBlank(image, DEFAULT_IMAGE))
                        .workspaceRoot("/workspace")
                        .snapshotSpec(
                                new LocalSnapshotSpec(
                                        Path.of(
                                                System.getProperty("java.io.tmpdir"),
                                                "as-docker-snapshots")));
        if (volume != null && !volume.isBlank()) {
            spec.additionalRunArgs("-v", volume.trim() + ":/data");
            String subpath = volumeSubpath(workspace);
            if (subpath != null) {
                spec.additionalRunArgs(
                        "--mount",
                        "type=volume,source="
                                + volume.trim()
                                + ",target=/workspace,volume-subpath="
                                + subpath);
            }
        }
        spec.isolationScope(scope == null ? IsolationScope.SESSION : scope);
        String network =
                ExplicitEndpointValidation.requireNonBlank(
                        "BUILDER_DOCKER_SANDBOX_NETWORK (or environment config network)",
                        firstNonBlank(
                                stringConfig(config, "network"),
                                System.getenv("BUILDER_DOCKER_SANDBOX_NETWORK")));
        spec.network(network);
        return spec;
    }

    static final String DEFAULT_TOOLCHAIN_HOST_ROOT = "/workspace/agentscope-toolchains";
    static final String CONTAINER_TOOLCHAIN_ROOT = "/opt/toolchains";
    private static final List<String> TOOLCHAIN_LANGS =
            List.of("python", "jdk", "maven", "go", "node");

    /**
     * Passes configured read-only toolchain mounts into the sibling Docker sandbox. Host paths are
     * required because the Docker daemon resolves bind sources on the host.
     */
    static void attachToolchainMounts(DockerFilesystemSpec spec) {
        if (spec == null) {
            return;
        }
        String configured =
                firstNonBlank(
                        System.getenv("BUILDER_RUNTIME_TOOLCHAIN_DIRS"),
                        System.getenv("BUILDER_PYTHON_BIN_DIR"));
        String hostRoot =
                firstNonBlank(
                        System.getenv("BUILDER_RUNTIME_TOOLCHAIN_HOST_ROOT"),
                        DEFAULT_TOOLCHAIN_HOST_ROOT);
        attachToolchainMounts(spec, hostRoot, configured);
    }

    static void attachToolchainMounts(
            DockerFilesystemSpec spec, String hostRoot, String configuredDirs) {
        if (spec == null || hostRoot == null || hostRoot.isBlank()) {
            return;
        }
        if (configuredDirs == null || configuredDirs.isBlank()) {
            return;
        }
        Set<String> langs = new LinkedHashSet<>();
        for (String token : configuredDirs.split("[:,;]+")) {
            String lang = languageOf(token.trim());
            if (lang != null) {
                langs.add(lang);
            }
        }
        String root = hostRoot.trim();
        while (root.endsWith("/") && root.length() > 1) {
            root = root.substring(0, root.length() - 1);
        }
        for (String lang : langs) {
            spec.additionalRunArgs(
                    "-v", root + "/" + lang + ":" + CONTAINER_TOOLCHAIN_ROOT + "/" + lang + ":ro");
        }
    }

    static String languageOf(String binDir) {
        if (binDir == null || binDir.isBlank()) {
            return null;
        }
        Path p = Path.of(binDir).normalize();
        Path name = p.getFileName();
        if (name != null && "bin".equals(name.toString())) {
            p = p.getParent();
            name = p == null ? null : p.getFileName();
        }
        if (name == null) {
            return null;
        }
        String lang = name.toString();
        return TOOLCHAIN_LANGS.contains(lang) ? lang : null;
    }

    public static void attachToolProxy(DockerFilesystemSpec spec, String proxyUrl, String token) {
        if (spec == null) {
            return;
        }
        String url =
                ExplicitEndpointValidation.requireHttpUrl(
                        "BUILDER_SANDBOX_TOOL_PROXY_URL (or environment config toolProxyUrl)",
                        proxyUrl);
        spec.additionalRunArgs("-e", "AGENTSCOPE_TOOL_PROXY_URL=" + url);
        if (token != null && !token.isBlank()) {
            spec.additionalRunArgs("-e", "AGENTSCOPE_TOOL_TOKEN=" + token);
        }
        spec.additionalRunArgs("-e", "PYTHONPATH=/opt/agentscope");
    }

    public static String networkOf(DockerFilesystemSpec spec) {
        return optionsOf(spec).getNetwork();
    }

    static String volumeSubpath(Path workspace) {
        if (workspace == null) {
            return null;
        }
        String raw = workspace.toString().replace('\\', '/');
        String normalized =
                raw.startsWith("/")
                        ? raw
                        : workspace.toAbsolutePath().normalize().toString().replace('\\', '/');
        if (normalized.startsWith("/data/")) {
            return normalized.substring("/data/".length());
        }
        int idx = normalized.indexOf("/workspaces/");
        return idx >= 0 ? normalized.substring(idx + 1) : null;
    }

    public static String imageOf(DockerFilesystemSpec spec) {
        return optionsOf(spec).getImage();
    }

    public static String workspaceRootOf(DockerFilesystemSpec spec) {
        return optionsOf(spec).getWorkspaceRoot();
    }

    public static List<String> runArgsOf(DockerFilesystemSpec spec) {
        return optionsOf(spec).getAdditionalRunArgs();
    }

    private static DockerSandboxClientOptions optionsOf(DockerFilesystemSpec spec) {
        try {
            Field field = DockerFilesystemSpec.class.getDeclaredField("options");
            field.setAccessible(true);
            return (DockerSandboxClientOptions) field.get(spec);
        } catch (ReflectiveOperationException ex) {
            throw new IllegalStateException("Unable to inspect Docker sandbox options", ex);
        }
    }

    private static String stringConfig(Map<String, Object> config, String key) {
        if (config == null) {
            return null;
        }
        Object value = config.get(key);
        return value == null ? null : String.valueOf(value);
    }

    private static String firstNonBlank(String... values) {
        if (values == null) {
            return null;
        }
        for (String value : values) {
            if (value != null && !value.isBlank()) {
                return value.trim();
            }
        }
        return null;
    }
}
