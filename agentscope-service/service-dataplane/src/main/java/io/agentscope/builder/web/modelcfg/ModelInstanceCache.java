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
package io.agentscope.builder.web.modelcfg;

import io.agentscope.core.model.Model;
import io.agentscope.extensions.model.dashscope.DashScopeChatModel;
import io.agentscope.extensions.model.openai.OpenAIChatModel;
import java.time.Duration;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Locale;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Bounded short-TTL cache of standalone {@link Model} instances keyed by
 * {@link ResolvedModelConfig#fingerprint()}.
 *
 * <p>Instances created here are NEVER registered into any global {@code ModelRegistry}, and logs
 * only emit {@code modelId} and the short 8-char fingerprint (never {@code apiKey}).
 */
public class ModelInstanceCache {

    private static final Logger log = LoggerFactory.getLogger(ModelInstanceCache.class);
    private static final int DEFAULT_MAX_ENTRIES = 128;
    private static final long DEFAULT_TTL_MILLIS = Duration.ofMinutes(10).toMillis();

    private static final ModelInstanceCache SHARED =
            new ModelInstanceCache(DEFAULT_MAX_ENTRIES, DEFAULT_TTL_MILLIS);

    private record Entry(Model model, long expiresAtMillis) {}

    private final int maxEntries;
    private final long ttlMillis;
    private final LinkedHashMap<String, Entry> cache;

    public ModelInstanceCache(int maxEntries, long ttlMillis) {
        this.maxEntries = Math.max(1, maxEntries);
        this.ttlMillis = Math.max(1000L, ttlMillis);
        this.cache = new LinkedHashMap<>(16, 0.75f, true);
    }

    public static ModelInstanceCache shared() {
        return SHARED;
    }

    public synchronized Model getOrCreate(ResolvedModelConfig cfg) {
        long now = System.currentTimeMillis();
        String fp = cfg.fingerprint();
        Entry existing = cache.get(fp);
        if (existing != null && existing.expiresAtMillis() > now) {
            return existing.model();
        }
        if (existing != null) {
            cache.remove(fp);
        }

        evictExpired(now);
        while (cache.size() >= maxEntries) {
            Iterator<String> it = cache.keySet().iterator();
            if (it.hasNext()) {
                it.next();
                it.remove();
            } else {
                break;
            }
        }

        Model built = buildModel(cfg);
        cache.put(fp, new Entry(built, now + ttlMillis));
        log.debug(
                "Built isolated model instance protocol={} modelId={} fp={}",
                cfg.protocol(),
                cfg.modelId(),
                cfg.shortFingerprint());
        return built;
    }

    public synchronized int size() {
        return cache.size();
    }

    public synchronized void clear() {
        cache.clear();
    }

    private void evictExpired(long now) {
        cache.entrySet().removeIf(e -> e.getValue().expiresAtMillis() <= now);
    }

    protected Model buildModel(ResolvedModelConfig cfg) {
        String protocol =
                cfg.protocol() == null ? "" : cfg.protocol().trim().toLowerCase(Locale.ROOT);
        String apiKey = cfg.apiKey() == null ? "" : cfg.apiKey();
        String modelId = cfg.modelId() == null ? "" : cfg.modelId().trim();
        String baseUrl = cfg.baseUrl() == null ? "" : cfg.baseUrl().trim();

        if ("openai".equals(protocol)) {
            OpenAIChatModel.Builder builder =
                    OpenAIChatModel.builder().apiKey(apiKey).modelName(modelId).stream(true);
            if (!baseUrl.isEmpty()) {
                builder.baseUrl(baseUrl);
            }
            return builder.build();
        }
        if ("dashscope".equals(protocol)) {
            DashScopeChatModel.Builder builder =
                    DashScopeChatModel.builder().apiKey(apiKey).modelName(modelId).stream(true);
            if (!baseUrl.isEmpty()) {
                builder.baseUrl(baseUrl);
            }
            if (cfg.enableThinking() != null) {
                builder.enableThinking(cfg.enableThinking());
            }
            return builder.build();
        }
        throw new IllegalArgumentException("Unsupported model protocol: " + protocol);
    }
}
