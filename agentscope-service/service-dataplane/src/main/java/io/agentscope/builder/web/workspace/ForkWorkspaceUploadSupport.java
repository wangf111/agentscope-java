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
package io.agentscope.builder.web.workspace;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.LinkedHashMap;
import java.util.Map;
import org.springframework.core.io.buffer.DataBuffer;
import org.springframework.core.io.buffer.DataBufferLimitException;
import org.springframework.core.io.buffer.DataBufferUtils;
import org.springframework.http.HttpStatus;
import org.springframework.http.codec.multipart.FilePart;
import org.springframework.web.server.ResponseStatusException;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/** Fork-only helpers that store Chat uploads under the session workspace inbox. */
public final class ForkWorkspaceUploadSupport {

    public static final long MAX_FILE_BYTES = 20L * 1024 * 1024;

    private ForkWorkspaceUploadSupport() {}

    public static String safeFilename(String name) {
        String raw = name == null ? "" : name.trim().replace('\\', '/');
        int slash = raw.lastIndexOf('/');
        if (slash >= 0) {
            raw = raw.substring(slash + 1).trim();
        }
        if (raw.isBlank() || ".".equals(raw) || "..".equals(raw)) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "文件名不合法");
        }
        return raw;
    }

    public static Path uniqueTarget(Path inbox, String filename) {
        Path target = inbox.resolve(filename).normalize();
        if (!target.startsWith(inbox)) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "文件名不合法");
        }
        if (!Files.exists(target)) {
            return target;
        }
        String base = filename;
        String ext = "";
        int dot = filename.lastIndexOf('.');
        if (dot > 0) {
            base = filename.substring(0, dot);
            ext = filename.substring(dot);
        }
        for (int i = 2; i < 1000; i++) {
            Path candidate = inbox.resolve(base + "-" + i + ext).normalize();
            if (!candidate.startsWith(inbox)) {
                throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "文件名不合法");
            }
            if (!Files.exists(candidate)) {
                return candidate;
            }
        }
        throw new ResponseStatusException(HttpStatus.CONFLICT, "同名文件太多，请换一个文件名");
    }

    public static Mono<Map<String, Object>> save(Path sessionRoot, FilePart file) {
        if (file == null) {
            return Mono.error(new ResponseStatusException(HttpStatus.BAD_REQUEST, "请选择要上传的文件"));
        }
        long declared = file.headers().getContentLength();
        if (declared > MAX_FILE_BYTES) {
            return Mono.error(
                    new ResponseStatusException(
                            HttpStatus.PAYLOAD_TOO_LARGE, "文件太大，请选择 20MB 以内的文件"));
        }
        return Mono.fromCallable(() -> prepareInbox(sessionRoot, file.filename()))
                .subscribeOn(Schedulers.boundedElastic())
                .flatMap(
                        target ->
                                DataBufferUtils.join(file.content(), (int) MAX_FILE_BYTES + 1)
                                        .switchIfEmpty(
                                                Mono.error(
                                                        new ResponseStatusException(
                                                                HttpStatus.BAD_REQUEST, "文件是空的")))
                                        .onErrorMap(
                                                DataBufferLimitException.class,
                                                ex ->
                                                        new ResponseStatusException(
                                                                HttpStatus.PAYLOAD_TOO_LARGE,
                                                                "文件太大，请选择 20MB 以内的文件"))
                                        .flatMap(
                                                buffer ->
                                                        Mono.fromCallable(
                                                                        () ->
                                                                                writeAndDescribe(
                                                                                        sessionRoot,
                                                                                        target,
                                                                                        buffer))
                                                                .subscribeOn(
                                                                        Schedulers.boundedElastic())
                                                                .doFinally(
                                                                        signal ->
                                                                                DataBufferUtils
                                                                                        .release(
                                                                                                buffer))));
    }

    private static Path prepareInbox(Path sessionRoot, String filename) throws IOException {
        Path root = sessionRoot.toAbsolutePath().normalize();
        Path inbox = root.resolve("inbox").normalize();
        if (!inbox.startsWith(root)) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "文件名不合法");
        }
        Files.createDirectories(inbox);
        Files.createDirectories(root.resolve("outbox"));
        return uniqueTarget(inbox, safeFilename(filename));
    }

    private static Map<String, Object> writeAndDescribe(
            Path sessionRoot, Path target, DataBuffer buffer) throws IOException {
        int size = buffer.readableByteCount();
        if (size <= 0) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "文件是空的");
        }
        if (size > MAX_FILE_BYTES) {
            throw new ResponseStatusException(HttpStatus.PAYLOAD_TOO_LARGE, "文件太大，请选择 20MB 以内的文件");
        }
        byte[] bytes = new byte[size];
        buffer.read(bytes);
        Files.write(target, bytes);
        Path root = sessionRoot.toAbsolutePath().normalize();
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("name", target.getFileName().toString());
        out.put("path", root.relativize(target).toString().replace('\\', '/'));
        out.put("size", (long) size);
        return out;
    }
}
