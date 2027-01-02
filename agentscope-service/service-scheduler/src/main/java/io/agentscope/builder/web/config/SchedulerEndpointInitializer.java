package io.agentscope.builder.web.config;

import org.springframework.context.ApplicationContextInitializer;
import org.springframework.context.ConfigurableApplicationContext;
import org.springframework.core.env.Environment;

/** Fails fast before DataSource / bean initialization when required scheduler endpoints are unset. */
public class SchedulerEndpointInitializer
        implements ApplicationContextInitializer<ConfigurableApplicationContext> {

    @Override
    public void initialize(ConfigurableApplicationContext applicationContext) {
        Environment env = applicationContext.getEnvironment();
        ExplicitEndpointValidation.requireHttpUrl(
                "builder.control-plane-url (BUILDER_CONTROL_URL)",
                env.getProperty("builder.control-plane-url"));
        ExplicitEndpointValidation.requireHttpUrl(
                "builder.data-plane-url (BUILDER_DATA_URL)",
                env.getProperty("builder.data-plane-url"));
        ExplicitEndpointValidation.requireJdbcUrl(
                "spring.datasource.url (BUILDER_DB_URL)", env.getProperty("spring.datasource.url"));
    }
}
