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

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

import java.nio.file.Files;
import java.nio.file.Path;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.web.server.ResponseStatusException;

class ForkWorkspaceUploadSupportTest {

    @TempDir Path tempDir;

    @Test
    void keepsPlainAndChineseFilenames() {
        assertThat(ForkWorkspaceUploadSupport.safeFilename("note.txt")).isEqualTo("note.txt");
        assertThat(ForkWorkspaceUploadSupport.safeFilename("粘贴图片.png")).isEqualTo("粘贴图片.png");
        assertThat(ForkWorkspaceUploadSupport.safeFilename("C:\\tmp\\shot.png"))
                .isEqualTo("shot.png");
    }

    @Test
    void rejectsPathTraversal() {
        assertThat(ForkWorkspaceUploadSupport.safeFilename("../secret.txt"))
                .isEqualTo("secret.txt");
        assertThatThrownBy(() -> ForkWorkspaceUploadSupport.safeFilename(".."))
                .isInstanceOf(ResponseStatusException.class);
    }

    @Test
    void uniquifiesExistingInboxNames() throws Exception {
        Path inbox = tempDir.resolve("inbox");
        Files.createDirectories(inbox);
        Files.writeString(inbox.resolve("shot.png"), "one");
        Path next = ForkWorkspaceUploadSupport.uniqueTarget(inbox, "shot.png");
        assertThat(next.getFileName().toString()).isEqualTo("shot-2.png");
    }
}
