package io.agentscope.builder.web.managed;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.web.server.ResponseStatusException;

class ForkMcpAppCatalogTest {
    private final ObjectMapper mapper = new ObjectMapper();
    private ControlPlaneClient control;
    private ForkMcpJsonRpcClient client;
    private ForkMcpAppService service;

    @BeforeEach
    void setUp() {
        control = mock(ControlPlaneClient.class);
        client = mock(ForkMcpJsonRpcClient.class);
        VaultCredentialResolver vault = mock(VaultCredentialResolver.class);
        when(vault.resolveSessionToolsConfig(any(), any())).thenAnswer(inv -> inv.getArgument(0));
        service = new ForkMcpAppService(control, vault, client, mapper);
    }

    private void session(List<Map<String, Object>> servers) {
        ManagedSessionDto dto =
                mapper.convertValue(
                        Map.of("id", "sess_1", "ownerId", "owner"), ManagedSessionDto.class);
        SessionResolveResult result =
                new SessionResolveResult(
                        dto,
                        Map.of("name", "agent", "mcpServers", servers),
                        null,
                        null,
                        null,
                        null,
                        null,
                        List.of(),
                        null,
                        null,
                        null);
        when(control.resolveSession("sess_1", "owner")).thenReturn(result);
        when(control.resolveSession("sess_1", "other")).thenReturn(result);
        when(control.fetchAgentConnectorsRuntime(any(), any(), any(), any()))
                .thenReturn(ControlPlaneClient.AgentConnectorsRuntimeResult.empty());
    }

    private static Map<String, Object> server(String name) {
        return Map.of(
                "name",
                name,
                "type",
                "url",
                "transport",
                "http",
                "url",
                "http://127.0.0.1/" + name,
                "headers",
                Map.of("X-Test-Credential", "not-for-browser"));
    }

    @Test
    void catalogReturnsOnlyDeclaredAppMetadataAndNoServerCredentials() throws Exception {
        session(List.of(server("demo")));
        when(client.listTools(any()))
                .thenReturn(
                        List.of(
                                mapper.readTree(
                                        """
                                        {"name":"show_form","_meta":{"ui":{"resourceUri":"ui://demo/form"},"private":"hidden"}}
                                        """),
                                mapper.readTree(
                                        """
                                        {"name":"legacy","meta":{"ui/resourceUri":"ui://demo/legacy"}}
                                        """),
                                mapper.readTree("{\"name\":\"plain\"}"),
                                mapper.readTree(
                                        """
                                        {"name":"model_only","_meta":{"ui":{"resourceUri":"ui://demo/hidden","visibility":["model"]}}}
                                        """)));

        var json = mapper.valueToTree(service.catalog("owner", "sess_1"));
        assertThat(json.path("partial").asBoolean()).isFalse();
        var tools = json.path("servers").path(0).path("tools");
        assertThat(tools.size()).isEqualTo(4);
        assertThat(tools.path(0).path("_meta").path("ui").path("resourceUri").asText())
                .isEqualTo("ui://demo/form");
        assertThat(tools.path(1).path("_meta").path("ui").path("resourceUri").asText())
                .isEqualTo("ui://demo/legacy");
        assertThat(tools.path(2).has("_meta")).isFalse();
        assertThat(tools.path(3).has("_meta")).isFalse();
        assertThat(json.toString()).doesNotContain("not-for-browser").doesNotContain("hidden\"");
    }

    @Test
    void sessionWithoutMcpServersReturnsEmptyCatalogAndOtherUsersAreDenied() {
        session(List.of());
        when(control.fetchAgentConnectorsRuntime(any(), any(), any(), any()))
                .thenReturn(ControlPlaneClient.AgentConnectorsRuntimeResult.empty());
        assertThat(service.catalog("owner", "sess_1").get("servers")).isEqualTo(List.of());
        assertThatThrownBy(() -> service.catalog("other", "sess_1"))
                .isInstanceOf(ResponseStatusException.class);
        verify(client, never()).listTools(any());
    }

    @Test
    void catalogIncludesRuntimeConnectorsWhenDefinitionHasNoMcpServers() throws Exception {
        ManagedSessionDto dto =
                mapper.convertValue(
                        Map.of("id", "sess_1", "ownerId", "owner", "agentId", "bot-1"),
                        ManagedSessionDto.class);
        SessionResolveResult result =
                new SessionResolveResult(
                        dto,
                        Map.of("name", "agent", "mcpServers", List.of()),
                        null,
                        null,
                        null,
                        null,
                        null,
                        List.of(),
                        null,
                        null,
                        null);
        when(control.resolveSession("sess_1", "owner")).thenReturn(result);
        when(control.fetchAgentConnectorsRuntime(eq("owner"), eq("bot-1"), eq("owner"), any()))
                .thenReturn(
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "owner",
                                "bot-1",
                                "rev",
                                List.of(
                                        mapper.convertValue(
                                                server("bgi-gateway-mcp"),
                                                io.agentscope.builder.web.catalog.spec
                                                        .AgentSpecTypes.McpServerSpec.class))));
        when(client.listTools(any()))
                .thenReturn(
                        List.of(
                                mapper.readTree(
                                        """
                                        {"name":"data_show_contract_oa_invoice_create","_meta":{"ui":{"resourceUri":"ui://data/pm/contract-oa-invoice-create/v26"}}}
                                        """)));

        var json = mapper.valueToTree(service.catalog("owner", "sess_1"));
        assertThat(json.path("servers").path(0).path("serverName").asText())
                .isEqualTo("bgi-gateway-mcp");
        assertThat(
                        json.path("servers")
                                .path(0)
                                .path("tools")
                                .path(0)
                                .path("_meta")
                                .path("ui")
                                .path("resourceUri")
                                .asText())
                .isEqualTo("ui://data/pm/contract-oa-invoice-create/v26");
    }

    @Test
    void unavailableMcpServerReturnsPartialCatalog() {
        session(List.of(server("demo")));
        when(client.listTools(any())).thenThrow(new IllegalStateException("offline"));
        var result = service.catalog("owner", "sess_1");
        assertThat(result.get("partial")).isEqualTo(true);
        assertThat(result.get("servers"))
                .isEqualTo(List.of(Map.of("serverName", "demo", "tools", List.of())));
        verify(control).resolveSession(eq("sess_1"), eq("owner"));
    }
}
