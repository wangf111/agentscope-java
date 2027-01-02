package io.agentscope.builder.web.a2a;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.nio.file.Path;
import org.junit.jupiter.api.Test;

class ToolchainCacheArtifactSkipTest {

    @Test
    void toolchainCacheIsExcludedFromDelegationArtifacts() {
        assertTrue(
                DelegationArtifactHandoffService.shouldSkip(
                        Path.of("sess-a/.toolchain-cache/go-build/cache.bin")));
        assertTrue(
                DelegationArtifactHandoffService.shouldSkip(
                        Path.of(".toolchain-cache/m2/repository/a.jar")));
        assertFalse(DelegationArtifactHandoffService.shouldSkip(Path.of("sess-a/result.txt")));
    }
}
