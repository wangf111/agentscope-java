package io.agentscope.builder.web.a2a;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Base64;
import java.util.HexFormat;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;

/**
 * Handles cross-Bot file handoff for A2A delegations (Item C): collects newly created or modified
 * deliverables from a child Bot's scope workspace and materializes prior chain artifacts into the
 * next Bot's scope workspace.
 */
@Service
public class DelegationArtifactHandoffService {

    private static final Logger log =
            LoggerFactory.getLogger(DelegationArtifactHandoffService.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final long MAX_FILE_BYTES = 2 * 1024 * 1024;
    private static final int MAX_FILES_PER_STEP = 30;
    private static final Set<String> SKIP_DIRS =
            Set.of(
                    "memory",
                    "large_tool_results",
                    "agents",
                    "default",
                    ".git",
                    "__pycache__",
                    "node_modules",
                    ".venv",
                    "venv",
                    "target",
                    "dist",
                    "build",
                    ".pytest_cache",
                    ".mypy_cache",
                    ".tox");
    private static final Set<String> SKIP_FILES =
            Set.of("MEMORY.md", "memory.md", ".DS_Store", "Thumbs.db");

    @FunctionalInterface
    interface ControlPlaneApi {
        String call(String method, String path, Object body);
    }

    private final ControlPlaneApi api;
    private final SharedWorkspacePaths workspacePaths;

    @Autowired
    public DelegationArtifactHandoffService(
            ControlPlaneClient controlPlaneClient, SharedWorkspacePaths workspacePaths) {
        this(
                controlPlaneClient == null
                        ? (m, p, b) -> "{}"
                        : controlPlaneClient::callDelegationApi,
                workspacePaths);
    }

    DelegationArtifactHandoffService(ControlPlaneApi api, SharedWorkspacePaths workspacePaths) {
        this.api = api;
        this.workspacePaths = workspacePaths;
    }

    /** Captures (relPath -> lastModifiedMillis + ":" + size) before a Bot step executes. */
    public Map<String, String> snapshotWorkspace(String ownerId, String sessionId) {
        Path root = workspacePaths.resolveSessionDataPath(ownerId, sessionId);
        Map<String, String> snap = new LinkedHashMap<>(snapshotDirectory(root));
        snap.put(SNAPSHOT_TIME_KEY, Long.toString(System.currentTimeMillis()));
        for (Path ref : referencedExternalFiles(root)) {
            try {
                snap.put(
                        TRANSCRIPT_PREFIX + ref,
                        Files.getLastModifiedTime(ref).toMillis() + ":" + Files.size(ref));
            } catch (IOException ignored) {
                // ignore unreadable referenced file
            }
        }
        for (ExtraRoot extra : extraRoots()) {
            for (Map.Entry<String, String> e : snapshotDirectory(extra.root()).entrySet()) {
                snap.put(extra.prefix() + e.getKey(), e.getValue());
            }
        }
        return snap;
    }

    /**
     * Locations outside the per-session directory where Bots commonly write deliverables: the shared
     * workspace root (the default working directory of local {@code execute}) and the conventional
     * {@code /workspace} directory named by the sandbox guidance. Neither is scanned under {@code
     * sessions/}, which holds every session's private directory.
     */
    record ExtraRoot(String prefix, Path root) {}

    List<ExtraRoot> extraRoots() {
        List<ExtraRoot> roots = new ArrayList<>();
        roots.add(
                new ExtraRoot(
                        "@shared/", workspacePaths.workspaceRoot().toAbsolutePath().normalize()));
        return roots;
    }

    static final String EXTRA_DELIVERABLE_DIR = "deliverables";
    static final String SNAPSHOT_TIME_KEY = "@snapshotTime";
    static final String TRANSCRIPT_PREFIX = "@transcript/";

    static Map<String, String> snapshotDirectory(Path root) {
        Map<String, String> snap = new LinkedHashMap<>();
        if (root == null || !Files.isDirectory(root)) return snap;
        walkFiles(
                root,
                file -> {
                    Path rel = root.relativize(file);
                    if (shouldSkip(rel)) return;
                    try {
                        String key = rel.toString().replace('\\', '/');
                        String sig =
                                Files.getLastModifiedTime(file).toMillis() + ":" + Files.size(file);
                        snap.put(key, sig);
                    } catch (IOException ignored) {
                        // Skip unreadable file
                    }
                });
        return snap;
    }

    /** Walks regular files up to depth 6, skipping unreadable entries instead of aborting. */
    static void walkFiles(Path root, java.util.function.Consumer<Path> visitor) {
        try {
            Files.walkFileTree(
                    root,
                    java.util.EnumSet.noneOf(java.nio.file.FileVisitOption.class),
                    6,
                    new java.nio.file.SimpleFileVisitor<Path>() {
                        @Override
                        public java.nio.file.FileVisitResult visitFile(
                                Path file, java.nio.file.attribute.BasicFileAttributes attrs) {
                            if (attrs.isRegularFile()) visitor.accept(file);
                            return java.nio.file.FileVisitResult.CONTINUE;
                        }

                        @Override
                        public java.nio.file.FileVisitResult visitFileFailed(
                                Path file, IOException exc) {
                            return java.nio.file.FileVisitResult.CONTINUE;
                        }
                    });
        } catch (IOException ignored) {
            // Best-effort scan
        }
    }

    /**
     * Fetches artifacts from earlier rounds of {@code chainId} and writes them into the target
     * Bot's scope workspace. Returns the list of relative paths written.
     */
    public List<String> materializeChainArtifacts(
            String chainId, String ownerId, String scopeSessionId) {
        return materializeChainArtifacts(chainId, ownerId, scopeSessionId, true);
    }

    public List<String> materializeChainArtifacts(
            String chainId, String ownerId, String scopeSessionId, boolean writeSessionSubdir) {
        List<String> written = new ArrayList<>();
        if (chainId == null || chainId.isBlank()) return written;
        String raw =
                api.call(
                        "GET",
                        "/api/internal/plaza/delegation-chains/" + chainId + "/artifacts",
                        null);
        try {
            JsonNode items = MAPPER.readTree(raw).path("items");
            if (!items.isArray() || items.isEmpty()) return written;
            Path root = workspacePaths.resolveSessionDataPath(ownerId, scopeSessionId);
            Files.createDirectories(root);
            for (JsonNode it : items) {
                String rel = it.path("relPath").asText(it.path("filename").asText("")).trim();
                String b64 = it.path("contentBase64").asText("").trim();
                if (rel.isEmpty() || rel.contains("..") || rel.startsWith("/") || b64.isEmpty()) {
                    continue;
                }
                Path target = root.resolve(rel).normalize();
                if (!target.startsWith(root)) continue;
                Files.createDirectories(target.getParent());
                byte[] bytes = Base64.getDecoder().decode(b64);
                Files.write(target, bytes);
                if (writeSessionSubdir && scopeSessionId != null && !scopeSessionId.isBlank()) {
                    Path nsRoot = root.resolve(scopeSessionId).normalize();
                    Path nsTarget = nsRoot.resolve(rel).normalize();
                    if (nsTarget.startsWith(nsRoot)) {
                        Files.createDirectories(nsTarget.getParent());
                        Files.write(nsTarget, bytes);
                    }
                }
                written.add(rel);
            }
        } catch (Exception ex) {
            log.warn(
                    "Failed to materialize chain artifacts for chainId={}: {}",
                    chainId,
                    ex.getMessage());
        }
        return written;
    }

    /**
     * Collects files newly created or modified during a Bot step and uploads them to {@code
     * cp.bot_delegation_artifacts}. Returns the list of uploaded relative paths.
     */
    public List<String> collectAndUploadArtifacts(
            String delegationId,
            String stepId,
            String ownerId,
            String scopeSessionId,
            Map<String, String> beforeSnapshot) {
        List<String> uploaded = new ArrayList<>();
        Path root = workspacePaths.resolveSessionDataPath(ownerId, scopeSessionId);
        if (!Files.isDirectory(root)) return uploaded;

        List<Map<String, Object>> items = new ArrayList<>();
        {
            java.util.function.Consumer<Path> sessionVisitor =
                    file -> {
                        if (items.size() >= MAX_FILES_PER_STEP) return;
                        Path rel = root.relativize(file);
                        if (shouldSkip(rel)) return;
                        try {
                            long size = Files.size(file);
                            if (size <= 0 || size > MAX_FILE_BYTES) return;
                            String relStr = rel.toString().replace('\\', '/');
                            String cleanRel = relStr;
                            if (scopeSessionId != null
                                    && !scopeSessionId.isBlank()
                                    && cleanRel.startsWith(scopeSessionId + "/")) {
                                cleanRel = cleanRel.substring(scopeSessionId.length() + 1);
                            }
                            String sig = Files.getLastModifiedTime(file).toMillis() + ":" + size;
                            if (beforeSnapshot != null && sig.equals(beforeSnapshot.get(relStr))) {
                                return;
                            }
                            byte[] bytes = Files.readAllBytes(file);
                            String sha = sha256Hex(bytes);
                            String b64 = Base64.getEncoder().encodeToString(bytes);
                            Map<String, Object> item = new LinkedHashMap<>();
                            item.put("filename", file.getFileName().toString());
                            item.put("relPath", cleanRel);
                            item.put(
                                    "contentType", guessContentType(file.getFileName().toString()));
                            item.put("contentBase64", b64);
                            item.put("sha256", sha);
                            items.add(item);
                            uploaded.add(cleanRel);
                        } catch (IOException ignored) {
                            // Skip unreadable file
                        }
                    };
            walkFiles(root, sessionVisitor);
        }
        collectExtraRootArtifacts(root, beforeSnapshot, items, uploaded);
        collectTranscriptReferencedArtifacts(root, beforeSnapshot, items, uploaded);
        if (items.isEmpty()) return uploaded;
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("stepId", stepId);
        body.put("items", items);
        api.call("POST", "/api/internal/plaza/delegations/" + delegationId + "/artifacts", body);
        return uploaded;
    }

    /**
     * Collects files created or modified during this step under the extra roots (shared workspace
     * root and {@code /workspace}). Each file keeps its path relative to that root, placed under
     * {@code deliverables/} so subdirectory structure is preserved and basenames never collide with
     * session-workspace files. Files already present with identical content anywhere in the session
     * workspace are not duplicated.
     */
    private void collectExtraRootArtifacts(
            Path sessionRoot,
            Map<String, String> beforeSnapshot,
            List<Map<String, Object>> items,
            List<String> uploaded) {
        Set<String> seenHashes = new java.util.HashSet<>();
        Set<String> seenRel = new java.util.HashSet<>();
        for (Map<String, Object> it : items) {
            seenHashes.add(String.valueOf(it.get("sha256")));
            seenRel.add(String.valueOf(it.get("relPath")));
        }
        if (Files.isDirectory(sessionRoot)) {
            {
                java.util.function.Consumer<Path> hashVisitor =
                        f -> {
                            try {
                                if (Files.size(f) <= MAX_FILE_BYTES) {
                                    seenHashes.add(sha256Hex(Files.readAllBytes(f)));
                                }
                            } catch (IOException ignored) {
                                // ignore unreadable file
                            }
                        };
                walkFiles(sessionRoot, hashVisitor);
            }
        }
        Path shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize();
        for (ExtraRoot extra : extraRoots()) {
            Path extraRoot = extra.root();
            if (!Files.isDirectory(extraRoot)) continue;
            {
                java.util.function.Consumer<Path> extraVisitor =
                        file -> {
                            if (items.size() >= MAX_FILES_PER_STEP) return;
                            Path rel = extraRoot.relativize(file);
                            String top = rel.getName(0).toString();
                            if ("sessions".equals(top)) return;
                            if (extraRoot.equals(shared) == false
                                    && file.toAbsolutePath().normalize().startsWith(shared)) {
                                return;
                            }
                            if (shouldSkip(rel)) return;
                            try {
                                long size = Files.size(file);
                                if (size <= 0 || size > MAX_FILE_BYTES) return;
                                String relStr = rel.toString().replace('\\', '/');
                                String sig =
                                        Files.getLastModifiedTime(file).toMillis() + ":" + size;
                                if (beforeSnapshot != null
                                        && sig.equals(
                                                beforeSnapshot.get(extra.prefix() + relStr))) {
                                    return;
                                }
                                byte[] bytes = Files.readAllBytes(file);
                                String sha = sha256Hex(bytes);
                                if (!seenHashes.add(sha)) return;
                                String outRel = EXTRA_DELIVERABLE_DIR + "/" + relStr;
                                if (!seenRel.add(outRel)) return;
                                Map<String, Object> item = new LinkedHashMap<>();
                                item.put("filename", file.getFileName().toString());
                                item.put("relPath", outRel);
                                item.put(
                                        "contentType",
                                        guessContentType(file.getFileName().toString()));
                                item.put(
                                        "contentBase64", Base64.getEncoder().encodeToString(bytes));
                                item.put("sha256", sha);
                                items.add(item);
                                uploaded.add(outRel);
                            } catch (IOException ignored) {
                                // skip unreadable file
                            }
                        };
                walkFiles(extraRoot, extraVisitor);
            }
        }
    }

    /**
     * Collects files outside the session workspace that this step referenced by absolute path in its
     * own transcript, e.g. a report written to the conventional external workspace directory named by
     * the sandbox guidance. Only paths under the shared workspace root or that conventional directory
     * qualify, never anything under sessions/, and only files created or modified since step start.
     */
    private void collectTranscriptReferencedArtifacts(
            Path sessionRoot,
            Map<String, String> beforeSnapshot,
            List<Map<String, Object>> items,
            List<String> uploaded) {
        Set<String> seenHashes = new java.util.HashSet<>();
        Set<String> seenRel = new java.util.HashSet<>();
        for (Map<String, Object> it : items) {
            seenHashes.add(String.valueOf(it.get("sha256")));
            seenRel.add(String.valueOf(it.get("relPath")));
        }
        long startedAt = 0L;
        if (beforeSnapshot != null && beforeSnapshot.get(SNAPSHOT_TIME_KEY) != null) {
            try {
                startedAt = Long.parseLong(beforeSnapshot.get(SNAPSHOT_TIME_KEY));
            } catch (NumberFormatException ignored) {
                startedAt = 0L;
            }
        }
        Path shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize();
        Path conventional = Path.of("/workspace").toAbsolutePath().normalize();
        for (Path file : referencedExternalFiles(sessionRoot)) {
            if (items.size() >= MAX_FILES_PER_STEP) break;
            try {
                String sig = Files.getLastModifiedTime(file).toMillis() + ":" + Files.size(file);
                if (beforeSnapshot != null
                        && sig.equals(beforeSnapshot.get(TRANSCRIPT_PREFIX + file))) {
                    continue;
                }
                if (startedAt > 0
                        && Files.getLastModifiedTime(file).toMillis() < startedAt - 2000L) {
                    continue;
                }
                long size = Files.size(file);
                if (size <= 0 || size > MAX_FILE_BYTES) continue;
                Path base = file.startsWith(shared) ? shared : conventional;
                String relStr = base.relativize(file).toString().replace('\\', '/');
                if (relStr.startsWith("sessions/")) continue;
                if (shouldSkip(Path.of(relStr))) continue;
                byte[] bytes = Files.readAllBytes(file);
                String sha = sha256Hex(bytes);
                if (!seenHashes.add(sha)) continue;
                String outRel = EXTRA_DELIVERABLE_DIR + "/" + relStr;
                if (!seenRel.add(outRel)) continue;
                Map<String, Object> item = new LinkedHashMap<>();
                item.put("filename", file.getFileName().toString());
                item.put("relPath", outRel);
                item.put("contentType", guessContentType(file.getFileName().toString()));
                item.put("contentBase64", Base64.getEncoder().encodeToString(bytes));
                item.put("sha256", sha);
                items.add(item);
                uploaded.add(outRel);
            } catch (IOException ignored) {
                // skip unreadable file
            }
        }
    }

    /** Absolute file paths mentioned in this session transcript that are eligible deliverables. */
    List<Path> referencedExternalFiles(Path sessionRoot) {
        java.util.LinkedHashSet<Path> found = new java.util.LinkedHashSet<>();
        if (sessionRoot == null || !Files.isDirectory(sessionRoot)) {
            return new ArrayList<>(found);
        }
        Path shared = workspacePaths.workspaceRoot().toAbsolutePath().normalize();
        Path sessionsDir = shared.resolve("sessions");
        Path conventional = Path.of("/workspace").toAbsolutePath().normalize();
        java.util.regex.Pattern pathPattern =
                java.util.regex.Pattern.compile("/[^\\s\"'`<>|:*?()\\\\,;]+");
        walkFiles(
                sessionRoot,
                f -> {
                    String n = f.getFileName().toString();
                    if (!n.endsWith(".jsonl")) return;
                    try {
                        if (Files.size(f) > 50L * 1024 * 1024) return;
                        String text = Files.readString(f, java.nio.charset.StandardCharsets.UTF_8);
                        java.util.regex.Matcher m = pathPattern.matcher(text);
                        while (m.find()) {
                            String raw = m.group();
                            while (!raw.isEmpty()
                                    && ".,]}:".indexOf(raw.charAt(raw.length() - 1)) >= 0) {
                                raw = raw.substring(0, raw.length() - 1);
                            }
                            Path cand;
                            try {
                                cand = Path.of(raw).normalize();
                            } catch (RuntimeException ex) {
                                continue;
                            }
                            if (!Files.isRegularFile(cand)) continue;
                            cand = cand.toAbsolutePath().normalize();
                            if (cand.startsWith(sessionRoot)) continue;
                            if (cand.startsWith(sessionsDir)) continue;
                            if (cand.startsWith(shared) || cand.startsWith(conventional)) {
                                found.add(cand);
                            }
                        }
                    } catch (IOException ignored) {
                        // ignore unreadable transcript
                    }
                });
        return new ArrayList<>(found);
    }

    static boolean shouldSkip(Path relative) {
        if (relative == null) return true;
        int count = relative.getNameCount();
        for (int i = 0; i < count; i++) {
            String part = relative.getName(i).toString();
            if (part.startsWith(".") || SKIP_DIRS.contains(part)) {
                return true;
            }
            if (i == count - 1 && SKIP_FILES.contains(part)) {
                return true;
            }
        }
        return false;
    }

    static String sha256Hex(byte[] bytes) {
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            return HexFormat.of().formatHex(md.digest(bytes));
        } catch (Exception ex) {
            return "";
        }
    }

    private static String guessContentType(String filename) {
        String lower = filename.toLowerCase();
        if (lower.endsWith(".py")) return "text/x-python";
        if (lower.endsWith(".txt") || lower.endsWith(".log")) return "text/plain";
        if (lower.endsWith(".md")) return "text/markdown";
        if (lower.endsWith(".json")) return "application/json";
        if (lower.endsWith(".js") || lower.endsWith(".mjs")) return "text/javascript";
        if (lower.endsWith(".ts")) return "text/typescript";
        if (lower.endsWith(".java")) return "text/x-java-source";
        if (lower.endsWith(".go")) return "text/x-go";
        return "application/octet-stream";
    }
}
