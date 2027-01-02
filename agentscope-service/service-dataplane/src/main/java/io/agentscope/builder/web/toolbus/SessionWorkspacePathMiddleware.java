package io.agentscope.builder.web.toolbus;

import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.harness.agent.filesystem.AbstractFilesystem;
import io.agentscope.harness.agent.filesystem.OverlayFilesystem;
import io.agentscope.harness.agent.filesystem.RoutedSandboxFilesystem;
import io.agentscope.harness.agent.filesystem.local.LocalFilesystemWithShell;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Collections;
import java.util.IdentityHashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Function;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;

/**
 * Keeps local-environment file writes and shell cwd inside the current session workspace.
 *
 * <p>Local shell execution otherwise starts in the dataplane process directory, which is the shared
 * workspace root. Sandbox guidance also names a conventional in-sandbox directory that, on a local
 * environment, is a host directory shared by every session. This middleware rewrites file-tool
 * absolute paths that target those shared locations into the session workspace, and runs local
 * {@code execute} with cwd set to the session workspace. When bubblewrap is available, the shared
 * workspace root and the configured alias are bind-mounted to that session workspace for the
 * command only, so absolute writes to those locations land in the session workspace.
 */
@Component
public class SessionWorkspacePathMiddleware implements MiddlewareBase {

    static final String MARKER = "[[SESSION_WORKSPACE_PATHS]]";

    private final SharedWorkspacePaths workspacePaths;
    private final String workspaceAlias;
    private final boolean bwrapAvailable;
    private final String extraWorkRoots;
    private final String botExtraWorkRoots;

    @Autowired
    public SessionWorkspacePathMiddleware(
            SharedWorkspacePaths workspacePaths,
            @Value("${builder.dataplane.execute.workspace-alias:${BUILDER_WORKSPACE_ALIAS:}}")
                    String workspaceAlias,
            @Value("${builder.dataplane.execute.extra-work-roots:}") String extraWorkRoots,
            @Value("${builder.dataplane.execute.bot-extra-work-roots:}") String botExtraWorkRoots) {
        this.workspacePaths = workspacePaths;
        this.workspaceAlias = workspaceAlias == null ? "" : workspaceAlias.trim();
        this.bwrapAvailable = Files.isExecutable(Path.of("/usr/bin/bwrap"));
        this.extraWorkRoots = extraWorkRoots == null ? "" : extraWorkRoots;
        this.botExtraWorkRoots = botExtraWorkRoots == null ? "" : botExtraWorkRoots;
    }

    SessionWorkspacePathMiddleware(
            SharedWorkspacePaths workspacePaths, String workspaceAlias, boolean bwrapAvailable) {
        this.workspacePaths = workspacePaths;
        this.workspaceAlias = workspaceAlias == null ? "" : workspaceAlias.trim();
        this.bwrapAvailable = bwrapAvailable;
        this.extraWorkRoots = "";
        this.botExtraWorkRoots = "";
    }

    SessionWorkspacePathMiddleware(
            SharedWorkspacePaths workspacePaths,
            String workspaceAlias,
            boolean bwrapAvailable,
            String extraWorkRoots,
            String botExtraWorkRoots) {
        this.workspacePaths = workspacePaths;
        this.workspaceAlias = workspaceAlias == null ? "" : workspaceAlias.trim();
        this.bwrapAvailable = bwrapAvailable;
        this.extraWorkRoots = extraWorkRoots == null ? "" : extraWorkRoots;
        this.botExtraWorkRoots = botExtraWorkRoots == null ? "" : botExtraWorkRoots;
    }

    @Override
    public Mono<String> onSystemPrompt(Agent agent, RuntimeContext ctx, String currentPrompt) {
        String base = currentPrompt == null ? "" : currentPrompt;
        if (base.contains(MARKER)) {
            return Mono.just(base);
        }
        String note =
                MARKER
                        + "\n每个会话有各自隔离的工作区。文件工具相对路径和 execute 的默认工作目录都是当前会话工作区。"
                        + "交付文件请使用相对路径写在当前会话工作区，并保留子目录结构。不要把交付文件写到共享工作区根目录或其他会话目录。";
        if (base.isBlank()) {
            return Mono.just(note);
        }
        return Mono.just(base + "\n\n" + note);
    }

