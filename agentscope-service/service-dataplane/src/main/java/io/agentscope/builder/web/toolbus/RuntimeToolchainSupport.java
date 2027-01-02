package io.agentscope.builder.web.toolbus;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.stream.Stream;

/**
 * Plain helper (not a middleware) for pre-provisioned runtime toolchains mounted read-only under
 * /opt/toolchains/<lang> or the host path /workspace/agentscope-toolchains/<lang>.
 *
 * <p>It derives per-command environment for execute subprocesses only; the data plane JVM
 * environment is never modified. Probe results are cached in-process per configured directory list
 * so conversation turns do not fork version commands repeatedly.
 */
public final class RuntimeToolchainSupport {

    public static final String CACHE_DIR_NAME = ".toolchain-cache";
    public static final String PROMPT_MARKER = "[[RUNTIME_TOOLCHAINS]]";
    static final String DOCKER_WORKSPACE = "/workspace";

    private static final Pattern JAVA_VERSION = Pattern.compile("JAVA_VERSION=\"([^\"]+)\"");
    private static final Pattern MAVEN_CORE =
            Pattern.compile("maven-core-([0-9][A-Za-z0-9.\\-]*)\\.jar");
    private static final ConcurrentHashMap<String, List<Detected>> PROBE_CACHE =
            new ConcurrentHashMap<>();
    private static final AtomicInteger PROBE_RUNS = new AtomicInteger();
    private static final AtomicInteger VERSION_FORKS = new AtomicInteger();

    private RuntimeToolchainSupport() {}

    /** One verified toolchain. */
    public record Detected(String language, String binDir, String home, String version) {}

    static int probeRuns() {
        return PROBE_RUNS.get();
    }

    static int versionForks() {
        return VERSION_FORKS.get();
    }

    static void resetProbeCacheForTests() {
        PROBE_CACHE.clear();
        PROBE_RUNS.set(0);
        VERSION_FORKS.set(0);
    }

    /** Returns verified toolchains for the configured bin dirs, cached per directory list. */
    public static List<Detected> probe(List<String> binDirs) {
        if (binDirs == null || binDirs.isEmpty()) {
            return List.of();
        }
        String key = String.join("\u0000", binDirs);
        List<Detected> cached = PROBE_CACHE.get(key);
        if (cached != null) {
            return cached;
        }
        PROBE_RUNS.incrementAndGet();
        List<Detected> detected = new ArrayList<>();
        for (String dir : binDirs) {
            try {
                Detected d = detect(Path.of(dir));
                if (d != null) {
                    detected.add(d);
                }
            } catch (RuntimeException ignored) {
                // Missing or unreadable toolchain: silently skip.
            }
        }
        List<Detected> immutable = List.copyOf(detected);
        PROBE_CACHE.putIfAbsent(key, immutable);
        return immutable;
    }

    private static Detected detect(Path bin) {
        if (!Files.isDirectory(bin)) {
            return null;
        }
        Path home = bin.getParent();
        if (home == null) {
            return null;
        }
        if (executable(bin.resolve("javac")) && executable(bin.resolve("java"))) {
            String v = readJavaVersion(home.resolve("release"));
            return v == null
                    ? null
                    : new Detected("Java (JDK)", bin.toString(), home.toString(), v);
        }
        if (executable(bin.resolve("mvn"))) {
            String v = readMavenVersion(home.resolve("lib"));
            return v == null ? null : new Detected("Maven", bin.toString(), home.toString(), v);
        }
        if (executable(bin.resolve("go"))) {
            String v = readFirstLine(home.resolve("VERSION"));
            if (v != null && v.startsWith("go")) {
                v = v.substring(2);
            }
            return v == null ? null : new Detected("Go", bin.toString(), home.toString(), v);
        }
        if (executable(bin.resolve("node"))) {
            String v = nodeVersion(bin);
            if (v == null) {
                return null;
            }
            String npm = npmVersion(home);
            String label = npm == null ? v : v + " (npm " + npm + ")";
            return new Detected("Node.js", bin.toString(), home.toString(), label);
        }
        if (executable(bin.resolve("python3")) || executable(bin.resolve("python"))) {
            Path py =
                    executable(bin.resolve("python3"))
                            ? bin.resolve("python3")
                            : bin.resolve("python");
            String v = pythonVersion(home, py);
            return v == null ? null : new Detected("Python", bin.toString(), home.toString(), v);
        }
        return null;
    }

