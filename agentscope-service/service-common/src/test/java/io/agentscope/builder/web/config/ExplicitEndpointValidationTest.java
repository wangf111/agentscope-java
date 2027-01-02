package io.agentscope.builder.web.config;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

import org.junit.jupiter.api.Test;

class ExplicitEndpointValidationTest {

    @Test
    void requireHttpUrlRejectsMissingBlankAndInvalidValues() {
        for (String bad :
                new String[] {
                    null,
                    "",
                    "   ",
                    "not-a-url",
                    "127.0.0.1:8081",
                    "ftp://127.0.0.1:8081",
                    "http://",
                    "${BUILDER_CONTROL_URL}"
                }) {
            assertThrows(
                    IllegalStateException.class,
                    () -> ExplicitEndpointValidation.requireHttpUrl("BUILDER_CONTROL_URL", bad));
        }
    }

    @Test
    void requireHttpUrlNormalizesValidExplicitUrls() {
        assertEquals(
                "https://control.example:8443",
                ExplicitEndpointValidation.requireHttpUrl(
                        "BUILDER_CONTROL_URL", " https://control.example:8443/// "));
        assertEquals(
                "http://127.0.0.1:18081",
                ExplicitEndpointValidation.requireHttpUrl(
                        "BUILDER_CONTROL_URL", "http://127.0.0.1:18081/"));
    }

    @Test
    void requireJdbcUrlRejectsMissingAndInvalidValues() {
        for (String bad : new String[] {null, "", "   ", "postgres://db:5432/app", "jdbc:"}) {
            assertThrows(
                    IllegalStateException.class,
                    () -> ExplicitEndpointValidation.requireJdbcUrl("BUILDER_DB_URL", bad));
        }
        assertEquals(
                "jdbc:h2:mem:test",
                ExplicitEndpointValidation.requireJdbcUrl("BUILDER_DB_URL", " jdbc:h2:mem:test "));
    }
}
