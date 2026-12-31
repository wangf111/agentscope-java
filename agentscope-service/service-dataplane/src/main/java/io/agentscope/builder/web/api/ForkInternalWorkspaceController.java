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

    private static final Set<String> SKIP_DIRS =
            Set.of("memory", "large_tool_results", "agents", "default", ".git", "__pycache__");
    private static final Set<String> DELIVERABLE_EXT =
            Set.of(".xlsx", ".xls", ".csv", ".pdf", ".zip", ".md", ".txt", ".json", ".docx");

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
        try (Stream<Path> walk = Files.walk(root, 4)) {
            walk.filter(Files::isRegularFile)
                    .forEach(
                            file -> {
                                Path relative = root.relativize(file);
                                if (skip(relative)) return;
                                String name = file.getFileName().toString();
                                if (name.startsWith(".") || !deliverable(name)) return;
                                try {
                                    Map<String, Object> item = new LinkedHashMap<>();
                                    item.put("name", name);
                                    item.put("path", relative.toString().replace('\\', '/'));
                                    item.put("kind", "outbox");
                                    item.put("size", Files.size(file));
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

    private ResponseEntity<ByteArrayResource> readFile(String sessionId, String relative)
            throws IOException {
        Path root = sessionRoot(sessionId);
        Path target = root.resolve(relative).normalize();
        if (!target.startsWith(root)
                || !Files.isRegularFile(target)
                || skip(root.relativize(target))) {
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

    private Path sessionRoot(String sessionId) {
        ManagedSessionDto session = sessionService.requireById(sessionId);
        return workspacePaths.resolveSessionDataPath(session.ownerId(), session.id()).normalize();
    }

    private static boolean skip(Path relative) {
        for (Path part : relative) {
            if (SKIP_DIRS.contains(part.toString())) return true;
        }
        return false;
    }

    private static boolean deliverable(String name) {
        String lower = name.toLowerCase(Locale.ROOT);
        for (String ext : DELIVERABLE_EXT) {
            if (lower.endsWith(ext)) return true;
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
}
