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
package io.agentscope.builder.web.config;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.core.model.Model;
import io.agentscope.core.model.ModelRegistry;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.springframework.context.support.GenericApplicationContext;
import org.springframework.core.env.MapPropertySource;

class ForkOpenAiModelInitializerTest {

    @AfterEach
    void resetRegistry() {
        ModelRegistry.reset();
    }

    @Test
    void skipsWhenForkProfileIsInactive() {
        GenericApplicationContext context = new GenericApplicationContext();
        context.refresh();
        new ForkOpenAiModelInitializer().initialize(context);
        assertFalse(context.getBeanFactory().containsSingleton("forkOpenAiModel"));
        context.close();
    }

    @Test
    void registersNamedModelWhenForkProfileIsActive() {
        GenericApplicationContext context = new GenericApplicationContext();
        context.getEnvironment().setActiveProfiles("fork");
        context.getEnvironment()
                .getPropertySources()
                .addFirst(
                        new MapPropertySource(
                                "fork-test",
                                java.util.Map.of(
                                        "fork.openai.api-key",
                                        "test-key",
                                        "fork.openai.base-url",
                                        "https://example.invalid/v1",
                                        "fork.openai.model-name",
                                        "deepseek-v4-flash")));
        context.refresh();

        new ForkOpenAiModelInitializer().initialize(context);

        assertTrue(context.getBeanFactory().containsSingleton("forkOpenAiModel"));
        Model registered = (Model) context.getBean("forkOpenAiModel");
        assertSame(registered, ModelRegistry.resolve("deepseek-v4-flash"));
        assertSame(registered, ModelRegistry.resolve("openai:deepseek-v4-flash"));
        assertSame(registered, ModelRegistry.resolve("deepseek:deepseek-v4-flash"));
        context.close();
    }
}
