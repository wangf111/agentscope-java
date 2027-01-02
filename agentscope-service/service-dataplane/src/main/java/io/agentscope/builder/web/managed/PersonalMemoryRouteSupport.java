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

import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import io.agentscope.harness.agent.IsolationScope;
import io.agentscope.harness.agent.filesystem.AbstractFilesystem;
import io.agentscope.harness.agent.filesystem.RoutedSandboxFilesystem;
import io.agentscope.harness.agent.filesystem.local.LocalFilesystem;
import io.agentscope.harness.agent.filesystem.sandbox.AbstractSandboxFilesystem;
import io.agentscope.harness.agent.filesystem.spec.LocalFilesystemSpec;
import io.agentscope.harness.agent.workspace.WorkspaceConstants;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Mounts cross-session personal {@code MEMORY.md} + {@code memory/} for one real user + one Bot.
 *
 * <p>Reuses harness {@link RoutedSandboxFilesystem} / {@code filesystemRoute} backends. Does not
 * introduce tables, request paths, or middleware. Route backends are plain {@link LocalFilesystem}
 * instances constructed without a namespace factory so memory is not split again by session.
 */
public final class PersonalMemoryRouteSupport {

    private static final Logger log = LoggerFactory.getLogger(PersonalMemoryRouteSupport.class);

    public static final String SKIP_NO_CALLER = "no_caller_user";
    public static final String SKIP_GROUP = "group_or_dingtalk_group";
    public static final String SKIP_NESTED = "subsession_or_a2a_delegation";
    public static final String SKIP_NESTED_UNKNOWN = "subsession_or_a2a_delegation";
    public static final String SKIP_SELF_HOSTED = "self_hosted_environment";
    public static final String MOUNTED = "mounted";

    private PersonalMemoryRouteSupport() {}

    /** Group / DingTalk group sessions never share personal memory. */
    public static boolean isGroupSession(ManagedSessionDto session) {
        if (session == null) {
            return false;
        }
        String ext = session.externalKey();
        if (ext == null || ext.isBlank()) {
            return false;
        }
        String trimmed = ext.trim();
        return (trimmed.startsWith("channel:") && trimmed.contains(":group:"))
                || trimmed.contains("|group|");
    }

    /** Nested-delegation probe outcome for personal-memory mounting. */
    public record NestedProbe(boolean skipMount, String reason) {}

    /**
     * Fail-closed nested probe for personal memory. {@code isNestedDelegationSession} returns
     * false when the control-plane call fails, which would incorrectly mount personal memory on
     * a child session. Unknown / blank / exception → skip mounting.
     */
    public static NestedProbe resolveNestedDelegation(
            java.util.function.BiFunction<String, String, String> availableBotsGet,
            String sessionId) {
        if (sessionId == null || sessionId.isBlank()) {
            return new NestedProbe(true, SKIP_NESTED_UNKNOWN);
        }
        if (availableBotsGet == null) {
            return new NestedProbe(true, SKIP_NESTED_UNKNOWN);
        }
        try {
            String raw =
                    availableBotsGet.apply(
                            "GET", "/api/internal/sessions/" + sessionId + "/available-bots");
            if (raw == null || raw.isBlank()) {
                return new NestedProbe(true, SKIP_NESTED_UNKNOWN);
            }
            com.fasterxml.jackson.databind.JsonNode node =
                    new com.fasterxml.jackson.databind.ObjectMapper().readTree(raw);
            if (node.path("nested").asBoolean(false)) {
                return new NestedProbe(true, SKIP_NESTED);
            }
            // Explicit nested=false (or absent treated as false only when JSON parsed)
            return new NestedProbe(false, null);
        } catch (Exception ex) {
            return new NestedProbe(true, SKIP_NESTED_UNKNOWN);
        }
    }

    public static boolean isSelfHostedEnvironment(EnvironmentDto environment) {
        if (environment == null || environment.type() == null) {
            return false;
        }
        return EnvironmentTypes.TYPE_SELF_HOSTED.equalsIgnoreCase(environment.type().trim());
    }

    /**
     * Whether personal memory routes should be mounted for this turn/session.
     *
     * @param callerUserId control-plane real user id; blank means unidentified
     * @param session managed session (for group externalKey detection)
     * @param nestedDelegation true for Bot-delegation / A2A child sessions
     */
    public static boolean shouldMount(
            String callerUserId, ManagedSessionDto session, boolean nestedDelegation) {
        return skipReason(callerUserId, session, nestedDelegation) == null;
    }

    /**
     * @return null when mounting is allowed; otherwise a stable skip reason for logs / evidence
     */
    public static String skipReason(
            String callerUserId, ManagedSessionDto session, boolean nestedDelegation) {
        return skipReason(
                callerUserId,
                session,
                nestedDelegation
                        ? new NestedProbe(true, SKIP_NESTED)
                        : new NestedProbe(false, null),
                null);
    }

    public static String skipReason(
            String callerUserId,
            ManagedSessionDto session,
            NestedProbe nested,
            EnvironmentDto environment) {
        if (nested != null && nested.skipMount()) {
            return nested.reason() != null ? nested.reason() : SKIP_NESTED;
        }
        if (isGroupSession(session)) {
            return SKIP_GROUP;
        }
        if (isSelfHostedEnvironment(environment)) {
            return SKIP_SELF_HOSTED;
        }
        if (callerUserId == null || callerUserId.isBlank()) {
            return SKIP_NO_CALLER;
        }
        return null;
    }