    private static boolean executable(Path p) {
        return Files.isRegularFile(p) && Files.isExecutable(p);
    }

    private static String readJavaVersion(Path release) {
        String text = readAll(release);
        if (text == null) {
            return null;
        }
        Matcher m = JAVA_VERSION.matcher(text);
        return m.find() ? m.group(1) : null;
    }

    private static String readMavenVersion(Path lib) {
        if (!Files.isDirectory(lib)) {
            return null;
        }
        try (Stream<Path> s = Files.list(lib)) {
            return s.map(p -> p.getFileName().toString())
                    .map(MAVEN_CORE::matcher)
                    .filter(Matcher::matches)
                    .map(m -> m.group(1))
                    .findFirst()
                    .orElse(null);
        } catch (IOException ex) {
            return null;
        }
    }

    private static String npmVersion(Path home) {
        String pkg = readAll(home.resolve("lib/node_modules/npm/package.json"));
        if (pkg == null) {
            return null;
        }
        Matcher m = Pattern.compile("\"version\"\\s*:\\s*\"([^\"]+)\"").matcher(pkg);
        return m.find() ? m.group(1) : null;
    }

    private static String pythonVersion(Path home, Path py) {
        Path lib = home.resolve("lib");
        if (Files.isDirectory(lib)) {
            try (Stream<Path> s = Files.list(lib)) {
                String v =
                        s.map(p -> p.getFileName().toString())
                                .filter(n -> n.matches("python\\d+\\.\\d+"))
                                .map(n -> n.substring("python".length()))
                                .sorted()
                                .findFirst()
                                .orElse(null);
                if (v != null) {
                    return v;
                }
            } catch (IOException ignored) {
                // fall through to executing the interpreter once
            }
        }
        String out = runVersion(py.toString(), "--version");
        if (out == null) {
            return null;
        }
        return out.replaceFirst("^Python\\s+", "").trim();
    }

    private static String nodeVersion(Path bin) {
        String out = runVersion(bin.resolve("node").toString(), "--version");
        if (out == null) {
            return null;
        }
        out = out.trim();
        return out.startsWith("v") ? out.substring(1) : out;
    }

    private static String runVersion(String... cmd) {
        VERSION_FORKS.incrementAndGet();
        try {
            Process p = new ProcessBuilder(cmd).redirectErrorStream(true).start();
            if (!p.waitFor(5, TimeUnit.SECONDS)) {
                p.destroyForcibly();
                return null;
            }
            String out =
                    new String(p.getInputStream().readAllBytes(), StandardCharsets.UTF_8).trim();
            if (p.exitValue() != 0 || out.isEmpty()) {
                return null;
            }
            int nl = out.indexOf('\n');
            return nl >= 0 ? out.substring(0, nl).trim() : out;
        } catch (IOException | InterruptedException ex) {
            if (ex instanceof InterruptedException) {
                Thread.currentThread().interrupt();
            }
            return null;
        }
    }

    private static String readFirstLine(Path p) {
        String all = readAll(p);
        if (all == null) {
            return null;
        }
        int nl = all.indexOf('\n');
        String line = (nl >= 0 ? all.substring(0, nl) : all).trim();
        return line.isEmpty() ? null : line;
    }

    private static String readAll(Path p) {
        try {
            return Files.isRegularFile(p) ? Files.readString(p, StandardCharsets.UTF_8) : null;
        } catch (IOException ex) {
            return null;
        }
    }

    /**
     * Builds the shell prefix that exports toolchain environment for one execute call.
     *
     * @param detected verified toolchains
     * @param localSessionRoot host path of the session workspace, or null when unknown
     * @param local true when the command runs on the local filesystem
     * @param sharedRoot shared workspace root rebound by bubblewrap, or null when unused
     */
    public static String envPrefix(
            List<Detected> detected, Path localSessionRoot, boolean local, String sharedRoot) {
        return envPrefix(detected, localSessionRoot, local, sharedRoot, null);
    }

