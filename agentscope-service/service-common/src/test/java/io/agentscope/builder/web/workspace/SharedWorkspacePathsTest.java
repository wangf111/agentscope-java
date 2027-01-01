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

import java.nio.file.Path;
import java.util.HashSet;
import java.util.Set;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class SharedWorkspacePathsTest {

    @TempDir Path root;

    @Test
    void stableKey_isDeterministicAndDistinctForDifferentIds() {
        assertThat(SharedWorkspacePaths.stableKey("bot-a"))
                .isEqualTo(SharedWorkspacePaths.stableKey("bot-a"));
        assertThat(SharedWorkspacePaths.stableKey("bot-a"))
                .isNotEqualTo(SharedWorkspacePaths.stableKey("bot-b"));
        assertThat(SharedWorkspacePaths.stableKey("user-1"))
                .isNotEqualTo(SharedWorkspacePaths.stableKey("user-2"));
    }

    @Test
    void resolveUserBotMemoryPath_isolatesBotAndUserAndRejectsBlank() {
        SharedWorkspacePaths paths = new SharedWorkspacePaths(root);
        Path a1 = paths.resolveUserBotMemoryPath("bot-a", "user-1");
        Path a2 = paths.resolveUserBotMemoryPath("bot-a", "user-2");
        Path b1 = paths.resolveUserBotMemoryPath("bot-b", "user-1");
        Path a1Again = paths.resolveUserBotMemoryPath("bot-a", "user-1");

        assertThat(a1).isEqualTo(a1Again);
        assertThat(a1).isNotEqualTo(a2);
        assertThat(a1).isNotEqualTo(b1);
        assertThat(a2).isNotEqualTo(b1);
        assertThat(a1.toString()).contains("user-bot-memory");
        assertThat(a1.getFileName().toString()).isEqualTo(SharedWorkspacePaths.stableKey("user-1"));
        assertThat(a1.getParent().getFileName().toString())
                .isEqualTo(SharedWorkspacePaths.stableKey("bot-a"));

        Set<Path> unique = new HashSet<>();
        unique.add(a1);
        unique.add(a2);
        unique.add(b1);
        unique.add(paths.resolveUserBotMemoryPath("bot-a", "user-1"));
        assertThat(unique).hasSize(3);

        assertThatThrownBy(() -> paths.resolveUserBotMemoryPath(" ", "user-1"))
                .isInstanceOf(IllegalArgumentException.class);
        assertThatThrownBy(() -> paths.resolveUserBotMemoryPath("bot-a", ""))
                .isInstanceOf(IllegalArgumentException.class);
    }

    @Test
    void collisionSmoke_manyIdsMapToDistinctKeys() {
        Set<String> keys = new HashSet<>();
        for (int i = 0; i < 500; i++) {
            keys.add(SharedWorkspacePaths.stableKey("bot-" + i));
            keys.add(SharedWorkspacePaths.stableKey("user-" + i));
        }
        assertThat(keys).hasSize(1000);
    }
}
