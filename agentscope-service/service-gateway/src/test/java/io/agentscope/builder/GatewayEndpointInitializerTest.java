package io.agentscope.builder;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertThrows;

import java.util.Map;
import org.junit.jupiter.api.Test;
import org.springframework.context.support.GenericApplicationContext;
import org.springframework.core.env.MapPropertySource;

class GatewayEndpointInitializerTest {

    @Test
    void rejectsMissingOrInvalidUpstreamUrls() {
        GatewayEndpointInitializer initializer = new GatewayEndpointInitializer();
        GenericApplicationContext missing = new GenericApplicationContext();
        assertThrows(IllegalStateException.class, () -> initializer.initialize(missing));

        GenericApplicationContext partial = new GenericApplicationContext();
        partial.getEnvironment()
                .getPropertySources()
                .addFirst(
                        new MapPropertySource(
                                "test",
                                Map.of(
                                        "builder.control-plane-url", "http://control:8081",
                                        "builder.data-plane-url", "   ",
                                        "builder.scheduler-plane-url", "http://scheduler:8083")));
        assertThrows(IllegalStateException.class, () -> initializer.initialize(partial));
    }

    @Test
    void acceptsExplicitValidUpstreamUrls() {
        GatewayEndpointInitializer initializer = new GatewayEndpointInitializer();
        GenericApplicationContext valid = new GenericApplicationContext();
        valid.getEnvironment()
                .getPropertySources()
                .addFirst(
                        new MapPropertySource(
                                "test",
                                Map.of(
                                        "builder.control-plane-url", "http://control.test:8081",
                                        "builder.data-plane-url", "http://data.test:8082",
                                        "builder.scheduler-plane-url",
                                                "http://scheduler.test:8083")));
        assertDoesNotThrow(() -> initializer.initialize(valid));
    }
}
