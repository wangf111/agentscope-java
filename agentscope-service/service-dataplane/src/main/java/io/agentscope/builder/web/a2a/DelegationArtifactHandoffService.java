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
import java.util.stream.Stream;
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
        return snapshotDirectory(root);
    }

    static Map<String, String> snapshotDirectory(Path root) {
        Map<String, String> snap = new LinkedHashMap<>();
        if (root == null || !Files.isDirectory(root)) return snap;
        try (Stream<Path> walk = Files.walk(root, 6)) {
            walk.filter(Files::isRegularFile)
                    .forEach(
                            file -> {
                                Path rel = root.relativize(file);
                                if (shouldSkip(rel)) return;
                                try {
                                    String key = rel.toString().replace('\\', '/');
                                    String sig =
                                            Files.getLastModifiedTime(file).toMillis()
                                                    + ":"
                                                    + Files.size(file);
                                    snap.put(key, sig);
                                } catch (IOException ignored) {
                                    // Skip unreadable file
                                }
                            });
        } catch (IOException ignored) {
            // Best-effort snapshot
        }
        return snap;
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
        try (Stream<Path> walk = Files.walk(root, 6)) {
            walk.filter(Files::isRegularFile)
                    .forEach(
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
                                    String sig =
                                            Files.getLastModifiedTime(file).toMillis() + ":" + size;
                                    if (beforeSnapshot != null
                                            && sig.equals(beforeSnapshot.get(relStr))) {
                                        return;
                                    }
                                    byte[] bytes = Files.readAllBytes(file);
                                    String sha = sha256Hex(bytes);
                                    String b64 = Base64.getEncoder().encodeToString(bytes);
                                    Map<String, Object> item = new LinkedHashMap<>();
                                    item.put("filename", file.getFileName().toString());
                                    item.put("relPath", cleanRel);
                                    item.put(
                                            "contentType",
                                            guessContentType(file.getFileName().toString()));
                                    item.put("contentBase64", b64);
                                    item.put("sha256", sha);
                                    items.add(item);
                                    uploaded.add(cleanRel);
                                } catch (IOException ignored) {
                                    // Skip unreadable file
                                }
                            });
        } catch (IOException ex) {
            log.warn("Failed to scan workspace for artifacts: {}", ex.getMessage());
            return uploaded;
        }
        if (items.isEmpty()) return uploaded;
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("stepId", stepId);
        body.put("items", items);
        api.call("POST", "/api/internal/plaza/delegations/" + delegationId + "/artifacts", body);
        return uploaded;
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
