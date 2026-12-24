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
package io.agentscope.builder.web.managed;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.List;
import java.util.Set;
import org.junit.jupiter.api.Test;

class ForkMcpAppSupportTest {

    private final ObjectMapper mapper = new ObjectMapper();

    @Test
    void splitsPrefixedToolNames() {
        ForkMcpAppSupport.PrefixedTool parsed =
                ForkMcpAppSupport.splitToolName(
                        "bgi__data_show_contract_oa_invoice_create", Set.of("bgi"));
        assertEquals("bgi", parsed.serverName());
        assertEquals("data_show_contract_oa_invoice_create", parsed.remoteToolName());
    }

    @Test
    void readsUiResourceUriAndHonorsVisibility() throws Exception {
        var tool =
                mapper.readTree(
                        """
                        {"name":"data_show_contract_oa_invoice_create","_meta":{"ui":{"resourceUri":"ui://data/pm/contract-oa-invoice-create/v26"}}}
                        """);
        assertEquals(
                "ui://data/pm/contract-oa-invoice-create/v26",
                ForkMcpAppSupport.uiResourceUri(tool));

        var hidden =
                mapper.readTree(
                        """
                        {"name":"secret","_meta":{"ui":{"resourceUri":"ui://hidden","visibility":["model"]}}}
                        """);
        assertNull(ForkMcpAppSupport.uiResourceUri(hidden));
    }

    @Test
    void parsesSseAndSpaceSeparatedCspDomains() throws Exception {
        var node =
                ForkMcpAppSupport.parseJsonRpcBody(
                        mapper,
                        "text/event-stream",
                        """
                        event: message
                        data: {"jsonrpc":"2.0","id":1,"result":{"ok":true}}

                        """);
        assertTrue(node.path("result").path("ok").asBoolean());
        assertEquals(
                List.of("https://esm.sh", "http://10.49.52.78"),
                ForkMcpAppSupport.normalizeDomains("https://esm.sh http://10.49.52.78"));
        assertFalse(ForkMcpAppSupport.normalizeDomains("").iterator().hasNext());
    }
}
