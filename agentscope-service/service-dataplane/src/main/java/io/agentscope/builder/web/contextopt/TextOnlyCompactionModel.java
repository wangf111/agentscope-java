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

import io.agentscope.core.message.ContentBlock;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import io.agentscope.core.model.ToolSchema;
import java.util.List;
import reactor.core.publisher.Flux;

/**
 * Adapter around a {@link Model} used for {@code ConversationCompactor} summarization.
 *
 * <p>Reasoning/thinking models (e.g. DeepSeek / Qwen thinking variants) emit {@code ThinkingBlock}
 * alongside {@code TextBlock}, which upstream {@code ConversationCompactor} rejects as non-text
 * content. Filtering out non-text thinking blocks here keeps compaction working cleanly without
 * modifying {@code agentscope-harness}.
 */
public final class TextOnlyCompactionModel implements Model {

    private final Model delegate;

    private TextOnlyCompactionModel(Model delegate) {
        this.delegate = delegate;
    }

    public static Model wrap(Model model) {
        if (model == null || model instanceof TextOnlyCompactionModel) {
            return model;
        }
        return new TextOnlyCompactionModel(model);
    }

    @Override
    public Flux<ChatResponse> stream(
            List<Msg> messages, List<ToolSchema> tools, GenerateOptions options) {
        return delegate.stream(messages, tools, options)
                .map(
                        resp -> {
                            List<ContentBlock> content = resp.getContent();
                            if (content == null || content.isEmpty()) {
                                return resp;
                            }
                            boolean hasNonText =
                                    content.stream().anyMatch(b -> !(b instanceof TextBlock));
                            if (!hasNonText) {
                                return resp;
                            }
                            List<ContentBlock> textOnly =
                                    content.stream().filter(b -> b instanceof TextBlock).toList();
                            return ChatResponse.builder()
                                    .id(resp.getId())
                                    .content(textOnly)
                                    .usage(resp.getUsage())
                                    .metadata(resp.getMetadata())
                                    .finishReason(resp.getFinishReason())
                                    .build();
                        });
    }

    @Override
    public String getModelName() {
        return delegate.getModelName();
    }

    @Override
    public int getContextWindowSize() {
        return delegate.getContextWindowSize();
    }
}