    /** Builds the execute environment, honoring a Maven settings option already in the command. */
    public static String envPrefix(
            List<Detected> detected,
            Path localSessionRoot,
            boolean local,
            String sharedRoot,
            String command) {
        if (detected == null || detected.isEmpty()) {
            return "";
        }
        boolean anyLang = detected.stream().anyMatch(d -> !"Python".equals(d.language()));
        if (!anyLang) {
            return "";
        }
        StringBuilder sb = new StringBuilder();
        sb.append("__tc_cache=''; ");
        if (local && localSessionRoot != null) {
            String host = localSessionRoot.toAbsolutePath().normalize().toString();
            if (sharedRoot != null && !sharedRoot.isBlank()) {
                sb.append("if [ -d ")
                        .append(quote(sharedRoot))
                        .append(" ] && [ ")
                        .append(quote(sharedRoot))
                        .append(" != ")
                        .append(quote(host))
                        .append(" ]; then __tc_cache=")
                        .append(quote(sharedRoot + "/" + CACHE_DIR_NAME))
                        .append("; fi; ");
            }
            sb.append("if [ -z \"$__tc_cache\" ]; then __tc_cache=")
                    .append(quote(host + "/" + CACHE_DIR_NAME))
                    .append("; fi; ");
        } else if (localSessionRoot != null || !local) {
            sb.append("if [ -d ")
                    .append(quote(DOCKER_WORKSPACE))
                    .append(" ]; then __tc_cache=")
                    .append(quote(DOCKER_WORKSPACE + "/" + CACHE_DIR_NAME))
                    .append("; ");
            if (localSessionRoot != null) {
                String host = localSessionRoot.toAbsolutePath().normalize().toString();
                sb.append("elif [ -d ")
                        .append(quote(localSessionRoot.toString()))
                        .append(" ]; then __tc_cache=")
                        .append(quote(host + "/" + CACHE_DIR_NAME))
                        .append("; ");
            }
            sb.append("fi; ");
        }
        sb.append("if [ -n \"$__tc_cache\" ] && [ -L \"$__tc_cache\" ]; then")
                .append(" echo 'toolchain cache path is a symlink; refusing to use it' >&2;")
                .append(" exit 1; fi; ");

        Map<String, Detected> byLang = new LinkedHashMap<>();
        for (Detected d : detected) {
            byLang.putIfAbsent(d.language(), d);
        }
        Detected jdk = byLang.get("Java (JDK)");
        Detected maven = byLang.get("Maven");
        Detected go = byLang.get("Go");
        Detected node = byLang.get("Node.js");

        if (jdk != null) {
            sb.append("export JAVA_HOME=").append(quote(jdk.home())).append("; ");
        }
        if (maven != null) {
            String settingsShell =
                    commandSpecifiesMavenSettings(command)
                            ? ""
                            : "if [ -f \"${HOME:-}/.m2/settings.xml\" ]; then __tc_explicit=0; case"
                                  + " $- in *f*) __tc_noglob=1 ;; *) __tc_noglob=0 ;; esac; set -f;"
                                  + " for __tc_arg in ${MAVEN_ARGS:-}; do case \"$__tc_arg\" in"
                                  + " -s|--settings|--settings=*|-s/*|-s.*) __tc_explicit=1 ;;"
                                  + " esac; done; if [ \"$__tc_noglob\" = 0 ]; then set +f; fi; if"
                                  + " [ \"$__tc_explicit\" = 0 ]; then export MAVEN_ARGS=\"-s"
                                  + " $HOME/.m2/settings.xml${MAVEN_ARGS:+ $MAVEN_ARGS}\"; fi;"
                                  + " unset __tc_explicit __tc_noglob __tc_arg; fi; ";
            sb.append("export M2_HOME=")
                    .append(quote(maven.home()))
                    .append(" MAVEN_HOME=")
                    .append(quote(maven.home()))
                    .append("; ");
            sb.append("if [ -n \"$__tc_cache\" ]; then ")
                    .append("__tc_m2=\"-Duser.home=$__tc_cache/java-home")
                    .append(" -Dmaven.repo.local=$__tc_cache/m2/repository")
                    .append(" -Djava.io.tmpdir=$__tc_cache/tmp\"; ")
                    .append("mkdir -p \"$__tc_cache/java-home\" \"$__tc_cache/m2/repository\"")
                    .append(" \"$__tc_cache/tmp\" 2>/dev/null || true; ")
                    .append("export MAVEN_OPTS=\"__MAVEN_KEEP__$__tc_m2\"; ")
                    .append(settingsShell)
                    .append("fi; ");
        }
        if (go != null) {
            sb.append("export GOROOT=").append(quote(go.home())).append(" GOTOOLCHAIN=local; ");
            sb.append("if [ -n \"$__tc_cache\" ]; then ")
                    .append("export GOPATH=\"$__tc_cache/go\" GOCACHE=\"$__tc_cache/go-build\"")
                    .append(" GOMODCACHE=\"$__tc_cache/go/pkg/mod\" GOTMPDIR=\"$__tc_cache/tmp\"; ")
                    .append("mkdir -p \"$GOPATH\" \"$GOCACHE\" \"$GOMODCACHE\" \"$GOTMPDIR\"")
                    .append(" 2>/dev/null || true; fi; ");
        }
        if (node != null) {
            sb.append("if [ -n \"$__tc_cache\" ]; then ")
                    .append("export npm_config_cache=\"$__tc_cache/npm\"")
                    .append(" NPM_CONFIG_CACHE=\"$__tc_cache/npm\"")
                    .append(" XDG_CACHE_HOME=\"$__tc_cache/xdg\"; ")
                    .append("mkdir -p \"$npm_config_cache\" \"$XDG_CACHE_HOME\"")
                    .append(" 2>/dev/null || true; fi; ");
        }
        sb.append("unset __tc_cache __tc_m2; ");
        return sb.toString().replace("__MAVEN_KEEP__", "${MAVEN_OPTS:+$MAVEN_OPTS }");
    }

