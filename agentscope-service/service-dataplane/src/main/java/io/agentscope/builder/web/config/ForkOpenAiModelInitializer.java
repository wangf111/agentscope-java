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

import io.agentscope.core.model.Model;
import io.agentscope.core.model.ModelRegistry;
import io.agentscope.extensions.model.openai.OpenAIChatModel;
import io.agentscope.extensions.model.openai.compat.deepseek.DeepSeekFormatter;
import io.agentscope.extensions.model.openai.compat.kimi.KimiFormatter;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.context.ApplicationContextInitializer;
import org.springframework.context.ConfigurableApplicationContext;
import org.springframework.core.env.Environment;
import org.springframework.core.env.Profiles;

/**
 * Fork extension: register an OpenAI-compatible {@link Model} before the context refreshes.
 *
 * <p>{@code DataPlaneConfig} skips its DashScope bean when a {@link Model} is already present.
 * Named {@link ModelRegistry} entries cover agent snapshots that pin a model id such as {@code
 * deepseek-v4-flash}. Activate with {@code spring.profiles.active} containing {@code fork}.
 */
public class ForkOpenAiModelInitializer
        implements ApplicationContextInitializer<ConfigurableApplicationContext> {

    private static final Logger log = LoggerFactory.getLogger(ForkOpenAiModelInitializer.class);

    @Override
    public void initialize(ConfigurableApplicationContext applicationContext) {
        Environment env = applicationContext.getEnvironment();
        if (!env.acceptsProfiles(Profiles.of("fork"))) {
            return;
        }
        String apiKey = env.getProperty("fork.openai.api-key", "");
        String baseUrl = env.getProperty("fork.openai.base-url", "");
        String modelName = env.getProperty("fork.openai.model-name", "");
        if (apiKey.isBlank() || baseUrl.isBlank() || modelName.isBlank()) {
            return;
        }
        boolean stream = env.getProperty("fork.openai.stream", Boolean.class, true);
        log.info("Building fork OpenAIChatModel: model={}, baseUrl={}", modelName, baseUrl);
        OpenAIChatModel.Builder builder =
                OpenAIChatModel.builder()
                        .apiKey(apiKey)
                        .modelName(modelName)
                        .baseUrl(baseUrl)
                        .stream(stream);
        if (modelName.contains("kimi")) {
            builder.formatter(new KimiFormatter());
        } else if (modelName.contains("deepseek")) {
            builder.formatter(new DeepSeekFormatter());
        }
        Model model = builder.build();
        applicationContext.getBeanFactory().registerSingleton("forkOpenAiModel", model);
        ModelRegistry.register(modelName, model);
        ModelRegistry.register("openai:" + modelName, model);
        if (modelName.contains("deepseek")) {
            ModelRegistry.register("deepseek:" + modelName, model);
        } else if (modelName.contains("kimi")) {
            ModelRegistry.register("kimi:" + modelName, model);
        }
    }
}