    /** Cache-key token so agents with different personal-memory scopes are not reused. */
    public static String cacheToken(
            String callerUserId, ManagedSessionDto session, boolean nestedDelegation) {
        String skip = skipReason(callerUserId, session, nestedDelegation);
        if (skip != null) {
            return "skip:" + skip;
        }
        return "user:" + SharedWorkspacePaths.stableKey(callerUserId.trim());
    }

    /**
     * Creates a no-namespace {@link LocalFilesystem} rooted at the user+Bot memory directory,
     * ensuring {@code memory/} exists.
     */
    public static AbstractFilesystem createPersonalMemoryFilesystem(
            SharedWorkspacePaths sharedWorkspacePaths, String botId, String callerUserId)
            throws IOException {
        Path root = sharedWorkspacePaths.resolveUserBotMemoryPath(botId, callerUserId.trim());
        Files.createDirectories(root.resolve(WorkspaceConstants.MEMORY_DIR));
        Files.createDirectories(root.resolve("references"));
        // Direct construction, no NamespaceFactory — avoids a second session split.
        // virtualMode/SANDBOXED so routed keys like "/MEMORY.md" stay under this root
        // (UNRESTRICTED would treat a leading slash as a host-absolute path).
        return new LocalFilesystem(root, true, 10, null);
    }

    public static void putPersonalMemoryRoutes(
            Map<String, AbstractFilesystem> routes, AbstractFilesystem personalFs) {
        Objects.requireNonNull(routes, "routes");
        Objects.requireNonNull(personalFs, "personalFs");
        routes.put(WorkspaceConstants.MEMORY_MD, personalFs);
        routes.put(WorkspaceConstants.MEMORY_DIR + "/", personalFs);
        routes.put("references/", personalFs);
    }

    /** Mount only {@code references/} for nested delegation sessions (memory stays skipped). */
    public static void putReferenceRoutes(
            Map<String, AbstractFilesystem> routes, AbstractFilesystem personalFs) {
        Objects.requireNonNull(routes, "routes");
        Objects.requireNonNull(personalFs, "personalFs");
        routes.put("references/", personalFs);
    }

    public static AbstractFilesystem createReferencesFilesystem(
            SharedWorkspacePaths sharedWorkspacePaths, String botId, String callerUserId)
            throws IOException {
        Path root = sharedWorkspacePaths.resolveUserBotMemoryPath(botId, callerUserId.trim());
        Files.createDirectories(root.resolve("references"));
        return new LocalFilesystem(root, true, 10, null);
    }

    public static void putMemoryStoreRoutes(
            Map<String, AbstractFilesystem> routes, List<MemoryStoreFilesystem> stores) {
        if (stores == null || stores.isEmpty()) {
            return;
        }
        for (MemoryStoreFilesystem storeFs : stores) {
            routes.put(MemoryStoreFilesystem.routePrefix(storeFs.storeName()), storeFs);
        }
    }

    /**
     * Local-mode mount that keeps Shell: build the usual {@link LocalFilesystemSpec} primary, then
     * wrap with existing {@link RoutedSandboxFilesystem} (same wrapper sandbox mode uses for
     * routes). Mutually exclusive with {@code Builder.filesystem(LocalFilesystemSpec)} + bare
     * {@code filesystemRoute} which would become {@code CompositeFilesystem} and drop Shell.
     */
    public static void applyLocalPrimaryWithRoutes(
            io.agentscope.harness.agent.HarnessAgent.Builder builder,
            IsolationScope scope,
            Path sessionWorkspace,
            Map<String, AbstractFilesystem> routes) {
        Objects.requireNonNull(builder, "builder");
        IsolationScope effective = scope != null ? scope : IsolationScope.SESSION;
        LocalFilesystemSpec spec = new LocalFilesystemSpec().isolationScope(effective);
        if (sessionWorkspace != null) {
            spec.project(sessionWorkspace);
        }
        Path workspace = sessionWorkspace != null ? sessionWorkspace : Path.of("").toAbsolutePath();
        AbstractFilesystem primary = spec.toFilesystem(workspace, effective.toNamespaceFactory());
        if (!(primary instanceof AbstractSandboxFilesystem shellPrimary)) {
            throw new IllegalStateException(
                    "LocalFilesystemSpec primary must be shell-capable for"
                            + " RoutedSandboxFilesystem");
        }
        Map<String, AbstractFilesystem> effectiveRoutes =
                routes == null || routes.isEmpty()
                        ? Map.of()
                        : Map.copyOf(new LinkedHashMap<>(routes));
        if (effectiveRoutes.isEmpty()) {
            builder.filesystem(spec);
            return;
        }
        builder.abstractFilesystem(new RoutedSandboxFilesystem(shellPrimary, effectiveRoutes));
        log.info(
                "personal_memory_fs routes_applied mode=local shell=kept via"
                        + " RoutedSandboxFilesystem routeCount={}",
                effectiveRoutes.size());
    }

    public static void logDecision(
            String sessionId, String agentId, String decision, String detail) {
        log.info(
                "personal_memory_fs sessionId={} agentId={} decision={} detail={}",
                sessionId,
                agentId,
                decision,
                detail == null ? "" : detail);
    }
}
