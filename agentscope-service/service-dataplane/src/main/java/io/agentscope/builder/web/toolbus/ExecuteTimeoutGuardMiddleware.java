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
package io.agentscope.builder.web.toolbus;

import io.agentscope.builder.web.managed.ManagedTurnContext;
import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.middleware.MiddlewareBase;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.function.Function;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;

/**
 * Enforces configurable global and per-Bot command timeout caps on {@code execute} tool calls in
 * the data plane (without modifying upstream {@code agentscope-harness}) and prepends configured
 * pre-provisioned runtime toolchain {@code bin} directories onto {@code PATH} in order.
 *
 * <p>Default global bounds are sized for general-purpose development workloads (600s default /
 * 3600s max) while preserving GNU {@code timeout -k 5} infinite-loop protection and full
 * process-group termination.
 */
@Component
public class ExecuteTimeoutGuardMiddleware implements MiddlewareBase {

    private static final Logger log = LoggerFactory.getLogger(ExecuteTimeoutGuardMiddleware.class);
    static final String EXECUTE_TOOL_NAME = "execute";
    static final int OUTER_GRACE_SECONDS = 10;
    static final int KILL_AFTER_SECONDS = 5;

    /** Global default command timeout (10 min): covers compiles, dependency installs, and tests. */
    public static final int DEFAULT_TIMEOUT_SECONDS = 600;

    /** Global hard ceiling (60 min): covers cold multi-module builds and heavy test suites. */
    public static final int DEFAULT_MAX_TIMEOUT_SECONDS = 3600;

    public record TimeoutBounds(int defaultSeconds, int maxSeconds) {
        public TimeoutBounds {
            maxSeconds = Math.max(1, maxSeconds);
            defaultSeconds = Math.min(maxSeconds, Math.max(1, defaultSeconds));
        }
    }

    private final boolean enabled;
    private final TimeoutBounds globalBounds;
    private final Map<String, TimeoutBounds> perBotBounds;
    private final boolean posixHost;
    private final List<String> toolchainBinDirs;
    private SharedWorkspacePaths workspacePaths;
    private boolean bwrapAvailable;

    public ExecuteTimeoutGuardMiddleware() {
        this(
                true,
                DEFAULT_TIMEOUT_SECONDS,
                DEFAULT_MAX_TIMEOUT_SECONDS,
                isPosixOs(),
                List.of(),
                Map.of());
    }

    @Autowired
    public ExecuteTimeoutGuardMiddleware(
            @Value("${builder.dataplane.execute.timeout-guard-enabled:true}") boolean enabled,
            @Value(
                            "${builder.dataplane.execute.default-timeout-seconds:"
                                    + "${BUILDER_EXECUTE_DEFAULT_TIMEOUT_SECONDS:600}}")
                    int defaultTimeoutSeconds,
            @Value(
                            "${builder.dataplane.execute.max-timeout-seconds:"
                                    + "${BUILDER_EXECUTE_MAX_TIMEOUT_SECONDS:3600}}")
                    int maxTimeoutSeconds,
            @Value(
                            "${builder.dataplane.execute.toolchain-dirs:"
                                    + "${BUILDER_RUNTIME_TOOLCHAIN_DIRS:}}")
                    String configuredToolchainDirs,
            @Value("${builder.dataplane.execute.python-bin-dir:${BUILDER_PYTHON_BIN_DIR:}}")
                    String legacyPythonBinDir,
            @Value(
                            "${builder.dataplane.execute.bot-timeouts:"
                                    + "${BUILDER_EXECUTE_BOT_TIMEOUTS:}}")
                    String configuredBotTimeouts) {
        this(
                enabled,
                defaultTimeoutSeconds,
                maxTimeoutSeconds,
                isPosixOs(),
                resolveToolchainBinDirs(configuredToolchainDirs, legacyPythonBinDir),
                parseBotTimeouts(configuredBotTimeouts, maxTimeoutSeconds));
    }

    ExecuteTimeoutGuardMiddleware(
            boolean enabled, int defaultTimeoutSeconds, int maxTimeoutSeconds, boolean posixHost) {
        this(enabled, defaultTimeoutSeconds, maxTimeoutSeconds, posixHost, List.of(), Map.of());
    }