    private static final Pattern MAVEN_COMMAND =
            Pattern.compile("(?:^|[\\s/])(?:mvn|mvnw)(?:$|\\s)");
    private static final Pattern MAVEN_SETTINGS_OPTION =
            Pattern.compile(
                    "(?:^|\\s)['\"]?(?:--settings(?:=|\\s|['\"]|$)|-s(?:$|\\s|['\"]|/|\\./|\\.\\./))");

    /** Whether a Maven invocation in the user command already selects a settings file. */
    static boolean commandSpecifiesMavenSettings(String command) {
        if (command == null || command.isBlank()) {
            return false;
        }
        for (String segment : command.split("[;&|\\n]+")) {
            if (MAVEN_COMMAND.matcher(segment).find()
                    && MAVEN_SETTINGS_OPTION.matcher(segment).find()) {
                return true;
            }
        }
        return false;
    }

    /** Prompt section listing only verified toolchains; empty when none verified. */
    public static String promptSection(List<Detected> detected) {
        if (detected == null || detected.isEmpty()) {
            return "";
        }
        StringBuilder sb = new StringBuilder(PROMPT_MARKER);
        sb.append("\n当前运行环境已只读挂载以下工具链，可直接在 execute 中使用（无需下载安装）：");
        for (Detected d : detected) {
            sb.append("\n- ")
                    .append(d.language())
                    .append(' ')
                    .append(d.version())
                    .append("：")
                    .append(d.binDir());
        }
        boolean cache = detected.stream().anyMatch(d -> !"Python".equals(d.language()));
        if (cache) {
            sb.append("\n构建缓存位于当前会话工作区的 ")
                    .append(CACHE_DIR_NAME)
                    .append("/ 下，已自动配置为可写；工具链目录本身只读，不要往里写文件。");
        }
        return sb.toString();
    }

    static String quote(String value) {
        return "'" + value.replace("'", "'\\''") + "'";
    }
}
