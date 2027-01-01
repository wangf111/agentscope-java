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

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.middleware.MiddlewareBase;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.Function;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;
import reactor.core.publisher.Flux;

/**
 * Enforces a configurable per-command timeout cap on {@code execute} tool calls in the data plane
 * (without modifying upstream {@code agentscope-harness}).
 *
 * <p>On POSIX hosts, commands are wrapped with GNU {@code timeout -k 5 <N>s sh -c '...'} so that
 * when a command hangs (e.g. an infinite loop in a generated Python unit test), the child process
 * tree is terminated cleanly (exit 124) and stdout/stderr pipes close immediately instead of
 * hanging the sandbox pipe drainers and stalling an entire delegation chain.
 */
@Component
public class ExecuteTimeoutGuardMiddleware implements MiddlewareBase {

    private static final Logger log = LoggerFactory.getLogger(ExecuteTimeoutGuardMiddleware.class);
    static final String EXECUTE_TOOL_NAME = "execute";
    static final int OUTER_GRACE_SECONDS = 10;
    static final int KILL_AFTER_SECONDS = 5;

    private final boolean enabled;
    private final int defaultTimeoutSeconds;
    private final int maxTimeoutSeconds;
    private final boolean posixHost;

    public ExecuteTimeoutGuardMiddleware() {
        this(true, 30, 60, isPosixOs());
    }

    @org.springframework.beans.factory.annotation.Autowired
    public ExecuteTimeoutGuardMiddleware(
            @Value("${builder.dataplane.execute.timeout-guard-enabled:true}") boolean enabled,
            @Value("${builder.dataplane.execute.default-timeout-seconds:30}")
                    int defaultTimeoutSeconds,
            @Value("${builder.dataplane.execute.max-timeout-seconds:60}") int maxTimeoutSeconds) {
        this(enabled, defaultTimeoutSeconds, maxTimeoutSeconds, isPosixOs());
    }

    ExecuteTimeoutGuardMiddleware(
            boolean enabled, int defaultTimeoutSeconds, int maxTimeoutSeconds, boolean posixHost) {
        this.enabled = enabled;
        this.maxTimeoutSeconds = Math.max(1, maxTimeoutSeconds);
        this.defaultTimeoutSeconds =
                Math.min(this.maxTimeoutSeconds, Math.max(1, defaultTimeoutSeconds));
        this.posixHost = posixHost;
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
        boolean modified = false;
        List<ToolUseBlock> rewritten = new ArrayList<>(input.toolCalls().size());
        for (ToolUseBlock call : input.toolCalls()) {
            if (call != null && EXECUTE_TOOL_NAME.equals(call.getName())) {
                rewritten.add(guardExecuteCall(call));
                modified = true;
            } else {
                rewritten.add(call);
            }
        }
        return next.apply(modified ? new ActingInput(rewritten) : input);
    }

    ToolUseBlock guardExecuteCall(ToolUseBlock call) {
        Map<String, Object> orig = call.getInput() == null ? Map.of() : call.getInput();
        Map<String, Object> updated = new LinkedHashMap<>(orig);

        int effectiveTimeout = resolveCappedTimeout(orig.get("timeout"));
        Object rawCmd = orig.get("command");
        if (rawCmd instanceof String cmd && !cmd.isBlank()) {
            if (posixHost) {
                updated.put("command", wrapPosixCommand(cmd, effectiveTimeout));
                // Give GNU timeout + SIGKILL grace window time to reap the child tree cleanly
                // before LocalFilesystemWithShell's waitFor timeout fires.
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

    int resolveCappedTimeout(Object rawTimeout) {
        int requested = defaultTimeoutSeconds;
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
                // fallback to defaultTimeoutSeconds
            }
        }
        int capped = Math.min(requested, maxTimeoutSeconds);
        if (requested > maxTimeoutSeconds) {
            log.debug(
                    "Capped execute tool timeout from {}s to max {}s",
                    requested,
                    maxTimeoutSeconds);
        }
        return Math.max(1, capped);
    }

    /**
     * Wraps a shell command with GNU {@code timeout -k 5 <N>s sh -c '<single-quoted>'} so any
     * runaway subprocess tree is reaped cleanly (exit code 124) without leaving pipe FDs open.
     */
    public static String wrapPosixCommand(String command, int timeoutSeconds) {
        String quoted = "'" + command.replace("'", "'\\''") + "'";
        return "timeout -k "
                + KILL_AFTER_SECONDS
                + " "
                + Math.max(1, timeoutSeconds)
                + "s sh -c "
                + quoted;
    }

    private static boolean isPosixOs() {
        String os = System.getProperty("os.name", "").toLowerCase(Locale.ROOT);
        return !os.contains("win");
    }
}
