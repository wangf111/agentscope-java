package io.agentscope.builder.web.api;

import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.builder.web.workspace.ForkWorkspaceUploadSupport;
import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.stream.Stream;
import org.springframework.core.io.ByteArrayResource;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.http.codec.multipart.FilePart;
import org.springframework.security.core.Authentication;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RequestPart;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/** Fork-only session workspace listing so Chat can download Bot deliverables. */
@RestController
@RequestMapping("/api/internal/sessions")
public class ForkInternalWorkspaceController {

    static final long MAX_FILE_BYTES = 20L * 1024 * 1024;
    static final Set<String> SKIP_DIRS =
            Set.of(
                    "memory",
                    "large_tool_results",
                    "agents",
                    "default",
                    ".git",
                    ".toolchain-cache",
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
    static final Set<String> SKIP_FILES =
            Set.of("MEMORY.md", "memory.md", ".DS_Store", "Thumbs.db");

    private final DataSessionService sessionService;
    private final SharedWorkspacePaths workspacePaths;

    public ForkInternalWorkspaceController(
            DataSessionService sessionService, SharedWorkspacePaths workspacePaths) {
        this.sessionService = sessionService;
        this.workspacePaths = workspacePaths;
    }

    @GetMapping("/{id}/workspace-files")
    public Mono<Map<String, Object>> list(@PathVariable("id") String id, Authentication auth) {
        requireInternal(auth);
        return Mono.fromCallable(() -> Map.<String, Object>of("items", listFiles(id)))
                .subscribeOn(Schedulers.boundedElastic());
    }

    @PostMapping(value = "/{id}/workspace-files", consumes = MediaType.MULTIPART_FORM_DATA_VALUE)
    public Mono<Map<String, Object>> upload(
            @PathVariable("id") String id,
            @RequestPart("file") FilePart file,
            Authentication auth) {
        requireInternal(auth);
        return Mono.fromCallable(() -> sessionRoot(id))
                .subscribeOn(Schedulers.boundedElastic())
                .flatMap(root -> ForkWorkspaceUploadSupport.save(root, file));
    }

    @GetMapping("/{id}/workspace-files/content")
    public Mono<ResponseEntity<ByteArrayResource>> content(
            @PathVariable("id") String id, @RequestParam("path") String path, Authentication auth) {
        requireInternal(auth);
        return Mono.fromCallable(() -> readFile(id, path)).subscribeOn(Schedulers.boundedElastic());
    }

    private List<Map<String, Object>> listFiles(String sessionId) throws IOException {
        Path root = sessionRoot(sessionId);
        List<Map<String, Object>> items = new ArrayList<>();
        if (!Files.isDirectory(root)) return items;
        try (Stream<Path> walk = Files.walk(root, 6)) {
            walk.filter(Files::isRegularFile)
                    .forEach(
                            file -> {
                                Path relative = root.relativize(file);
                                if (skip(relative)) return;
                                String name = file.getFileName().toString();
                                try {
                                    long size = Files.size(file);
                                    if (size <= 0 || size > MAX_FILE_BYTES) return;
                                    Map<String, Object> item = new LinkedHashMap<>();
                                    item.put("name", name);
                                    item.put("path", relative.toString().replace('\\', '/'));
                                    item.put("kind", "outbox");
                                    item.put("size", size);
                                    item.put("sha256", sha256Hex(file));
                                    item.put(
                                            "updated_at",
                                            Files.getLastModifiedTime(file).toMillis() / 1000.0);
                                    items.add(item);
                                } catch (IOException ignored) {
                                    // Skip unreadable files and keep listing the rest.
                                }
                            });
        }
        return items;
    }

    ResponseEntity<ByteArrayResource> readFile(String sessionId, String relative)
            throws IOException {
        Path root = sessionRoot(sessionId);
        Path target = resolveReadableTarget(root, relative);
        if (target == null) {
            throw new ResponseStatusException(HttpStatus.NOT_FOUND, "产物不存在");
        }
        byte[] bytes = Files.readAllBytes(target);
        String name = target.getFileName().toString();
        MediaType media =
                name.toLowerCase(Locale.ROOT).endsWith(".xlsx")
                        ? MediaType.parseMediaType(
                                "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
                        : MediaType.APPLICATION_OCTET_STREAM;
        String encoded =
                java.net.URLEncoder.encode(name, java.nio.charset.StandardCharsets.UTF_8)
                        .replace("+", "%20");
        return ResponseEntity.ok()
                .header(
                        HttpHeaders.CONTENT_DISPOSITION,
                        "attachment; filename=\"download\"; filename*=UTF-8''" + encoded)
                .contentType(media)
                .body(new ByteArrayResource(bytes));
    }

    static Path resolveReadableTarget(Path root, String relative) throws IOException {
        if (root == null || relative == null || relative.isBlank()) {
            return null;
        }
        String trimmed = relative.trim();
        Path direct = root.resolve(trimmed).normalize();
        if (direct.startsWith(root)
                && Files.isRegularFile(direct)
                && !skip(root.relativize(direct))) {
            return direct;
        }
        if (trimmed.contains("/") || trimmed.contains("\\") || trimmed.contains("..")) {
            return null;
        }
        if (!Files.isDirectory(root)) {
            return null;
        }
        try (Stream<Path> walk = Files.walk(root, 6)) {
            return walk.filter(Files::isRegularFile)
                    .filter(p -> !skip(root.relativize(p)))
                    .filter(p -> trimmed.equals(p.getFileName().toString()))
                    .findFirst()
                    .orElse(null);
        }
    }

    private Path sessionRoot(String sessionId) {
        ManagedSessionDto session = sessionService.requireById(sessionId);
        return workspacePaths.resolveSessionDataPath(session.ownerId(), session.id()).normalize();
    }

    static boolean skip(Path relative) {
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

    private static void requireInternal(Authentication authentication) {
        if (authentication == null
                || authentication.getAuthorities().stream()
                        .noneMatch(
                                authority ->
                                        InternalTokenAuthFilter.ROLE_INTERNAL.equals(
                                                authority.getAuthority()))) {
            throw new ResponseStatusException(
                    HttpStatus.FORBIDDEN, "Internal control-plane authentication is required");
        }
    }

    static String sha256Hex(Path file) {
        try {
            java.security.MessageDigest md = java.security.MessageDigest.getInstance("SHA-256");
            return java.util.HexFormat.of().formatHex(md.digest(Files.readAllBytes(file)));
        } catch (Exception ex) {
            return "";
        }
    }
}
