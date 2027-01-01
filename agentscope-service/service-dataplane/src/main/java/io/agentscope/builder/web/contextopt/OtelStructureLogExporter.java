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

import com.fasterxml.jackson.databind.ObjectMapper;
import io.opentelemetry.api.common.AttributeKey;
import io.opentelemetry.sdk.OpenTelemetrySdk;
import io.opentelemetry.sdk.common.CompletableResultCode;
import io.opentelemetry.sdk.trace.SdkTracerProvider;
import io.opentelemetry.sdk.trace.data.SpanData;
import io.opentelemetry.sdk.trace.export.SimpleSpanProcessor;
import io.opentelemetry.sdk.trace.export.SpanExporter;
import jakarta.annotation.PostConstruct;
import jakarta.annotation.PreDestroy;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardOpenOption;
import java.time.Instant;
import java.util.Collection;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

/**
 * Local JSONL file {@link SpanExporter} for upstream {@code OtelTracingMiddleware} chat spans.
 *
 * <p>Exports ONLY structural metadata and GenAI token/cache usage attributes (allowlisted key
 * prefixes) to a local log file. Never writes raw message/prompt text or credentials, and requires
 * no external collector or database table.
 */
@Component
public class OtelStructureLogExporter implements SpanExporter {

    private static final Logger log = LoggerFactory.getLogger(OtelStructureLogExporter.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final AttributeKey<String> OP_NAME =
            AttributeKey.stringKey("gen_ai.operation.name");
    private static final AtomicBoolean GLOBAL_REGISTERED = new AtomicBoolean(false);

    private final boolean enabled;
    private final Path logFile;
    private final Object writeLock = new Object();
    private volatile SdkTracerProvider tracerProvider;

    public OtelStructureLogExporter(
            @Value("${builder.otel.structure-log-enabled:true}") boolean enabled,
            @Value("${builder.otel.structure-log-path:./logs/model-request-otel.jsonl}")
                    String logPath) {
        this.enabled = enabled;
        this.logFile = Path.of(logPath);
    }

    @PostConstruct
    public void registerGlobalIfNeeded() {
        if (!enabled) {
            return;
        }
        if (GLOBAL_REGISTERED.compareAndSet(false, true)) {
            try {
                SdkTracerProvider provider =
                        SdkTracerProvider.builder()
                                .addSpanProcessor(SimpleSpanProcessor.create(this))
                                .build();
                OpenTelemetrySdk.builder().setTracerProvider(provider).buildAndRegisterGlobal();
                this.tracerProvider = provider;
                log.info(
                        "Registered local OTel structure log exporter at {}",
                        logFile.toAbsolutePath());
            } catch (IllegalStateException alreadySet) {
                log.debug(
                        "GlobalOpenTelemetry already initialized; skipping duplicate registration:"
                                + " {}",
                        alreadySet.getMessage());
            } catch (Exception ex) {
                log.warn(
                        "Failed to register local OTel structure log exporter: {}",
                        ex.getMessage());
            }
        }
    }

    @PreDestroy
    public void closeProvider() {
        SdkTracerProvider p = this.tracerProvider;
        if (p != null) {
            p.close();
        }
    }

    public Path getLogFile() {
        return logFile;
    }

    @Override
    public CompletableResultCode export(Collection<SpanData> spans) {
        if (!enabled || spans == null || spans.isEmpty()) {
            return CompletableResultCode.ofSuccess();
        }
        StringBuilder batch = new StringBuilder();
        for (SpanData span : spans) {
            if (span == null || !"chat".equals(span.getAttributes().get(OP_NAME))) {
                continue;
            }
            Map<String, Object> record = new LinkedHashMap<>();
            record.put("ts", Instant.now().toString());
            record.put("traceId", span.getTraceId());
            record.put("spanId", span.getSpanId());
            record.put("name", span.getName());
            record.put("status", span.getStatus().getStatusCode().name());
            record.put(
                    "durationMs",
                    Math.max(
                            0L,
                            (span.getEndEpochNanos() - span.getStartEpochNanos()) / 1_000_000L));
            Map<String, Object> attrs = new LinkedHashMap<>();
            span.getAttributes()
                    .forEach(
                            (k, v) -> {
                                String key = k.getKey();
                                if (isAllowedAttribute(key)) {
                                    attrs.put(key, v);
                                }
                            });
            record.put("attributes", attrs);
            try {
                batch.append(MAPPER.writeValueAsString(record)).append('\n');
            } catch (Exception ex) {
                log.debug("Failed to serialize OTel chat span: {}", ex.getMessage());
            }
        }
        if (batch.isEmpty()) {
            return CompletableResultCode.ofSuccess();
        }
        synchronized (writeLock) {
            try {
                Path parent = logFile.toAbsolutePath().getParent();
                if (parent != null) {
                    Files.createDirectories(parent);
                }
                Files.writeString(
                        logFile,
                        batch.toString(),
                        StandardCharsets.UTF_8,
                        StandardOpenOption.CREATE,
                        StandardOpenOption.APPEND);
            } catch (IOException ex) {
                log.warn("Failed to write OTel structure log {}: {}", logFile, ex.getMessage());
                return CompletableResultCode.ofFailure();
            }
        }
        return CompletableResultCode.ofSuccess();
    }

    static boolean isAllowedAttribute(String key) {
        return key != null
                && (key.startsWith("gen_ai.operation.")
                        || key.startsWith("gen_ai.request.")
                        || key.startsWith("gen_ai.usage.")
                        || key.startsWith("agentscope.usage.")
                        || key.startsWith("agentscope.structure."));
    }

    @Override
    public CompletableResultCode flush() {
        return CompletableResultCode.ofSuccess();
    }

    @Override
    public CompletableResultCode shutdown() {
        return CompletableResultCode.ofSuccess();
    }
}
