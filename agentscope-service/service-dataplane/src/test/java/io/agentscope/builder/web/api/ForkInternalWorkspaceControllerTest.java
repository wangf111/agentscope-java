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
package io.agentscope.builder.web.api;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.builder.web.workspace.SharedWorkspacePaths;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.mockito.Mockito;
import org.springframework.security.authentication.UsernamePasswordAuthenticationToken;
import org.springframework.security.core.authority.SimpleGrantedAuthority;

class ForkInternalWorkspaceControllerTest {

    @Test
    void listsPythonAndCodeFilesWhileExcludingHiddenDepsMemoryAndOversized(@TempDir Path tempDir)
            throws Exception {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(tempDir);
        DataSessionService sessionService = Mockito.mock(DataSessionService.class);
        ManagedSessionDto sess = Mockito.mock(ManagedSessionDto.class);
        Mockito.when(sess.id()).thenReturn("sess_coord_1");
        Mockito.when(sess.ownerId()).thenReturn("namespace:default:default");
        Mockito.when(sessionService.requireById("sess_coord_1")).thenReturn(sess);

        Path root = paths.resolveSessionDataPath("namespace:default:default", "sess_coord_1");
        Files.createDirectories(root.resolve("src"));
        Files.createDirectories(root.resolve(".git"));
        Files.createDirectories(root.resolve("__pycache__"));
        Files.createDirectories(root.resolve("node_modules/pkg"));
        Files.createDirectories(root.resolve(".venv/bin"));

        Files.writeString(root.resolve("text_stats.py"), "print('hi')\n");
        Files.writeString(root.resolve("src/test_text_stats.py"), "import unittest\n");
        Files.writeString(root.resolve("README.md"), "# readme\n");
        Files.writeString(root.resolve("MEMORY.md"), "# internal memory\n");
        Files.writeString(root.resolve(".hidden.py"), "secret\n");
        Files.writeString(root.resolve(".git/HEAD"), "ref: refs/heads/main\n");
        Files.writeString(root.resolve("__pycache__/mod.pyc"), "bytecode\n");
        Files.writeString(root.resolve("node_modules/pkg/index.js"), "module.exports={}\n");
        Files.writeString(root.resolve(".venv/bin/python"), "bin\n");

        ForkInternalWorkspaceController ctrl =
                new ForkInternalWorkspaceController(sessionService, paths);
        var auth =
                new UsernamePasswordAuthenticationToken(
                        "internal",
                        "",
                        List.of(new SimpleGrantedAuthority(InternalTokenAuthFilter.ROLE_INTERNAL)));

        Map<String, Object> resp = ctrl.list("sess_coord_1", auth).block();
        @SuppressWarnings("unchecked")
        List<Map<String, Object>> items = (List<Map<String, Object>>) resp.get("items");
        List<String> rels = items.stream().map(m -> String.valueOf(m.get("path"))).toList();

        assertTrue(rels.contains("text_stats.py"), "Must list .py deliverable: " + rels);
        assertTrue(
                rels.contains("src/test_text_stats.py"),
                "Must list nested .py deliverable: " + rels);
        assertTrue(rels.contains("README.md"), "Must list README.md: " + rels);
        assertFalse(rels.contains("MEMORY.md"), "Must exclude internal MEMORY.md: " + rels);
        assertFalse(
                rels.stream()
                        .anyMatch(
                                p ->
                                        p.contains(".git")
                                                || p.contains("__pycache__")
                                                || p.contains("node_modules")
                                                || p.contains(".venv")
                                                || p.startsWith(".")),
                "Must exclude hidden and dependency directories: " + rels);

        // Verify download works for .py file
        var download = ctrl.content("sess_coord_1", "text_stats.py", auth).block();
        assertTrue(download != null && download.getBody() != null);
        assertTrue(new String(download.getBody().getByteArray()).contains("print('hi')"));
    }

    @Test
    void resolveReadableTargetSupportsExactPathAndSafeBasenameFallback(@TempDir Path root)
            throws Exception {
        Path nested = Files.createDirectories(root.resolve("outbox"));
        Path pyFile = nested.resolve("text_stats.py");
        Files.writeString(pyFile, "def count(): return 1\n");
        Path hiddenDir = Files.createDirectories(root.resolve(".git"));
        Files.writeString(hiddenDir.resolve("config"), "secret");

        assertEquals(
                pyFile,
                ForkInternalWorkspaceController.resolveReadableTarget(
                        root, "outbox/text_stats.py"));
        assertEquals(
                pyFile,
                ForkInternalWorkspaceController.resolveReadableTarget(root, "text_stats.py"));
        assertEquals(
                null, ForkInternalWorkspaceController.resolveReadableTarget(root, ".git/config"));
        assertEquals(null, ForkInternalWorkspaceController.resolveReadableTarget(root, "config"));
        assertEquals(
                null, ForkInternalWorkspaceController.resolveReadableTarget(root, "../outside.py"));
    }
}
