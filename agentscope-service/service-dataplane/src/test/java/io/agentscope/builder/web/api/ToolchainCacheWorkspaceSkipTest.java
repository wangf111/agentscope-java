package io.agentscope.builder.web.api;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.nio.file.Path;
import org.junit.jupiter.api.Test;

class ToolchainCacheWorkspaceSkipTest {

    @Test
    void toolchainCacheIsExcludedFromWorkspaceListing() {
        assertTrue(
                ForkInternalWorkspaceController.skip(
                        Path.of("sess-a/.toolchain-cache/npm/_cacache/x")));
        assertFalse(ForkInternalWorkspaceController.skip(Path.of("sess-a/result.txt")));
    }
}