    ExecuteTimeoutGuardMiddleware(
            boolean enabled,
            int defaultTimeoutSeconds,
            int maxTimeoutSeconds,
            boolean posixHost,
            List<String> toolchainBinDirs,
            Map<String, TimeoutBounds> perBotBounds) {
        this.enabled = enabled;
        this.globalBounds = new TimeoutBounds(defaultTimeoutSeconds, maxTimeoutSeconds);
        this.posixHost = posixHost;
        List<String> cleanedDirs = new ArrayList<>();
        if (toolchainBinDirs != null) {
            for (String d : toolchainBinDirs) {
                if (d != null && !d.isBlank()) {
                    cleanedDirs.add(d.trim());
                }
            }
        }
        this.toolchainBinDirs = Collections.unmodifiableList(cleanedDirs);
        this.perBotBounds =
                perBotBounds == null
                        ? Map.of()
                        : Collections.unmodifiableMap(new LinkedHashMap<>(perBotBounds));
        if (!this.toolchainBinDirs.isEmpty() || !this.perBotBounds.isEmpty()) {
            log.info(
                    "ExecuteTimeoutGuardMiddleware active: defaultTimeout={}s, maxTimeout={}s,"
                            + " toolchainDirs={}, perBotOverrides={}",
                    this.globalBounds.defaultSeconds(),
                    this.globalBounds.maxSeconds(),
                    this.toolchainBinDirs,
                    this.perBotBounds.size());
        }
    }

    @Autowired(required = false)
    public void setWorkspacePaths(SharedWorkspacePaths workspacePaths) {
        this.workspacePaths = workspacePaths;
        this.bwrapAvailable = Files.isExecutable(Path.of("/usr/bin/bwrap"));
    }

    void configureSessionPathsForTests(
            SharedWorkspacePaths workspacePaths, boolean bwrapAvailable) {
        this.workspacePaths = workspacePaths;
        this.bwrapAvailable = bwrapAvailable;
    }

    public TimeoutBounds globalBounds() {
        return globalBounds;
    }

    public List<String> toolchainBinDirs() {
        return toolchainBinDirs;
    }

    public TimeoutBounds resolveBoundsFor(Agent agent, RuntimeContext ctx) {
        if (perBotBounds.isEmpty()) {
            return globalBounds;
        }
        if (agent != null) {
            TimeoutBounds byId = lookupBotBounds(agent.getAgentId());
            if (byId != null) return byId;
            TimeoutBounds byName = lookupBotBounds(agent.getName());
            if (byName != null) return byName;
        }
        if (ctx != null) {
            try {
                ManagedTurnContext mtc = ctx.get(ManagedTurnContext.class);
                if (mtc != null && mtc.scope() != null) {
                    TimeoutBounds byTask = lookupBotBounds(mtc.scope().agentTaskId());
                    if (byTask != null) return byTask;
                }
            } catch (Exception ignored) {
                // RuntimeContext may not carry ManagedTurnContext in unit tests or ad-hoc runs.
            }
        }
        return globalBounds;
    }

    private TimeoutBounds lookupBotBounds(String key) {
        if (key == null || key.isBlank()) return null;
        return perBotBounds.get(key.trim());
    }

    @Override
    public Flux<AgentEvent> onActing(
            Agent agent,
            RuntimeContext ctx,
            ActingInput input,
            Function<ActingInput, Flux<AgentEvent>> next) {
        if (!enabled || input == null || input.toolCalls() == null || input.toolCalls().isEmpty()) {
            return next.apply(input);
        }
        TimeoutBounds bounds = resolveBoundsFor(agent, ctx);
        boolean modified = false;
        List<ToolUseBlock> rewritten = new ArrayList<>(input.toolCalls().size());
        for (ToolUseBlock call : input.toolCalls()) {
            if (call != null && EXECUTE_TOOL_NAME.equals(call.getName())) {
                rewritten.add(guardExecuteCall(call, bounds, ctx));
                modified = true;
            } else {
                rewritten.add(call);
            }
        }
        return next.apply(modified ? new ActingInput(rewritten) : input);
    }

    ToolUseBlock guardExecuteCall(ToolUseBlock call) {
        return guardExecuteCall(call, globalBounds);
    }

    ToolUseBlock guardExecuteCall(ToolUseBlock call, TimeoutBounds bounds) {
        return guardExecuteCall(call, bounds, null);
    }

