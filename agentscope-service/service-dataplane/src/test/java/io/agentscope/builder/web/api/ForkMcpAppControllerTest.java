/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package io.agentscope.builder.web.api;

import static org.assertj.core.api.Assertions.assertThat;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.web.managed.ForkMcpAppService;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import org.springframework.security.authentication.UsernamePasswordAuthenticationToken;
import tools.jackson.databind.json.JsonMapper;

class ForkMcpAppControllerTest {

    private static final String RPC_BODY =
            """
            {"serverName":"bgi","method":"tools/call","params":{"name":"data_query_project","arguments":{"keyword":"华大"}}}
            """;

    @Test
    void jackson3CanBindRpcRequestParams() {
        ForkMcpAppController.RpcRequest request =
                JsonMapper.builder()
                        .build()
                        .readValue(RPC_BODY, ForkMcpAppController.RpcRequest.class);

        assertThat(request.serverName()).isEqualTo("bgi");
        assertThat(request.method()).isEqualTo("tools/call");
        assertThat(request.params()).isNotNull();
    }

    @Test
    void rpcConvertsBoot4JsonParamsAndReturnsJackson3WritableResult() throws Exception {
        ForkMcpAppService service = mock(ForkMcpAppService.class);
        ObjectMapper jackson2 = new ObjectMapper();
        JsonNode mcpResult =
                jackson2.readTree(
                        """
                        {"content":[{"type":"text","text":"ok"}],"isError":false}
                        """);
        when(service.rpc(eq("admin"), eq("sess_1"), eq("bgi"), eq("tools/call"), any()))
                .thenReturn(mcpResult);

        ForkMcpAppController controller = new ForkMcpAppController(service, jackson2);
        ForkMcpAppController.RpcRequest request =
                JsonMapper.builder()
                        .build()
                        .readValue(RPC_BODY, ForkMcpAppController.RpcRequest.class);
        var auth = new UsernamePasswordAuthenticationToken("admin", null);

        Object response = controller.rpc("sess_1", request, auth).block();

        ArgumentCaptor<JsonNode> params = ArgumentCaptor.forClass(JsonNode.class);
        verify(service)
                .rpc(eq("admin"), eq("sess_1"), eq("bgi"), eq("tools/call"), params.capture());
        assertThat(params.getValue().path("name").asText()).isEqualTo("data_query_project");
        assertThat(params.getValue().path("arguments").path("keyword").asText()).isEqualTo("华大");

        String encoded = JsonMapper.builder().build().writeValueAsString(response);
        assertThat(encoded).contains("\"isError\":false");
        assertThat(encoded).contains("ok");
        assertThat(encoded).doesNotContain("nodeType");
    }
}
