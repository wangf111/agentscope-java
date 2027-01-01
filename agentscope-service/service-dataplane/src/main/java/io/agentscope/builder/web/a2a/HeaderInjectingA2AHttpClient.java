package io.agentscope.builder.web.a2a;

import io.a2a.client.http.A2AHttpClient;
import java.util.Map;

/**
 * Decorates an {@link A2AHttpClient} to attach internal service authentication and caller headers
 * on every A2A JSON-RPC request without modifying upstream {@code agentscope-extensions-a2a}.
 */
final class HeaderInjectingA2AHttpClient implements A2AHttpClient {

    private final A2AHttpClient delegate;
    private final Map<String, String> defaultHeaders;

    HeaderInjectingA2AHttpClient(A2AHttpClient delegate, Map<String, String> defaultHeaders) {
        this.delegate = delegate;
        this.defaultHeaders = defaultHeaders == null ? Map.of() : Map.copyOf(defaultHeaders);
    }

    @Override
    public GetBuilder createGet() {
        GetBuilder b = delegate.createGet();
        if (!defaultHeaders.isEmpty()) {
            b.addHeaders(defaultHeaders);
        }
        return b;
    }

    @Override
    public PostBuilder createPost() {
        PostBuilder b = delegate.createPost();
        if (!defaultHeaders.isEmpty()) {
            b.addHeaders(defaultHeaders);
        }
        return b;
    }

    @Override
    public DeleteBuilder createDelete() {
        DeleteBuilder b = delegate.createDelete();
        if (!defaultHeaders.isEmpty()) {
            b.addHeaders(defaultHeaders);
        }
        return b;
    }
}