    ToolUseBlock guardExecuteCall(ToolUseBlock call, TimeoutBounds bounds, RuntimeContext ctx) {
        Map<String, Object> orig = call.getInput() == null ? Map.of() : call.getInput();
        Map<String, Object> updated = new LinkedHashMap<>(orig);

        int effectiveTimeout = resolveCappedTimeout(orig.get("timeout"), bounds);
        Object rawCmd = orig.get("command");
        if (rawCmd instanceof String cmd && !cmd.isBlank()) {
            if (posixHost) {
                updated.put(
                        "command",
                        wrapPosixCommand(
                                cmd, effectiveTimeout, toolchainBinDirs, envPrefixFor(ctx, cmd)));
                updated.put("timeout", effectiveTimeout + OUTER_GRACE_SECONDS);
            } else {
                updated.put("timeout", effectiveTimeout);
            }
        } else {
            updated.put("timeout", effectiveTimeout);
        }

        return ToolUseBlock.builder()
                .id(call.getId())
                .name(call.getName())
                .input(updated)
                .content(call.getContent())
                .build();
    }

    int resolveCappedTimeout(Object rawTimeout, TimeoutBounds bounds) {
        TimeoutBounds effective = bounds == null ? globalBounds : bounds;
        int requested = effective.defaultSeconds();
        if (rawTimeout instanceof Number num) {
            int val = num.intValue();
            if (val > 0) {
                requested = val;
            }
        } else if (rawTimeout instanceof String s && !s.isBlank()) {
            try {
                int val = Integer.parseInt(s.trim());
                if (val > 0) {
                    requested = val;
                }
            } catch (NumberFormatException ignored) {
                // fallback to effective.defaultSeconds()
            }
        }
        int capped = Math.min(requested, effective.maxSeconds());
        if (requested > effective.maxSeconds()) {
            log.debug(
                    "Capped execute tool timeout from {}s to max {}s",
                    requested,
                    effective.maxSeconds());
        }
        return Math.max(1, capped);
    }

    public static String wrapPosixCommand(String command, int timeoutSeconds) {
        return wrapPosixCommand(command, timeoutSeconds, List.of());
    }

    /**
     * Wraps a shell command with GNU {@code timeout -k 5 <N>s sh -c '<single-quoted>'} (which runs
     * in its own process group and terminates the whole process tree on timeout) and optionally
     * prepends pre-provisioned runtime toolchain {@code bin} directories onto {@code PATH} in
     * configured order.
     */
    public static String wrapPosixCommand(
            String command, int timeoutSeconds, List<String> toolchainBinDirs) {
        return wrapPosixCommand(command, timeoutSeconds, toolchainBinDirs, "");
    }

    static String wrapPosixCommand(
            String command, int timeoutSeconds, List<String> toolchainBinDirs, String envPrefix) {
        String effectiveCmd = command;
        if (envPrefix != null && !envPrefix.isBlank()) {
            effectiveCmd = envPrefix + effectiveCmd;
        }
        if (toolchainBinDirs != null && !toolchainBinDirs.isEmpty()) {
            List<String> valid = new ArrayList<>();
            for (String dir : toolchainBinDirs) {
                if (dir != null && !dir.isBlank()) {
                    valid.add(dir.trim());
                }
            }
            if (!valid.isEmpty()) {
                String joined = String.join(":", valid);
                String quotedPath = "'" + joined.replace("'", "'\\''") + "'";
                effectiveCmd = "export PATH=" + quotedPath + ":\"$PATH\"; " + effectiveCmd;
            }
        }
        String quoted = "'" + effectiveCmd.replace("'", "'\\''") + "'";
        return "timeout -k "
                + KILL_AFTER_SECONDS
                + " "
                + Math.max(1, timeoutSeconds)
                + "s sh -c "
                + quoted;
    }

    private String envPrefixFor(RuntimeContext ctx, String command) {
        List<RuntimeToolchainSupport.Detected> detected =
                RuntimeToolchainSupport.probe(toolchainBinDirs);
        if (detected.isEmpty()) {
            return "";
        }
        Path session = sessionRoot(ctx);
        boolean local =
                ctx == null
                        || ctx.get(io.agentscope.harness.agent.filesystem.AbstractFilesystem.class)
                                == null
                        || SessionWorkspacePathMiddleware.isLocalFilesystem(ctx);
        String shared = null;
        if (local && bwrapAvailable && workspacePaths != null) {
            shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize().toString();
        }
        return RuntimeToolchainSupport.envPrefix(detected, session, local, shared, command);
    }

