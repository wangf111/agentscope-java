package io.agentscope.builder.web.toolbus;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import io.agentscope.core.message.ToolUseBlock;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class SessionWorkspacePathMiddlewareTest {

    @Test
    void rewritesSharedRootAndConfiguredAliasIntoSessionRelativePaths(@TempDir Path tempDir)
            throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        Path alias = Files.createDirectories(tempDir.resolve("alias-root"));
        SessionWorkspacePathMiddleware mw =
                new SessionWorkspacePathMiddleware(paths, alias.toString(), false);
        Path session = nested(paths, "owner-a", "sess-a");
        Files.createDirectories(session);

        assertEquals(
                "proj/text_stats.py",
                mw.mapToSessionRelative(tempDir.resolve("proj/text_stats.py").toString(), session));
        assertEquals(
                "alias-root/report.md",
                mw.mapToSessionRelative(alias.resolve("report.md").toString(), session));
        Path other = paths.resolveSessionDataPath("owner-b", "sess-b");
        String foreign = other.resolve("secret.txt").toString();
        assertEquals(foreign, mw.mapToSessionRelative(foreign, session));
        assertEquals("local.py", mw.mapToSessionRelative("local.py", session));
    }

    @Test
    void writeAndEditAndExecuteLandInOwnSessionWorkspace(@TempDir Path tempDir) throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        boolean bwrap = Files.isExecutable(Path.of("/usr/bin/bwrap"));
        SessionWorkspacePathMiddleware mw = new SessionWorkspacePathMiddleware(paths, "", bwrap);
        Path session = nested(paths, "owner-a", "sess-a");
        Files.createDirectories(session);

        landFile(mw, session, "write_file", "rel.py", "print(1)\n");
        landFile(
                mw,
                session,
                "write_file",
                tempDir.resolve("abs_shared.py").toString(),
                "print(2)\n");
        landFile(mw, session, "edit_file", "rel.py", "print(3)\n");

        assertEquals("print(3)\n", Files.readString(session.resolve("rel.py")));
        assertEquals("print(2)\n", Files.readString(session.resolve("abs_shared.py")));
        assertFalse(Files.exists(tempDir.resolve("abs_shared.py")));

        String wrapped =
                mw.wrapLocalExecute("pwd > cwd.txt && echo shell > from_shell.txt", session);
        run(wrapped, tempDir);
        assertTrue(Files.exists(session.resolve("from_shell.txt")), wrapped);
        assertFalse(Files.exists(tempDir.resolve("from_shell.txt")));
        String cwd = Files.readString(session.resolve("cwd.txt")).trim();
        assertTrue(
                cwd.equals(session.toString())
                        || cwd.equals(tempDir.toAbsolutePath().normalize().toString()),
                cwd + " wrapped=" + wrapped);
    }

    @Test
    void configuredExtraRootKeepsAbsoluteWriteAndIsNotRewritten(@TempDir Path tempDir)
            throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        Path extra = Files.createDirectories(tempDir.resolve("repos/app"));
        SessionWorkspacePathMiddleware mw =
                new SessionWorkspacePathMiddleware(paths, "", false, extra.toString(), "");
        Path session = nested(paths, "owner-a", "sess-a");
        ToolUseBlock call =
                ToolUseBlock.builder()
                        .id("1")
                        .name("write_file")
                        .input(Map.of("path", extra.resolve("Main.java").toString()))
                        .build();
        ToolUseBlock out = mw.rewriteFilePath(call, session);
        assertEquals(extra.resolve("Main.java").toString(), out.getInput().get("path"));

        ToolUseBlock shared =
                ToolUseBlock.builder()
                        .id("2")
                        .name("write_file")
                        .input(Map.of("path", tempDir.resolve("loose.py").toString()))
                        .build();
        ToolUseBlock rewritten = mw.rewriteFilePath(shared, session);
        assertEquals("loose.py", rewritten.getInput().get("path"));
    }

    @Test
    void localExecuteWrapChangesDirectoryToSessionWorkspace(@TempDir Path tempDir) {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        SessionWorkspacePathMiddleware mw = new SessionWorkspacePathMiddleware(paths, "", false);
        Path session = nested(paths, "owner-a", "sess-a");
        String wrapped = mw.wrapLocalExecute("pwd", session);
        assertTrue(wrapped.startsWith("cd "), wrapped);
        assertTrue(wrapped.contains(session.toString()), wrapped);
        assertFalse(wrapped.contains("bwrap"), wrapped);
    }

    @Test
    void fileToolRewriteKeepsOtherSessionAbsolutePath(@TempDir Path tempDir) {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        SessionWorkspacePathMiddleware mw = new SessionWorkspacePathMiddleware(paths, "", false);
        Path session = nested(paths, "owner-a", "sess-a");
        Path other = paths.resolveSessionDataPath("owner-b", "sess-b");
        ToolUseBlock call =
                ToolUseBlock.builder()
                        .id("1")
                        .name("write_file")
                        .input(Map.of("path", other.resolve("x.txt").toString()))
                        .build();
        ToolUseBlock out = mw.rewriteFilePath(call, session);
        assertEquals(other.resolve("x.txt").toString(), out.getInput().get("path"));
    }

    private static Path nested(SharedWorkspacePaths paths, String owner, String session) {
        return paths.resolveSessionDataPath(owner, session).resolve(session);
    }

    private static void landFile(
            SessionWorkspacePathMiddleware mw,
            Path session,
            String tool,
            String path,
            String content)
            throws Exception {
        Map<String, Object> input = new LinkedHashMap<>();
        input.put("path", path);
        ToolUseBlock call = ToolUseBlock.builder().id("t").name(tool).input(input).build();
        ToolUseBlock out = mw.rewriteFilePath(call, session);
        String resolved = String.valueOf(out.getInput().get("path"));
        Path target = Path.of(resolved);
        if (!target.isAbsolute()) {
            target = session.resolve(resolved).normalize();
        }
        assertTrue(target.startsWith(session), target.toString());
        Files.createDirectories(target.getParent());
        Files.writeString(target, content);
    }

    private static void run(String command, Path cwd) throws Exception {
        Process process =
                new ProcessBuilder("sh", "-c", command)
                        .directory(cwd.toFile())
                        .redirectErrorStream(true)
                        .start();
        String output = new String(process.getInputStream().readAllBytes(), StandardCharsets.UTF_8);
        assertTrue(process.waitFor(20, TimeUnit.SECONDS), output);
        assertEquals(0, process.exitValue(), output + " cmd=" + command);
    }

    @Test
    void bwrapKeepsConfiguredExtraRootWritableAndDoesNotExposeSharedRoot(@TempDir Path tempDir)
            throws Exception {
        if (!Files.isExecutable(Path.of("/usr/bin/bwrap"))) {
            return;
        }
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        Path extra = Files.createDirectories(tempDir.resolve("repos/app"));
        SessionWorkspacePathMiddleware mw =
                new SessionWorkspacePathMiddleware(paths, "", true, extra.toString(), "");
        Path session = nested(paths, "owner-a", "sess-a");
        Files.createDirectories(session);
        String command =
                "echo repo > "
                        + extra.resolve("Repo.java")
                        + " && echo shared > "
                        + tempDir.resolve("leaked.txt")
                        + " && echo own > own.txt";
        String wrapped = mw.wrapLocalExecute(command, session, mw.allowedExtraRoots(null));
        run(wrapped, tempDir);
        assertTrue(Files.exists(extra.resolve("Repo.java")), wrapped);
        assertFalse(Files.exists(session.resolve("repos/app/Repo.java")));
        assertTrue(Files.exists(session.resolve("own.txt")), wrapped);
        assertFalse(Files.exists(tempDir.resolve("own.txt")));
        assertTrue(
                Files.exists(session.resolve("leaked.txt"))
                        || !Files.exists(tempDir.resolve("leaked.txt")));
        assertFalse(
                Files.exists(tempDir.resolve("leaked.txt"))
                        && !Files.exists(session.resolve("leaked.txt")));
    }

    @Test
    void bwrapAbsoluteSessionPathRedirectLandsInSessionRoot(@TempDir Path tempDir)
            throws Exception {
        if (!Files.isExecutable(Path.of("/usr/bin/bwrap"))) {
            return;
        }
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        SessionWorkspacePathMiddleware mw = new SessionWorkspacePathMiddleware(paths, "", true);
        Path session = nested(paths, "owner-a", "sess-a");
        Files.createDirectories(session);
        ToolUseBlock call =
                ToolUseBlock.builder()
                        .id("e")
                        .name("execute")
                        .input(
                                Map.of(
                                        "command",
                                        "WS="
                                                + session
                                                + "; mkdir -p \"$WS/reports\"; echo out >"
                                                + " \"$WS/reports/smoke_output.txt\""))
                        .build();
        ToolUseBlock out = mw.rewriteExecute(call, session, null);
        String wrapped = String.valueOf(out.getInput().get("command"));
        run(wrapped, tempDir);
        assertTrue(Files.exists(session.resolve("reports/smoke_output.txt")), wrapped);
        assertFalse(
                Files.exists(
                        session.resolve(tempDir.relativize(session))
                                .resolve("reports/smoke_output.txt")));
    }
}