    @Override
    public Flux<AgentEvent> onActing(
            Agent agent,
            RuntimeContext ctx,
            ActingInput input,
            Function<ActingInput, Flux<AgentEvent>> next) {
        if (input == null
                || input.toolCalls() == null
                || input.toolCalls().isEmpty()
                || ctx == null) {
            return next.apply(input);
        }
        Path sessionRoot = sessionRoot(ctx);
        if (sessionRoot == null) {
            return next.apply(input);
        }
        boolean local = isLocalFilesystem(ctx);
        boolean modified = false;
        List<ToolUseBlock> rewritten = new ArrayList<>(input.toolCalls().size());
        for (ToolUseBlock call : input.toolCalls()) {
            ToolUseBlock nextCall = call;
            if (call != null && call.getName() != null) {
                String name = call.getName();
                if ("write_file".equals(name) || "edit_file".equals(name)) {
                    nextCall = rewriteFilePath(call, sessionRoot, agent);
                } else if ("execute".equals(name) && local) {
                    nextCall = rewriteExecute(call, sessionRoot, agent);
                }
            }
            if (nextCall != call) {
                modified = true;
            }
            rewritten.add(nextCall);
        }
        return next.apply(modified ? new ActingInput(rewritten) : input);
    }

    private Path sessionRoot(RuntimeContext ctx) {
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

    static boolean isLocalFilesystem(RuntimeContext ctx) {
        if (ctx == null) {
            return false;
        }
        Object fs = ctx.get(AbstractFilesystem.class);
        // Local mode with memory routes wraps the local overlay in RoutedSandboxFilesystem.
        // Unwrap only that route wrapper; a real Docker/E2B sandbox primary stays non-local.
        Set<Object> seen = Collections.newSetFromMap(new IdentityHashMap<>());
        while (fs instanceof RoutedSandboxFilesystem routed) {
            if (!seen.add(routed)) {
                return false;
            }
            fs = routed.primary();
            if (fs == null) {
                return false;
            }
        }
        if (fs instanceof OverlayFilesystem overlay) {
            return overlay.upper() instanceof LocalFilesystemWithShell;
        }
        return fs instanceof LocalFilesystemWithShell;
    }

    ToolUseBlock rewriteFilePath(ToolUseBlock call, Path sessionRoot) {
        return rewriteFilePath(call, sessionRoot, null);
    }

    ToolUseBlock rewriteFilePath(ToolUseBlock call, Path sessionRoot, Agent agent) {
        Map<String, Object> orig = call.getInput() == null ? Map.of() : call.getInput();
        Object raw = orig.get("path");
        if (!(raw instanceof String path) || path.isBlank()) {
            return call;
        }
        if (isUnderAllowedExtraRoot(path, agent)) {
            return call;
        }
        String rewritten = mapToSessionRelative(path, sessionRoot);
        if (rewritten == null || rewritten.equals(path)) {
            return call;
        }
        Map<String, Object> updated = new LinkedHashMap<>(orig);
        updated.put("path", rewritten);
        return ToolUseBlock.builder()
                .id(call.getId())
                .name(call.getName())
                .input(updated)
                .content(call.getContent())
                .build();
    }

    boolean isUnderAllowedExtraRoot(String path, Agent agent) {
        Path candidate;
        try {
            candidate = Path.of(path);
        } catch (RuntimeException ex) {
            return false;
        }
        if (!candidate.isAbsolute()) {
            return false;
        }
        Path normalized = candidate.toAbsolutePath().normalize();
        for (Path root : allowedExtraRoots(agent)) {
            if (normalized.startsWith(root)) {
                return true;
            }
        }
        return false;
    }

    List<Path> allowedExtraRoots(Agent agent) {
        List<Path> roots = new ArrayList<>();
        addRoots(roots, extraWorkRoots);
        if (agent != null && botExtraWorkRoots != null && !botExtraWorkRoots.isBlank()) {
            String id = agent.getAgentId() == null ? "" : agent.getAgentId();
            String name = agent.getName() == null ? "" : agent.getName();
            for (String part : botExtraWorkRoots.split("[;,]")) {
                int eq = part.indexOf('=');
                if (eq <= 0) continue;
                String key = part.substring(0, eq).trim();
                if (key.equals(id) || key.equals(name)) {
                    addRoots(roots, part.substring(eq + 1).replace('|', ':'));
                }
            }
        }
        return roots;
    }

    private void addRoots(List<Path> roots, String raw) {
        if (raw == null || raw.isBlank()) return;
        Path shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize();
        for (String item : raw.split("[:|;]")) {
            if (item.isBlank()) continue;
            Path root = Path.of(item.trim()).toAbsolutePath().normalize();
            if (root.equals(shared) || shared.startsWith(root)) continue;
            if (root.startsWith(shared.resolve("sessions").normalize())) continue;
            if (!roots.contains(root)) roots.add(root);
        }
    }

    String mapToSessionRelative(String path, Path sessionRoot) {
        Path candidate;
        try {
            candidate = Path.of(path);
        } catch (RuntimeException ex) {
            return null;
        }
        if (!candidate.isAbsolute()) {
            return path;
        }
        Path normalized = candidate.toAbsolutePath().normalize();
        if (normalized.startsWith(sessionRoot)) {
            Path rel = sessionRoot.relativize(normalized);
            return rel.toString().isBlank() ? "." : rel.toString().replace('\\', '/');
        }
        Path shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize();
        Path sessions = shared.resolve("sessions").normalize();
        if (normalized.startsWith(sessions)) {
            return path;
        }
        if (normalized.startsWith(shared)) {
            Path rel = shared.relativize(normalized);
            return rel.toString().replace('\\', '/');
        }
        if (!workspaceAlias.isBlank()) {
            Path alias = Path.of(workspaceAlias).toAbsolutePath().normalize();
            if (normalized.startsWith(alias) && !normalized.startsWith(sessions)) {
                Path rel = alias.relativize(normalized);
                return rel.toString().isBlank() ? "." : rel.toString().replace('\\', '/');
            }
        }
        return path;
    }

    ToolUseBlock rewriteExecute(ToolUseBlock call, Path sessionRoot, Agent agent) {
        Map<String, Object> orig = call.getInput() == null ? Map.of() : call.getInput();
        Object raw = orig.get("command");
        if (!(raw instanceof String cmd) || cmd.isBlank()) {
            return call;
        }
        try {
            Files.createDirectories(sessionRoot);
        } catch (Exception ignored) {
            // If the session directory cannot be created, the command reports the failure.
        }
        String effective = cmd;
        Object wdRaw = orig.get("working_directory");
        if (wdRaw instanceof String wd && !wd.isBlank()) {
            String rel = wd.strip();
            if (!rel.startsWith("/") && !rel.startsWith("~") && !rel.contains("..")) {
                effective = "cd " + quote(rel) + " && " + cmd;
            }
        }
        if (bwrapAvailable) {
            // Inside bwrap the shared root is the session workspace. An absolute host path of
            // the session directory itself sits under that bind and would nest again.
            String hostSession = sessionRoot.toString();
            Path shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize();
            if (effective.contains(hostSession)) {
                effective = effective.replace(hostSession, shared.toString());
            }
        }
        String wrapped = wrapLocalExecute(effective, sessionRoot, allowedExtraRoots(agent));
        if (wrapped.equals(cmd)) {
            return call;
        }
        Map<String, Object> updated = new LinkedHashMap<>(orig);
        updated.put("command", wrapped);
        updated.remove("working_directory");
        return ToolUseBlock.builder()
                .id(call.getId())
                .name(call.getName())
                .input(updated)
                .content(call.getContent())
                .build();
    }

    String wrapLocalExecute(String command, Path sessionRoot) {
        return wrapLocalExecute(command, sessionRoot, allowedExtraRoots(null));
    }

    String wrapLocalExecute(String command, Path sessionRoot, List<Path> extraRoots) {
        String session = sessionRoot.toString();
        Path shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize();
        if (bwrapAvailable) {
            StringBuilder sb = new StringBuilder();
            sb.append("bwrap --dev-bind / / --bind ")
                    .append(quote(session))
                    .append(' ')
                    .append(quote(shared.toString()))
                    .append(' ');
            if (!workspaceAlias.isBlank()) {
                Path alias = Path.of(workspaceAlias).toAbsolutePath().normalize();
                if (Files.isDirectory(alias) && !alias.equals(session) && !alias.equals(shared)) {
                    sb.append("--bind ")
                            .append(quote(session))
                            .append(' ')
                            .append(quote(alias.toString()))
                            .append(' ');
                }
            }
            if (extraRoots != null) {
                for (Path extra : extraRoots) {
                    if (extra == null || !Files.isDirectory(extra)) {
                        continue;
                    }
                    Path normalized = extra.toAbsolutePath().normalize();
                    boolean underShared = normalized.startsWith(shared);
                    boolean underAlias =
                            !workspaceAlias.isBlank()
                                    && normalized.startsWith(
                                            Path.of(workspaceAlias).toAbsolutePath().normalize());
                    if (underShared || underAlias) {
                        sb.append("--bind ")
                                .append(quote(normalized.toString()))
                                .append(' ')
                                .append(quote(normalized.toString()))
                                .append(' ');
                    }
                }
            }
            // chdir to the shared root, which is bind-mounted from the session workspace.
            // chdir to the session path itself fails because that path sits under the bind target.
            sb.append("--chdir ")
                    .append(quote(shared.toString()))
                    .append(" -- sh -c ")
                    .append(quote(command));
            return sb.toString();
        }
        return "cd " + quote(session) + " && " + command;
    }

    static String quote(String value) {
        return "'" + value.replace("'", "'\\''") + "'";
    }
}