    private Path sessionRoot(RuntimeContext ctx) {
        if (ctx == null || workspacePaths == null) {
            return null;
        }
        String owner = ctx.getUserId();
        String session = ctx.getSessionId();
        if (owner == null || owner.isBlank() || session == null || session.isBlank()) {
            return null;
        }
        try {
            Path base =
                    workspacePaths
                            .resolveSessionDataPath(owner, session)
                            .toAbsolutePath()
                            .normalize();
            if (session.contains("/") || session.contains("..") || session.contains("\\")) {
                return base;
            }
            return base.resolve(session).normalize();
        } catch (RuntimeException ex) {
            return null;
        }
    }

    @Override
    public Mono<String> onSystemPrompt(Agent agent, RuntimeContext ctx, String currentPrompt) {
        String base = currentPrompt == null ? "" : currentPrompt;
        if (!enabled || base.contains(RuntimeToolchainSupport.PROMPT_MARKER)) {
            return Mono.just(base);
        }
        String section =
                RuntimeToolchainSupport.promptSection(
                        RuntimeToolchainSupport.probe(toolchainBinDirs));
        if (section.isBlank()) {
            return Mono.just(base);
        }
        if (base.isBlank()) {
            return Mono.just(section);
        }
        return Mono.just(base + "\n\n" + section);
    }

    /**
     * Resolves configured toolchain {@code bin} directories in order (colon- or comma-separated),
     * appending the legacy {@code python-bin-dir} setting if present for backward compatibility.
     */
    static List<String> resolveToolchainBinDirs(
            String configuredToolchainDirs, String legacyPythonBinDir) {
        Set<String> resolved = new LinkedHashSet<>();
        addExistingDirs(configuredToolchainDirs, resolved);
        if (legacyPythonBinDir != null && !legacyPythonBinDir.isBlank()) {
            addExistingDirs(legacyPythonBinDir, resolved);
        }
        return new ArrayList<>(resolved);
    }

    private static void addExistingDirs(String rawList, Set<String> out) {
        if (rawList == null || rawList.isBlank()) return;
        for (String token : rawList.split("[:,;]+")) {
            String trimmed = token.trim();
            if (trimmed.isEmpty()) continue;
            Path p = Path.of(trimmed);
            if (Files.isDirectory(p)) {
                out.add(p.toAbsolutePath().normalize().toString());
            } else {
                log.warn("Configured runtime toolchain dir does not exist; ignoring: {}", trimmed);
            }
        }
    }

    /**
     * Parses per-Bot timeout overrides from {@code botKey=defaultSec[:maxSec],...}. When {@code
     * maxSec} is omitted, {@code fallbackMaxSeconds} is used (raised to {@code defaultSec} if
     * smaller).
     */
    static Map<String, TimeoutBounds> parseBotTimeouts(String raw, int fallbackMaxSeconds) {
        Map<String, TimeoutBounds> map = new LinkedHashMap<>();
        if (raw == null || raw.isBlank()) return map;
        int safeFallbackMax = Math.max(1, fallbackMaxSeconds);
        for (String entry : raw.split("[,;]+")) {
            String trimmed = entry.trim();
            int eq = trimmed.indexOf('=');
            if (eq <= 0 || eq >= trimmed.length() - 1) continue;
            String key = trimmed.substring(0, eq).trim();
            String spec = trimmed.substring(eq + 1).trim();
            if (key.isEmpty() || spec.isEmpty()) continue;
            try {
                String[] parts = spec.split(":");
                int defSec = Integer.parseInt(parts[0].trim());
                int maxSec =
                        parts.length >= 2 && !parts[1].trim().isEmpty()
                                ? Integer.parseInt(parts[1].trim())
                                : Math.max(safeFallbackMax, defSec);
                if (defSec > 0 && maxSec > 0) {
                    map.put(key, new TimeoutBounds(defSec, maxSec));
                }
            } catch (NumberFormatException ex) {
                log.warn("Invalid per-Bot timeout override '{}'; ignoring", trimmed);
            }
        }
        return map;
    }

    private static boolean isPosixOs() {
        String os = System.getProperty("os.name", "").toLowerCase(Locale.ROOT);
        return !os.contains("win");
    }
}
