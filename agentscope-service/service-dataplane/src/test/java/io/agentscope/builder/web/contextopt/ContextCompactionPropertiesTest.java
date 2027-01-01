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
package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import io.agentscope.core.model.Model;
import io.agentscope.harness.agent.memory.compaction.CompactionConfig;
import org.junit.jupiter.api.Test;

class ContextCompactionPropertiesTest {

    @Test
    void textOnlyCompactionModelForwardsContextWindowSize() {
        Model delegate = mock(Model.class);
        when(delegate.getModelName()).thenReturn("model-with-window");
        when(delegate.getContextWindowSize()).thenReturn(128000);

        Model wrapped = TextOnlyCompactionModel.wrap(delegate);
        assertEquals(128000, wrapped.getContextWindowSize());
        assertEquals("model-with-window", wrapped.getModelName());
    }

    @Test
    void resolvesWindowInThreeTierPriorityAndComputesRatioTrigger() {
        ContextCompactionProperties props =
                new ContextCompactionProperties(
                        40,
                        0,
                        0.8,
                        64000,
                        "kimi-k2.5=200000,deepseek-v4=128000",
                        12,
                        -1,
                        true,
                        20,
                        10,
                        1500,
                        true,
                        12000,
                        4000,
                        1200,
                        12000,
                        1200,
                        1400);

        // Tier 1: model API returns positive window -> wins over config
        Model apiModel = mock(Model.class);
        when(apiModel.getModelName()).thenReturn("kimi-k2.5");
        when(apiModel.getContextWindowSize()).thenReturn(32000);
        CompactionConfig cfg1 = props.toCompactionConfig(apiModel);
        assertEquals(25600, cfg1.getTriggerTokens());
        assertEquals(40, cfg1.getTriggerMessages());
        assertEquals(ContextCompactionProperties.FACT_ONLY_SUMMARY_PROMPT, cfg1.getSummaryPrompt());

        // Tier 2: model API returns 0 -> config file map (exact & prefix)
        Model cfgModel = mock(Model.class);
        when(cfgModel.getModelName()).thenReturn("deepseek-v4-flash");
        when(cfgModel.getContextWindowSize()).thenReturn(0);
        CompactionConfig cfg2 = props.toCompactionConfig(cfgModel);
        assertEquals(102400, cfg2.getTriggerTokens());

        // Tier 3: unknown model with 0 -> default 64000 -> 51200
        Model unknownModel = mock(Model.class);
        when(unknownModel.getModelName()).thenReturn("custom-unknown-model");
        when(unknownModel.getContextWindowSize()).thenReturn(0);
        CompactionConfig cfg3 = props.toCompactionConfig(unknownModel);
        assertEquals(51200, cfg3.getTriggerTokens());
        assertTrue(cfg3.getSummaryPrompt().contains("Historical actions are NOT rules"));
        assertTrue(cfg3.getSummaryPrompt().contains("{messages}"));
        assertTrue(cfg3.getSummaryPrompt().contains("<summary>"));
    }
}
