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
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import reactor.core.publisher.Flux;

class ExecuteTimeoutGuardMiddlewareTest {

    @Test
    void defaultsCoverGeneralDevelopmentWorkloads() {
        ExecuteTimeoutGuardMiddleware mw = new ExecuteTimeoutGuardMiddleware();
        assertEquals(600, mw.globalBounds().defaultSeconds());
        assertEquals(3600, mw.globalBounds().maxSeconds());
        assertTrue(mw.toolchainBinDirs().isEmpty());
    }

    @Test
    void capsExcessiveTimeoutAndWrapsPosixExecuteCommand() {
        ExecuteTimeoutGuardMiddleware mw = new ExecuteTimeoutGuardMiddleware(true, 600, 1800, true);
        ToolUseBlock execCall =
                ToolUseBlock.builder()
                        .id("call-1")
                        .name("execute")
                        .input(Map.of("command", "mvn -q test -Dmsg='hi'", "timeout", 7200))
                        .build();
        ToolUseBlock readCall =
                ToolUseBlock.builder()
                        .id("call-2")
                        .name("read_file")
                        .input(Map.of("path", "pom.xml"))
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
        assertTrue(wrappedCmd.startsWith("timeout -k 5 1800s sh -c '"), wrappedCmd);
        assertTrue(wrappedCmd.contains("'\\''hi'\\''"), wrappedCmd);
        assertEquals(1810, guarded.getInput().get("timeout"));
        assertSame(readCall, out.toolCalls().get(1));
    }

    @Test
    void appliesPerBotTimeoutOverrideWhileKeepingGlobalFallback() {
        Map<String, ExecuteTimeoutGuardMiddleware.TimeoutBounds> overrides =
                ExecuteTimeoutGuardMiddleware.parseBotTimeouts(
                        "bot-heavy=1200:3600,bot-quick=45:120", 1800);
        ExecuteTimeoutGuardMiddleware mw =
                new ExecuteTimeoutGuardMiddleware(true, 600, 1800, true, List.of(), overrides);

        Agent quickBot = mock(Agent.class);
        when(quickBot.getAgentId()).thenReturn("bot-quick");
        when(quickBot.getName()).thenReturn("QuickRunner");

        Agent heavyBot = mock(Agent.class);
        when(heavyBot.getAgentId()).thenReturn("bot-heavy");
        when(heavyBot.getName()).thenReturn("HeavyBuilder");

        ToolUseBlock defaultCall =
                ToolUseBlock.builder()
                        .id("call-default")
                        .name("execute")
                        .input(Map.of("command", "echo ok"))
                        .build();
        ToolUseBlock bigCall =
                ToolUseBlock.builder()
                        .id("call-big")
                        .name("execute")
                        .input(Map.of("command", "echo big", "timeout", 5000))
                        .build();

        AtomicReference<ActingInput> quickOut = new AtomicReference<>();
        mw.onActing(
                        quickBot,
                        null,
                        new ActingInput(List.of(defaultCall, bigCall)),
                        in -> {
                            quickOut.set(in);
                            return Flux.empty();
                        })
                .blockLast();
        assertEquals(
                "timeout -k 5 45s sh -c 'echo ok'",
                quickOut.get().toolCalls().get(0).getInput().get("command"));
        assertEquals(
                "timeout -k 5 120s sh -c 'echo big'",
                quickOut.get().toolCalls().get(1).getInput().get("command"));

        AtomicReference<ActingInput> heavyOut = new AtomicReference<>();
        mw.onActing(
                        heavyBot,
                        null,
                        new ActingInput(List.of(defaultCall, bigCall)),
                        in -> {
                            heavyOut.set(in);
                            return Flux.empty();
                        })
                .blockLast();
        assertEquals(
                "timeout -k 5 1200s sh -c 'echo ok'",
                heavyOut.get().toolCalls().get(0).getInput().get("command"));
        assertEquals(
                "timeout -k 5 3600s sh -c 'echo big'",
                heavyOut.get().toolCalls().get(1).getInput().get("command"));
    }

    @Test
    void prependsMultipleToolchainDirsInOrderAndKeepsLegacyPythonKey(@TempDir Path tmp)
            throws Exception {
        Path pyBin = Files.createDirectories(tmp.resolve("py/bin"));
        Path nodeBin = Files.createDirectories(tmp.resolve("node/bin"));
        Path jdkBin = Files.createDirectories(tmp.resolve("jdk/bin"));
        Path missingBin = tmp.resolve("missing/bin");

        List<String> resolved =
                ExecuteTimeoutGuardMiddleware.resolveToolchainBinDirs(
                        nodeBin + ":" + missingBin + "," + jdkBin, pyBin.toString());
        assertEquals(
                List.of(
                        nodeBin.toAbsolutePath().normalize().toString(),
                        jdkBin.toAbsolutePath().normalize().toString(),
                        pyBin.toAbsolutePath().normalize().toString()),
                resolved);

        ExecuteTimeoutGuardMiddleware mw =
                new ExecuteTimeoutGuardMiddleware(true, 600, 3600, true, resolved, Map.of());
        ToolUseBlock execCall =
                ToolUseBlock.builder()
                        .id("call-tc")
                        .name("execute")
                        .input(Map.of("command", "node -v && java -version"))
                        .build();

        ToolUseBlock guarded = mw.guardExecuteCall(execCall);
        String wrapped = String.valueOf(guarded.getInput().get("command"));
        String expectedPath = String.join(":", resolved);
        assertTrue(
                wrapped.contains("export PATH='\\''" + expectedPath + "'\\'':\"$PATH\";"),
                "Must prepend multi-language toolchain dirs in order, got: " + wrapped);
    }

    @Test
    void wrappedRunawayProcessTreeExitsWith124WithoutHanging() throws Exception {
        String os = System.getProperty("os.name", "").toLowerCase();
        if (os.contains("win")) {
            return;
        }
        String wrapped =
                ExecuteTimeoutGuardMiddleware.wrapPosixCommand(
                        "sh -c 'while true; do sleep 1; done'", 2);
        Process p = new ProcessBuilder("sh", "-c", wrapped).redirectErrorStream(true).start();
        boolean finished = p.waitFor(10, TimeUnit.SECONDS);
        assertTrue(finished, "Wrapped runaway process tree must terminate cleanly without hanging");
        assertEquals(124, p.exitValue(), "GNU timeout must exit with code 124");
    }
}
