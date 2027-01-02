package io.agentscope.builder.web.config;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertThrows;

import java.util.Map;
import org.junit.jupiter.api.Test;
import org.springframework.context.support.GenericApplicationContext;
import org.springframework.core.env.MapPropertySource;

class DataPlaneEndpointInitializerTest {

    @Test
    void rejectsMissingControlPlaneOrDbUrl() {
        DataPlaneEndpointInitializer initializer = new DataPlaneEndpointInitializer();
        GenericApplicationContext empty = new GenericApplicationContext();
        assertThrows(IllegalStateException.class, () -> initializer.initialize(empty));

        GenericApplicationContext missingDb = new GenericApplicationContext();
        missingDb
                .getEnvironment()
                .getPropertySources()
                .addFirst(
                        new MapPropertySource(
                                "test",
                                Map.of("builder.control-plane-url", "http://control.test:8081")));
        assertThrows(IllegalStateException.class, () -> initializer.initialize(missingDb));
    }

    @Test
    void acceptsExplicitControlPlaneAndJdbcUrl() {
        DataPlaneEndpointInitializer initializer = new DataPlaneEndpointInitializer();
        GenericApplicationContext ctx = new GenericApplicationContext();
        ctx.getEnvironment()
                .getPropertySources()
                .addFirst(
                        new MapPropertySource(
                                "test",
                                Map.of(
                                        "builder.control-plane-url", "http://control.test:8081",
                                        "spring.datasource.url", "jdbc:h2:mem:dpTest")));
        assertDoesNotThrow(() -> initializer.initialize(ctx));
    }
}
