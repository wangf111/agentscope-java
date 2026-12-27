package io.agentscope.builder.web.contextopt;

import static org.mockito.Mockito.mock;

import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import io.agentscope.builder.web.auth.JwtService;
import io.agentscope.builder.web.config.DataSecurityConfig;
import java.util.List;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.security.config.web.server.ServerHttpSecurity;
import org.springframework.security.web.server.SecurityWebFilterChain;
import org.springframework.security.web.server.WebFilterChainProxy;
import org.springframework.test.web.reactive.server.WebTestClient;
import org.springframework.web.reactive.function.server.RouterFunction;
import org.springframework.web.reactive.function.server.RouterFunctions;
import org.springframework.web.reactive.function.server.ServerResponse;

class DataSecurityConfigCompressAuthTest {

    private static final String VALID_INTERNAL_TOKEN = "test-internal-token-compress-auth-32chars";

    private WebTestClient client;

    @BeforeEach
    void setUp() {
        DataSecurityConfig config = new DataSecurityConfig();
        SecurityWebFilterChain chain =
                config.securityWebFilterChain(
                        ServerHttpSecurity.http(),
                        mock(JwtService.class),
                        mock(ControlPlaneClient.class),
                        VALID_INTERNAL_TOKEN);

        RouterFunction<ServerResponse> routes =
                RouterFunctions.route()
                        .POST(
                                "/agentscope/sessions/{id}/compress",
                                req ->
                                        ServerResponse.ok()
                                                .contentType(MediaType.APPLICATION_JSON)
                                                .bodyValue("{\"status\":\"compacted\"}"))
                        .POST(
                                "/agentscope/sessions/{id}/terminate",
                                req ->
                                        ServerResponse.ok()
                                                .contentType(MediaType.APPLICATION_JSON)
                                                .bodyValue("{\"status\":\"initiated\"}"))
                        .GET(
                                "/agentscope/health",
                                req ->
                                        ServerResponse.ok()
                                                .contentType(MediaType.APPLICATION_JSON)
                                                .bodyValue("{\"status\":\"ok\"}"))
                        .build();

        this.client =
                WebTestClient.bindToRouterFunction(routes)
                        .webFilter(new WebFilterChainProxy(List.of(chain)))
                        .build();
    }

    @Test
    void compressRejectsRequestWithoutInternalToken() {
        client.post()
                .uri("/agentscope/sessions/sess-1/compress")
                .exchange()
                .expectStatus()
                .isEqualTo(HttpStatus.UNAUTHORIZED);
    }

    @Test
    void compressRejectsRequestWithWrongInternalToken() {
        client.post()
                .uri("/agentscope/sessions/sess-1/compress")
                .header(InternalTokenAuthFilter.INTERNAL_TOKEN_HEADER, "wrong-token")
                .exchange()
                .expectStatus()
                .isEqualTo(HttpStatus.UNAUTHORIZED);
    }

    @Test
    void compressAllowsRequestWithValidInternalToken() {
        client.post()
                .uri("/agentscope/sessions/sess-1/compress")
                .header(InternalTokenAuthFilter.INTERNAL_TOKEN_HEADER, VALID_INTERNAL_TOKEN)
                .exchange()
                .expectStatus()
                .isOk()
                .expectBody()
                .jsonPath("$.status")
                .isEqualTo("compacted");
    }

    @Test
    void healthProbeRemainsPublicWithoutToken() {
        client.get()
                .uri("/agentscope/health")
                .exchange()
                .expectStatus()
                .isOk()
                .expectBody()
                .jsonPath("$.status")
                .isEqualTo("ok");
    }
}
