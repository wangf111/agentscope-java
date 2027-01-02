package io.agentscope.builder.web.toolbus;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import io.agentscope.core.agent.RuntimeContext;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class RuntimeToolchainSupportTest {

    @TempDir Path tmp;

    @BeforeEach
    void reset() {
        RuntimeToolchainSupport.resetProbeCacheForTests();
    }

    private Path bin(String lang) throws Exception {
        return Files.createDirectories(tmp.resolve(lang).resolve("bin"));
    }

    private void exe(Path file, String body) throws Exception {
        Files.writeString(file, body);
        file.toFile().setExecutable(true);
    }

    @Test
    void derivesLanguageEnvironmentAndKeepsExternalSettings() throws Exception {
        Path jdk = bin("jdk");
        exe(jdk.resolve("java"), "#!/bin/sh\n");
        exe(jdk.resolve("javac"), "#!/bin/sh\n");
        Files.writeString(jdk.getParent().resolve("release"), "JAVA_VERSION=\"21.0.13\"\n");

        Path maven = bin("maven");
        exe(maven.resolve("mvn"), "#!/bin/sh\n");
        Files.createDirectories(maven.getParent().resolve("lib"));
        Files.writeString(maven.getParent().resolve("lib/maven-core-3.9.9.jar"), "x");

        Path go = bin("go");
        exe(go.resolve("go"), "#!/bin/sh\n");
        Files.writeString(go.getParent().resolve("VERSION"), "go1.27.3\n");

        Path node = bin("node");
        exe(node.resolve("node"), "#!/bin/sh\necho v24.24.0\n");
        Path npm = node.getParent().resolve("lib/node_modules/npm");
        Files.createDirectories(npm);
        Files.writeString(npm.resolve("package.json"), "{\"version\":\"11.21.2\"}");

        Path py = bin("python");
        exe(py.resolve("python3"), "#!/bin/sh\n");
        Files.createDirectories(py.getParent().resolve("lib/python3.12"));

        List<String> dirs =
                List.of(
                        jdk.toString(),
                        maven.toString(),
                        go.toString(),
                        node.toString(),
                        py.toString());
        List<RuntimeToolchainSupport.Detected> detected = RuntimeToolchainSupport.probe(dirs);
        assertEquals(5, detected.size());

        Path session = tmp.resolve("session-a");
        String prefix = RuntimeToolchainSupport.envPrefix(detected, session, true, null);
        assertTrue(prefix.contains("export JAVA_HOME='" + jdk.getParent() + "'"), prefix);
        assertTrue(prefix.contains("M2_HOME='" + maven.getParent() + "'"), prefix);
        assertTrue(prefix.contains("-Dmaven.repo.local=$__tc_cache/m2/repository"), prefix);
        assertTrue(prefix.contains("MAVEN_OPTS"), prefix);
        assertTrue(
                prefix.contains("export GOROOT='" + go.getParent() + "' GOTOOLCHAIN=local"),
                prefix);
        assertTrue(prefix.contains("GOCACHE=\"$__tc_cache/go-build\""), prefix);
        assertTrue(prefix.contains("npm_config_cache=\"$__tc_cache/npm\""), prefix);
        assertTrue(prefix.contains("NPM_CONFIG_CACHE=\"$__tc_cache/npm\""), prefix);
        assertTrue(prefix.contains("XDG_CACHE_HOME=\"$__tc_cache/xdg\""), prefix);
        assertTrue(prefix.contains(session.resolve(".toolchain-cache").toString()), prefix);
        assertFalse(prefix.contains("GOPROXY="), prefix);
        assertFalse(prefix.contains("npm_config_registry"), prefix);
        assertTrue(prefix.contains("$HOME/.m2/settings.xml"), prefix);

        String prompt = RuntimeToolchainSupport.promptSection(detected);
        assertTrue(prompt.contains("Java (JDK) 21.0.13"), prompt);
        assertTrue(prompt.contains("Maven 3.9.9"), prompt);
        assertTrue(prompt.contains("Go 1.27.3"), prompt);
        assertTrue(prompt.contains("Node.js 24.24.0 (npm 11.21.2)"), prompt);
        assertTrue(prompt.contains("Python 3.12"), prompt);
    }

    @Test
    void pythonOnlyDoesNotChangeEnvironmentAndMissingLanguagesAreSkipped() throws Exception {
        Path py = bin("python");
        exe(py.resolve("python3"), "#!/bin/sh\n");
        Files.createDirectories(py.getParent().resolve("lib/python3.12"));
        Path missing = tmp.resolve("missing/bin");
        List<RuntimeToolchainSupport.Detected> detected =
                RuntimeToolchainSupport.probe(List.of(py.toString(), missing.toString()));
        assertEquals(1, detected.size());
        assertEquals("Python", detected.get(0).language());
        assertEquals("", RuntimeToolchainSupport.envPrefix(detected, tmp.resolve("s"), true, null));
        String prompt = RuntimeToolchainSupport.promptSection(detected);
        assertTrue(prompt.contains("Python 3.12"), prompt);
        assertFalse(prompt.contains("Go"), prompt);
        assertFalse(prompt.contains("Node.js"), prompt);
    }

    @Test
    void probeIsCachedPerConfiguredDirectories() throws Exception {
        Path node = bin("node");
        exe(node.resolve("node"), "#!/bin/sh\necho v24.24.0\n");
        List<String> dirs = List.of(node.toString());
        RuntimeToolchainSupport.probe(dirs);
        int runs = RuntimeToolchainSupport.probeRuns();
        int forks = RuntimeToolchainSupport.versionForks();
        RuntimeToolchainSupport.probe(dirs);
        RuntimeToolchainSupport.probe(dirs);
        assertEquals(runs, RuntimeToolchainSupport.probeRuns());
        assertEquals(forks, RuntimeToolchainSupport.versionForks());
        assertEquals(1, forks);
    }

    @Test
    void executeWrapIncludesDerivedEnvironmentForMountedLanguages() throws Exception {
        Path go = bin("go");
        exe(go.resolve("go"), "#!/bin/sh\n");
        Files.writeString(go.getParent().resolve("VERSION"), "go1.27.3\n");
        ExecuteTimeoutGuardMiddleware mw =
                new ExecuteTimeoutGuardMiddleware(
                        true, 600, 3600, true, List.of(go.toString()), java.util.Map.of());
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tmp.resolve("workspaces"));
        mw.configureSessionPathsForTests(paths, false);
        RuntimeContext ctx = RuntimeContext.builder().userId("owner-a").sessionId("sess-a").build();
        var call =
                io.agentscope.core.message.ToolUseBlock.builder()
                        .id("c1")
                        .name("execute")
                        .input(java.util.Map.of("command", "go test ./..."))
                        .build();
        var guarded = mw.guardExecuteCall(call, mw.globalBounds(), ctx);
        String wrapped = String.valueOf(guarded.getInput().get("command"));
        assertTrue(wrapped.contains("export PATH="), wrapped);
        assertTrue(wrapped.contains("GOTOOLCHAIN=local"), wrapped);
        assertTrue(wrapped.contains(".toolchain-cache"), wrapped);
        Path expected =
                paths.resolveSessionDataPath("owner-a", "sess-a").resolve("sess-a").normalize();
        assertTrue(wrapped.contains(expected.resolve(".toolchain-cache").toString()), wrapped);

        String prompt = mw.onSystemPrompt(null, ctx, "base").block();
        assertTrue(prompt.contains("Go 1.27.3"), prompt);
        assertFalse(prompt.contains("Node.js"), prompt);
    }

    @Test
    void legacyPythonBinDirStillResolves() throws Exception {
        Path py = bin("python");
        List<String> resolved =
                ExecuteTimeoutGuardMiddleware.resolveToolchainBinDirs("", py.toString());
        assertEquals(List.of(py.toAbsolutePath().normalize().toString()), resolved);
    }

    private Path mavenOnlyBin() throws Exception {
        Path maven = bin("maven");
        exe(maven.resolve("mvn"), "#!/bin/sh\n");
        Files.createDirectories(maven.getParent().resolve("lib"));
        Files.writeString(maven.getParent().resolve("lib/maven-core-3.9.9.jar"), "x");
        return maven;
    }

    private java.util.Map<String, String> runMavenPrefix(boolean withSettings, String externalArgs)
            throws Exception {
        Path maven = mavenOnlyBin();
        List<RuntimeToolchainSupport.Detected> detected =
                RuntimeToolchainSupport.probe(List.of(maven.toString()));
        Path home = Files.createDirectories(tmp.resolve("home"));
        if (withSettings) {
            Path settings = home.resolve(".m2/settings.xml");
            Files.createDirectories(settings.getParent());
            Files.writeString(settings, "<settings/>");
        }
        Path session = Files.createDirectories(tmp.resolve("session"));
        String prefix =
                RuntimeToolchainSupport.envPrefix(detected, session, true, null, "mvn -o validate");
        Path opts = tmp.resolve("opts.out");
        Path args = tmp.resolve("args.out");
        String script =
                prefix
                        + "printf '%s' \"$MAVEN_OPTS\" > "
                        + RuntimeToolchainSupport.quote(opts.toString())
                        + "; printf '%s' \"${MAVEN_ARGS:-}\" > "
                        + RuntimeToolchainSupport.quote(args.toString());
        ProcessBuilder pb = new ProcessBuilder("/bin/sh", "-c", script).redirectErrorStream(true);
        pb.environment().put("HOME", home.toString());
        pb.environment().put("MAVEN_OPTS", "-Xmx256m");
        if (externalArgs == null) {
            pb.environment().remove("MAVEN_ARGS");
        } else {
            pb.environment().put("MAVEN_ARGS", externalArgs);
        }
        Process p = pb.start();
        String output =
                new String(
                        p.getInputStream().readAllBytes(), java.nio.charset.StandardCharsets.UTF_8);
        assertEquals(0, p.waitFor(), output);
        return java.util.Map.of("opts", Files.readString(opts), "args", Files.readString(args));
    }

    private void assertJvmOnlyOptions(String opts) {
        assertTrue(opts.startsWith("-Xmx256m "), opts);
        assertTrue(opts.contains("-Dmaven.repo.local="), opts);
        assertTrue(opts.contains("-Duser.home="), opts);
        for (String token : opts.trim().split("\\s+")) {
            assertTrue(token.startsWith("-D") || token.startsWith("-X"), opts);
        }
        assertFalse(opts.contains("-s "), opts);
        assertFalse(opts.contains("--settings"), opts);
    }

    @Test
    void mavenUserSettingsArePassedThroughMavenArgs() throws Exception {
        var env = runMavenPrefix(true, null);
        assertEquals("-s " + tmp.resolve("home/.m2/settings.xml"), env.get("args"));
        assertJvmOnlyOptions(env.get("opts"));
    }

    @Test
    void mavenPreservesExternalArgsWithoutSettings() throws Exception {
        var env = runMavenPrefix(true, "--batch-mode -Dfoo=bar");
        assertEquals(
                "-s " + tmp.resolve("home/.m2/settings.xml") + " --batch-mode -Dfoo=bar",
                env.get("args"));
        assertJvmOnlyOptions(env.get("opts"));
    }

    @Test
    void mavenDoesNotDuplicateSettingsFromExternalArgs() throws Exception {
        var env = runMavenPrefix(true, "-s /etc/maven/private.xml --batch-mode");
        assertEquals("-s /etc/maven/private.xml --batch-mode", env.get("args"));
        assertJvmOnlyOptions(env.get("opts"));
    }

    @Test
    void mavenDoesNotDuplicateLongSettingsFromExternalArgs() throws Exception {
        var env = runMavenPrefix(true, "--settings=/etc/maven/private.xml");
        assertEquals("--settings=/etc/maven/private.xml", env.get("args"));
        assertJvmOnlyOptions(env.get("opts"));
    }

    @Test
    void mavenDoesNotDuplicateSettingsFromCommand() throws Exception {
        Path maven = mavenOnlyBin();
        ExecuteTimeoutGuardMiddleware mw =
                new ExecuteTimeoutGuardMiddleware(
                        true, 600, 3600, true, List.of(maven.toString()), java.util.Map.of());
        mw.configureSessionPathsForTests(
                new SharedWorkspacePaths(tmp.resolve("workspaces")), false);
        RuntimeContext ctx = RuntimeContext.builder().userId("owner-a").sessionId("sess-a").build();
        for (String command :
                List.of(
                        "mvn -s /custom/settings.xml -o validate",
                        "mvn --settings /custom/settings.xml -o validate",
                        "./mvnw --settings=/custom/settings.xml validate")) {
            var call =
                    io.agentscope.core.message.ToolUseBlock.builder()
                            .id("c1")
                            .name("execute")
                            .input(java.util.Map.of("command", command))
                            .build();
            String wrapped =
                    String.valueOf(
                            mw.guardExecuteCall(call, mw.globalBounds(), ctx)
                                    .getInput()
                                    .get("command"));
            assertFalse(wrapped.contains("export MAVEN_ARGS"), wrapped);
            assertTrue(wrapped.contains(command), wrapped);
        }
        assertFalse(RuntimeToolchainSupport.commandSpecifiesMavenSettings("mvn -o validate"));
        assertFalse(
                RuntimeToolchainSupport.commandSpecifiesMavenSettings("ls -s && mvn -o validate"));
    }

    @Test
    void mavenLeavesExternalArgsUntouchedWhenNoUserSettings() throws Exception {
        var env = runMavenPrefix(false, "--batch-mode");
        assertEquals("--batch-mode", env.get("args"));
        assertJvmOnlyOptions(env.get("opts"));
    }
}
