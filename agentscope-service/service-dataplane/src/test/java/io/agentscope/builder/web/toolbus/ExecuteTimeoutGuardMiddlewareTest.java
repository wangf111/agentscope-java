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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Flux;

class ExecuteTimeoutGuardMiddlewareTest {

    @Test
    void capsExcessiveTimeoutAndWrapsPosixExecuteCommand() {
        ExecuteTimeoutGuardMiddleware mw = new ExecuteTimeoutGuardMiddleware(true, 30, 60, true);
        ToolUseBlock execCall =
                ToolUseBlock.builder()
                        .id("call-1")
                        .name("execute")
                        .input(Map.of("command", "python3 -c 'print(1)'", "timeout", 600))
                        .build();
        ToolUseBlock readCall =
                ToolUseBlock.builder()
                        .id("call-2")
                        .name("read_file")
                        .input(Map.of("path", "a.py"))
                        .build();

        AtomicReference<ActingInput> captured = new AtomicReference<>();
        mw.onActing(
                        null,
                        null,
                        new ActingInput(List.of(execCall, readCall)),
                        nextInput -> {
                            captured.set(nextInput);
                            return Flux.empty();
                        })
                .blockLast();

        ActingInput out = captured.get();
        assertEquals(2, out.toolCalls().size());
        ToolUseBlock guarded = out.toolCalls().get(0);
        String wrappedCmd = String.valueOf(guarded.getInput().get("command"));
        assertTrue(wrappedCmd.startsWith("timeout -k 5 60s sh -c '"), wrappedCmd);
        assertTrue(wrappedCmd.contains("'\\''print(1)'\\''"), wrappedCmd);
        assertEquals(70, guarded.getInput().get("timeout"));
        assertSame(readCall, out.toolCalls().get(1));
    }

    @Test
    void appliesDefaultTimeoutWhenOmitted() {
        ExecuteTimeoutGuardMiddleware mw = new ExecuteTimeoutGuardMiddleware(true, 25, 60, true);
        ToolUseBlock execCall =
                ToolUseBlock.builder()
                        .id("call-2")
                        .name("execute")
                        .input(Map.of("command", "echo ok"))
                        .build();

        ToolUseBlock guarded = mw.guardExecuteCall(execCall);
        assertEquals("timeout -k 5 25s sh -c 'echo ok'", guarded.getInput().get("command"));
        assertEquals(35, guarded.getInput().get("timeout"));
    }

    @Test
    void prependsPreProvisionedPortablePythonBinToPath() {
        ExecuteTimeoutGuardMiddleware mw =
                new ExecuteTimeoutGuardMiddleware(true, 30, 60, true, "/opt/agentscope-python/bin");
        ToolUseBlock execCall =
                ToolUseBlock.builder()
                        .id("call-py")
                        .name("execute")
                        .input(Map.of("command", "python3 --version"))
                        .build();

        ToolUseBlock guarded = mw.guardExecuteCall(execCall);
        String wrapped = String.valueOf(guarded.getInput().get("command"));
        assertTrue(
                wrapped.contains(
                        "export PATH='\\''/opt/agentscope-python/bin'\\'':\"$PATH\"; python3"
                                + " --version"),
                "Must prepend portable Python bin dir to PATH, got: " + wrapped);
    }

    @Test
    void wrappedRunawayPythonProcessExitsWith124WithoutHanging() throws Exception {
        String os = System.getProperty("os.name", "").toLowerCase();
        if (os.contains("win")) {
            return;
        }
        String wrapped =
                ExecuteTimeoutGuardMiddleware.wrapPosixCommand("python3 -c 'while True: pass'", 2);
        Process p = new ProcessBuilder("sh", "-c", wrapped).redirectErrorStream(true).start();
        boolean finished = p.waitFor(10, TimeUnit.SECONDS);
        assertTrue(
                finished, "Wrapped runaway python process must terminate cleanly without hanging");
        assertEquals(124, p.exitValue(), "GNU timeout must exit with code 124");
    }
}
