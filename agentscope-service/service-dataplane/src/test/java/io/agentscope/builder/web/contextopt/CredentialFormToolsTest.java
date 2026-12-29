package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import org.junit.jupiter.api.Test;

class CredentialFormToolsTest {

    @Test
    void rejectsSuspectedSecretInPlainArgumentsWithoutEchoingValue() {
        CredentialFormClient client = mock(CredentialFormClient.class);
        CredentialFormTools tools = new CredentialFormTools(client, "sess-1");
        String fakePat = "pm_pat_leak_attempt_123456";
        String res = tools.configurePersonalKbConnector(fakePat, null, null);
        assertTrue(res.contains("\"ok\":false"));
        assertFalse(res.contains(fakePat), "Error message must NEVER echo suspected secret value");
        verify(client, never()).createForm(any());
    }

    @Test
    void externalImSessionFallsBackToWebPrompt() {
        CredentialFormClient client = mock(CredentialFormClient.class);
        when(client.createForm(any()))
                .thenReturn("{\"ok\":false,\"externalImFallback\":true,\"message\":\"请到网页端填写\"}");
        CredentialFormTools tools = new CredentialFormTools(client, "sess-im-1");
        String res =
                tools.requestCredential(
                        "personal_connector", "create", "华大知识库", "", "", "initial_setup");
        assertTrue(res.contains("请到网页端填写"));
        assertTrue(res.contains("unsupported_channel"));
    }

    @Test
    void configurePersonalKbAndStatusReturnOnlyMetadataAndOpaqueRef() {
        CredentialFormClient client = mock(CredentialFormClient.class);
        when(client.createForm(any()))
                .thenReturn(
                        "{\"ok\":true,\"formId\":\"cf_abc123\",\"expiresAt\":\"2026-12-29T18:00:00Z\"}");
        when(client.getStatus("sess-web-1", "cf_abc123"))
                .thenReturn(
                        "{\"status\":\"saved\",\"credentialRef\":\"cref_xyz789\",\"targetId\":\"gc_001\"}");

        CredentialFormTools tools = new CredentialFormTools(client, "sess-web-1");
        String reqRes =
                tools.configurePersonalKbConnector(
                        "华大知识库",
                        "http://127.0.0.1:58999/oauth/token",
                        "http://127.0.0.1:58999/mcp");
        assertTrue(reqRes.contains("\"form_id\":\"cf_abc123\""));
        assertTrue(reqRes.contains("\"status\":\"pending\""));

        String stRes = tools.getCredentialStatus("cf_abc123");
        assertTrue(stRes.contains("\"status\":\"saved\""));
        assertTrue(stRes.contains("\"credential_ref\":\"cref_xyz789\""));
    }
}
