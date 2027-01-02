package io.agentscope.builder.web.config;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertThrows;

import java.util.Map;
import org.junit.jupiter.api.Test;
import org.springframework.context.support.GenericApplicationContext;
import org.springframework.core.env.MapPropertySource;

class SchedulerEndpointInitializerTest {

    @Test
    void rejectsMissingEndpointsOrDbUrl() {
        SchedulerEndpointInitializer initializer = new SchedulerEndpointInitializer();
        GenericApplicationContext ctx = new GenericApplicationContext();
        assertThrows(IllegalStateException.class, () -> initializer.initialize(ctx));
    }

    @Test
    void acceptsExplicitEndpointsAndJdbcUrl() {
        SchedulerEndpointInitializer initializer = new SchedulerEndpointInitializer();
        GenericApplicationContext ctx = new GenericApplicationContext();
        ctx.getEnvironment()
                .getPropertySources()
                .addFirst(
                        new MapPropertySource(
                                "test",
                                Map.of(
                                        "builder.control-plane-url", "http://control.test:8081",
                                        "builder.data-plane-url", "http://data.test:8082",
                                        "spring.datasource.url", "jdbc:h2:mem:schedTest")));
        assertDoesNotThrow(() -> initializer.initialize(ctx));
    }
}
