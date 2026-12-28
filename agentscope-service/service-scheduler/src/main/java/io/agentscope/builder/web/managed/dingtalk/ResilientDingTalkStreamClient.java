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
package io.agentscope.builder.web.managed.dingtalk;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import io.agentscope.extensions.channel.dingtalk.DingTalkChannelProperties;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.net.http.WebSocket;
import java.nio.ByteBuffer;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CompletionStage;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.Consumer;
import java.util.regex.Pattern;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Resilient DingTalk Stream client living entirely in the scheduler adapter layer (the upstream
 * {@code DingTalkStreamClient} in {@code agentscope-extensions} is not modified).
 *
 * <p>Compared with the upstream client it adds:
 *
 * <ul>
 *   <li>active WebSocket ping/pong liveness probes that detect half-open ("zombie") connections;
 *   <li>a host suspend / clock jump watchdog that immediately probes the connection after the host
 *       resumes;
 *   <li>handling of DingTalk {@code SYSTEM} {@code ping} (echo reply) and {@code disconnect}
 *       (graceful fast reconnect) frames;
 *   <li>single-flight reconnects and complete resource release on {@link #stop()};
 *   <li>a {@link ChannelRuntimeHealth.HealthSnapshot} for status reporting;
 *   <li>credential-safe logging (no appSecret, ticket, full ws URI or access token).
 * </ul>
 */
public final class ResilientDingTalkStreamClient implements AutoCloseable {

    private static final Logger log = LoggerFactory.getLogger(ResilientDingTalkStreamClient.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private static final Pattern SECRET_QUERY =
            Pattern.compile(
                    "(?i)(ticket|access_token|accesstoken|appsecret|clientsecret|secret)=([^&\\s\"']*)");
    private static final Pattern SECRET_JSON =
            Pattern.compile(
                    "(?i)\"?(ticket|accessToken|access_token|appSecret|clientSecret)\"?\\s*[:=]\\s*\"?([^\",}\\s]*)\"?");

    /** Injectable time source so tests can simulate host suspend / clock jumps. */
    public interface TimeSource {
        long wallClockMs();

        long monoNanos();

        TimeSource SYSTEM =
                new TimeSource() {
                    @Override
                    public long wallClockMs() {
                        return System.currentTimeMillis();
                    }

                    @Override
                    public long monoNanos() {
                        return System.nanoTime();
                    }
                };
    }

    private final DingTalkChannelProperties properties;
    private final Consumer<JsonNode> messageConsumer;
    private final DingTalkStreamKeepaliveOptions options;
    private final TimeSource time;
    private final String channelLabel;

    private final HttpClient httpClient =
            HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(15)).build();

    private final AtomicBoolean running = new AtomicBoolean(false);
    private final AtomicLong generation = new AtomicLong();
    private final Object lock = new Object();

    private ScheduledExecutorService scheduler;
    private WebSocket currentSocket;
    private Listener currentListener;
    private boolean connecting;
    private ScheduledFuture<?> reconnectTask;
    private ScheduledFuture<?> watchdogTask;

    private long backoffMs;
    private long pendingPingSentMonoNs;
    private boolean pendingProbe;
    private long lastPingSentMonoNs;
    private long lastTickWallMs;
    private long lastTickMonoNs;

    // health
    private boolean connected;
    private boolean startedOnce;
    private long disconnectedSinceEpochMs;
    private long lastPongEpochMs;
    private long lastInboundEpochMs;
    private long reconnectCount;
    private String lastError;

    public ResilientDingTalkStreamClient(
            DingTalkChannelProperties properties, Consumer<JsonNode> messageConsumer) {
        this(
                properties,
                messageConsumer,
                DingTalkStreamKeepaliveOptions.defaults(),
                null,
                "dingtalk");
    }

    public ResilientDingTalkStreamClient(
            DingTalkChannelProperties properties,
            Consumer<JsonNode> messageConsumer,
            DingTalkStreamKeepaliveOptions options,
            TimeSource time,
            String channelLabel) {
        this.properties = properties;
        this.messageConsumer = messageConsumer;
        this.options = options != null ? options : DingTalkStreamKeepaliveOptions.defaults();
        this.time = time != null ? time : TimeSource.SYSTEM;
        this.channelLabel = channelLabel != null ? channelLabel : "dingtalk";
        this.backoffMs = this.options.initialBackoffMs();
    }

    /** Starts the stream connection and the liveness watchdog. Safe to call once. */
    public void start() {
        if (!running.compareAndSet(false, true)) {
            return;
        }
        synchronized (lock) {
            startedOnce = true;
            connected = false;
            disconnectedSinceEpochMs = time.wallClockMs();
            backoffMs = options.initialBackoffMs();
            scheduler =
                    Executors.newSingleThreadScheduledExecutor(
                            r -> {
                                Thread t = new Thread(r, "dingtalk-stream-keepalive");
                                t.setDaemon(true);
                                return t;
                            });
            lastTickWallMs = time.wallClockMs();
            lastTickMonoNs = time.monoNanos();
            long tick = tickIntervalMs();
            watchdogTask =
                    scheduler.scheduleWithFixedDelay(
                            this::safeTick, tick, tick, TimeUnit.MILLISECONDS);
            scheduler.submit(() -> connect(generation.get()));
        }
    }

    private long tickIntervalMs() {
        long t = Math.min(1_000L, options.pingIntervalMs() / 2L);
        t = Math.min(t, Math.max(250L, options.clockJumpProbeTimeoutMs() / 2L));
        return Math.max(100L, t);
    }

    /** Stops the client, cancels all scheduled work and releases the socket. Idempotent. */
    public void stop() {
        ScheduledExecutorService exec;
        WebSocket sock;
        synchronized (lock) {
            running.set(false);
            generation.incrementAndGet();
            if (reconnectTask != null) {
                reconnectTask.cancel(false);
                reconnectTask = null;
            }
            if (watchdogTask != null) {
                watchdogTask.cancel(false);
                watchdogTask = null;
            }
            sock = currentSocket;
            currentSocket = null;
            currentListener = null;
            connecting = false;
            pendingPingSentMonoNs = 0L;
            connected = false;
            exec = scheduler;
            scheduler = null;
        }
        closeSocket(sock, true);
        if (exec != null) {
            exec.shutdownNow();
            try {
                exec.awaitTermination(2, TimeUnit.SECONDS);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
        }
    }

    @Override
    public void close() {
        stop();
    }

    public boolean isRunning() {
        return running.get();
    }

    /** Returns the current health snapshot. */
    public ChannelRuntimeHealth.HealthSnapshot healthSnapshot() {
        synchronized (lock) {
            return new ChannelRuntimeHealth.HealthSnapshot(
                    connected,
                    connected ? 0L : disconnectedSinceEpochMs,
                    lastPongEpochMs,
                    lastInboundEpochMs,
                    reconnectCount,
                    connected ? null : lastError);
        }
    }

    // -----------------------------------------------------------------
    //  Connect / reconnect
    // -----------------------------------------------------------------

    private void connect(long gen) {
        synchronized (lock) {
            reconnectTask = null;
            if (!running.get() || gen != generation.get() || connecting || currentSocket != null) {
                return;
            }
            connecting = true;
        }
        Endpoint endpoint;
        try {
            endpoint = openConnection();
        } catch (Exception e) {
            connectFailed(gen, "register failed: " + describe(e));
            return;
        }
        if (!running.get() || gen != generation.get()) {
            synchronized (lock) {
                connecting = false;
            }
            return;
        }
        URI wsUri;
        try {
            wsUri =
                    URI.create(
                            endpoint.url
                                    + (endpoint.url.contains("?") ? "&" : "?")
                                    + "ticket="
                                    + endpoint.ticket);
        } catch (Exception e) {
            connectFailed(gen, "invalid endpoint: " + e.getClass().getSimpleName());
            return;
        }
        Listener listener = new Listener(gen);
        try {
            httpClient
                    .newWebSocketBuilder()
                    .connectTimeout(Duration.ofSeconds(15))
                    .buildAsync(wsUri, listener)
                    .whenComplete((ws, err) -> onConnectComplete(gen, listener, wsUri, ws, err));
        } catch (Exception e) {
            connectFailed(gen, "websocket build failed: " + describe(e));
        }
    }

    private void onConnectComplete(
            long gen, Listener listener, URI wsUri, WebSocket ws, Throwable err) {
        boolean stale;
        synchronized (lock) {
            connecting = false;
            stale = !running.get() || gen != generation.get();
            if (!stale && err == null && ws != null) {
                currentSocket = ws;
                currentListener = listener;
                connected = true;
                disconnectedSinceEpochMs = 0L;
                lastError = null;
                backoffMs = options.initialBackoffMs();
                pendingPingSentMonoNs = 0L;
                pendingProbe = false;
                lastPingSentMonoNs = time.monoNanos();
            }
        }
        if (stale) {
            // stop() or a newer generation happened while the handshake was in flight
            if (ws != null) {
                ws.abort();
            }
            return;
        }
        if (err != null || ws == null) {
            connectFailed(gen, "websocket connect failed: " + describe(err));
            return;
        }
        log.info("DingTalk Stream [{}] connected: host={}", channelLabel, wsUri.getHost());
    }

    private void connectFailed(long gen, String reason) {
        synchronized (lock) {
            connecting = false;
            if (!running.get() || gen != generation.get()) {
                return;
            }
            markDisconnectedLocked(reason);
        }
        log.warn("DingTalk Stream [{}] {} (reconnect in {}ms)", channelLabel, reason, backoffMs);
        scheduleReconnect(false, false);
    }

    private void scheduleReconnect(boolean immediate, boolean resetBackoff) {
        synchronized (lock) {
            if (!running.get() || scheduler == null || scheduler.isShutdown()) {
                return;
            }
            if (connecting || currentSocket != null) {
                return;
            }
            if (reconnectTask != null && !reconnectTask.isDone()) {
                if (!immediate) {
                    return;
                }
                reconnectTask.cancel(false);
                reconnectTask = null;
            }
            if (resetBackoff) {
                backoffMs = options.initialBackoffMs();
            }
            long delay = immediate ? 0L : backoffMs;
            if (!immediate) {
                backoffMs = Math.min(backoffMs * 2L, options.maxBackoffMs());
            }
            reconnectCount++;
            long gen = generation.get();
            try {
                reconnectTask =
                        scheduler.schedule(() -> connect(gen), delay, TimeUnit.MILLISECONDS);
            } catch (RuntimeException e) {
                reconnectTask = null;
            }
        }
    }

    private void markDisconnectedLocked(String reason) {
        if (connected || disconnectedSinceEpochMs == 0L) {
            if (!connected && disconnectedSinceEpochMs == 0L && !startedOnce) {
                disconnectedSinceEpochMs = time.wallClockMs();
            } else if (connected) {
                disconnectedSinceEpochMs = time.wallClockMs();
            }
        }
        connected = false;
        if (reason != null) {
            lastError = sanitize(reason);
        }
    }

    /** Drops the given socket if it is the current one and schedules a reconnect. */
    private void dropSocket(
            WebSocket ws,
            String reason,
            boolean graceful,
            boolean immediate,
            boolean resetBackoff) {
        synchronized (lock) {
            if (ws != null && currentSocket != ws) {
                return; // stale socket
            }
            currentSocket = null;
            currentListener = null;
            pendingPingSentMonoNs = 0L;
            pendingProbe = false;
            markDisconnectedLocked(reason);
        }
        closeSocket(ws, !graceful);
        scheduleReconnect(immediate, resetBackoff);
    }

    private static void closeSocket(WebSocket sock, boolean abort) {
        if (sock == null) {
            return;
        }
        if (!abort) {
            try {
                sock.sendClose(WebSocket.NORMAL_CLOSURE, "reconnect");
            } catch (Exception ignored) {
                // best effort
            }
        }
        try {
            sock.abort();
        } catch (Exception ignored) {
            // best effort
        }
    }

    private Endpoint openConnection() throws Exception {
        ObjectNode body = MAPPER.createObjectNode();
        body.put("clientId", properties.appKey());
        body.put("clientSecret", properties.appSecret());
        body.put("ua", "agentscope-builder/1.0");
        body.set(
                "subscriptions",
                MAPPER.valueToTree(
                        List.of(Map.of("type", "CALLBACK", "topic", "/v1.0/im/bot/messages/get"))));

        HttpRequest req =
                HttpRequest.newBuilder(URI.create(properties.streamRegisterUrl()))
                        .timeout(Duration.ofSeconds(15))
                        .header("Content-Type", "application/json")
                        .POST(HttpRequest.BodyPublishers.ofString(MAPPER.writeValueAsString(body)))
                        .build();
        HttpResponse<String> resp;
        try {
            resp = httpClient.send(req, HttpResponse.BodyHandlers.ofString());
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new IllegalStateException("interrupted");
        } catch (Exception e) {
            // never propagate messages that could embed request details
            throw new IllegalStateException(
                    "gateway open I/O error " + e.getClass().getSimpleName());
        }
        if (resp.statusCode() / 100 != 2) {
            throw new IllegalStateException("gateway open returned HTTP " + resp.statusCode());
        }
        JsonNode node;
        try {
            node = MAPPER.readTree(resp.body());
        } catch (Exception e) {
            throw new IllegalStateException("gateway open returned malformed JSON");
        }
        String url = node.path("endpoint").asText(null);
        String ticket = node.path("ticket").asText(null);
        if (url == null || url.isBlank() || ticket == null || ticket.isBlank()) {
            throw new IllegalStateException("gateway open response missing endpoint/ticket");
        }
        return new Endpoint(url, ticket);
    }

    // -----------------------------------------------------------------
    //  Liveness watchdog
    // -----------------------------------------------------------------

    private void safeTick() {
        try {
            tick();
        } catch (Throwable t) {
            log.warn(
                    "DingTalk Stream [{}] watchdog error: {}",
                    channelLabel,
                    t.getClass().getSimpleName());
        }
    }

    void tick() {
        long nowWall = time.wallClockMs();
        long nowMono = time.monoNanos();
        WebSocket probeTarget = null;
        WebSocket deadSocket = null;
        String deadReason = null;
        WebSocket pingTarget = null;
        synchronized (lock) {
            if (!running.get()) {
                return;
            }
            long wallDelta = nowWall - lastTickWallMs;
            long monoDeltaMs = TimeUnit.NANOSECONDS.toMillis(nowMono - lastTickMonoNs);
            lastTickWallMs = nowWall;
            lastTickMonoNs = nowMono;
            boolean jump =
                    Math.abs(wallDelta - monoDeltaMs) >= options.clockJumpThresholdMs()
                            || monoDeltaMs >= tickIntervalMs() + options.clockJumpThresholdMs();
            WebSocket sock = currentSocket;
            if (sock == null) {
                return;
            }
            if (pendingPingSentMonoNs != 0L) {
                long waitedMs = TimeUnit.NANOSECONDS.toMillis(nowMono - pendingPingSentMonoNs);
                long limit =
                        pendingProbe ? options.clockJumpProbeTimeoutMs() : options.pongTimeoutMs();
                if (jump && !pendingProbe) {
                    // a clock jump while a normal ping is outstanding: shorten to probe timeout
                    pendingProbe = true;
                    limit = options.clockJumpProbeTimeoutMs();
                }
                if (waitedMs >= limit) {
                    deadSocket = sock;
                    deadReason =
                            (pendingProbe ? "clock-jump probe" : "pong")
                                    + " timeout after "
                                    + waitedMs
                                    + "ms";
                }
            } else if (jump) {
                log.info(
                        "DingTalk Stream [{}] clock jump / suspend detected (wallDelta={}ms,"
                                + " monoDelta={}ms); probing connection",
                        channelLabel,
                        wallDelta,
                        monoDeltaMs);
                probeTarget = sock;
                pendingPingSentMonoNs = nowMono;
                pendingProbe = true;
                lastPingSentMonoNs = nowMono;
            } else if (TimeUnit.NANOSECONDS.toMillis(nowMono - lastPingSentMonoNs)
                    >= options.pingIntervalMs()) {
                pingTarget = sock;
                pendingPingSentMonoNs = nowMono;
                pendingProbe = false;
                lastPingSentMonoNs = nowMono;
            }
        }
        if (deadSocket != null) {
            log.warn(
                    "DingTalk Stream [{}] half-open connection detected: {}; aborting and"
                            + " reconnecting",
                    channelLabel,
                    deadReason);
            dropSocket(deadSocket, "liveness " + deadReason, false, false, false);
            return;
        }
        WebSocket target = probeTarget != null ? probeTarget : pingTarget;
        if (target != null) {
            sendPing(target);
        }
    }

    private void sendPing(WebSocket ws) {
        try {
            CompletableFuture<WebSocket> f = ws.sendPing(ByteBuffer.wrap(new byte[] {'k', 'a'}));
            if (f != null) {
                f.whenComplete(
                        (ok, err) -> {
                            if (err != null && running.get()) {
                                dropSocket(
                                        ws,
                                        "ping send failed: " + err.getClass().getSimpleName(),
                                        false,
                                        false,
                                        false);
                            }
                        });
            }
        } catch (Exception e) {
            dropSocket(
                    ws, "ping send failed: " + e.getClass().getSimpleName(), false, false, false);
        }
    }

    // -----------------------------------------------------------------
    //  Frames
    // -----------------------------------------------------------------

    private void handleFrame(WebSocket ws, String frameText) {
        synchronized (lock) {
            if (currentSocket != ws) {
                return;
            }
        }
        JsonNode envelope;
        try {
            envelope = MAPPER.readTree(frameText);
        } catch (Exception e) {
            log.warn("DingTalk Stream [{}] malformed frame", channelLabel);
            return;
        }
        String type = envelope.path("type").asText("");
        String topic = envelope.path("headers").path("topic").asText("");
        if ("SYSTEM".equalsIgnoreCase(type)) {
            synchronized (lock) {
                lastInboundEpochMs = time.wallClockMs();
            }
            if ("ping".equalsIgnoreCase(topic)) {
                replySystemPing(ws, envelope);
            } else if ("disconnect".equalsIgnoreCase(topic)) {
                log.info(
                        "DingTalk Stream [{}] received SYSTEM disconnect; reconnecting",
                        channelLabel);
                dropSocket(ws, "server requested disconnect", true, true, true);
            }
            return;
        }
        if (!"CALLBACK".equalsIgnoreCase(type)) {
            return;
        }
        synchronized (lock) {
            lastInboundEpochMs = time.wallClockMs();
        }
        ackFrame(ws, envelope);
        String dataStr = envelope.path("data").asText(null);
        if (dataStr == null) {
            return;
        }
        try {
            JsonNode payload = MAPPER.readTree(dataStr);
            messageConsumer.accept(payload);
        } catch (Exception e) {
            log.warn(
                    "DingTalk Stream [{}] failed to parse payload: {}",
                    channelLabel,
                    e.getClass().getSimpleName());
        }
    }

    private void replySystemPing(WebSocket ws, JsonNode envelope) {
        try {
            ObjectNode reply = MAPPER.createObjectNode();
            reply.put("code", 200);
            ObjectNode headers = reply.putObject("headers");
            headers.put("contentType", "application/json");
            String messageId = envelope.path("headers").path("messageId").asText(null);
            if (messageId != null) {
                headers.put("messageId", messageId);
            }
            reply.put("message", "OK");
            JsonNode data = envelope.get("data");
            if (data == null || data.isNull() || data.isMissingNode()) {
                reply.put("data", "{}");
            } else {
                reply.set("data", data);
            }
            ws.sendText(MAPPER.writeValueAsString(reply), true);
        } catch (Exception e) {
            log.warn(
                    "DingTalk Stream [{}] failed to reply SYSTEM ping: {}",
                    channelLabel,
                    e.getClass().getSimpleName());
        }
    }

    private void ackFrame(WebSocket ws, JsonNode envelope) {
        try {
            ObjectNode ack = MAPPER.createObjectNode();
            ack.put("code", 200);
            ObjectNode headers = ack.putObject("headers");
            String messageId = envelope.path("headers").path("messageId").asText(null);
            if (messageId != null) {
                headers.put("messageId", messageId);
            }
            headers.put("contentType", "application/json");
            ack.put("message", "OK");
            ack.put("data", "{}");
            ws.sendText(MAPPER.writeValueAsString(ack), true);
        } catch (Exception e) {
            log.warn(
                    "DingTalk Stream [{}] failed to send ack: {}",
                    channelLabel,
                    e.getClass().getSimpleName());
        }
    }

    // -----------------------------------------------------------------
    //  Sanitization
    // -----------------------------------------------------------------

    static String sanitize(String text) {
        if (text == null) {
            return null;
        }
        String s = SECRET_QUERY.matcher(text).replaceAll("$1=***");
        s = SECRET_JSON.matcher(s).replaceAll("$1=***");
        return s;
    }

    private String describe(Throwable e) {
        if (e == null) {
            return "unknown";
        }
        Throwable t = e;
        if (t instanceof java.util.concurrent.CompletionException && t.getCause() != null) {
            t = t.getCause();
        }
        String msg = t.getMessage();
        if (t instanceof IllegalStateException && msg != null) {
            return sanitize(msg);
        }
        return t.getClass().getSimpleName();
    }

    private final class Listener implements WebSocket.Listener {
        private final long gen;
        private final StringBuilder partialFrame = new StringBuilder();

        Listener(long gen) {
            this.gen = gen;
        }

        private boolean stale() {
            return !running.get() || gen != generation.get();
        }

        @Override
        public void onOpen(WebSocket webSocket) {
            if (stale()) {
                webSocket.abort();
                return;
            }
            webSocket.request(1);
        }

        @Override
        public CompletionStage<?> onText(WebSocket webSocket, CharSequence data, boolean last) {
            partialFrame.append(data);
            if (last) {
                String text = partialFrame.toString();
                partialFrame.setLength(0);
                try {
                    handleFrame(webSocket, text);
                } catch (Exception e) {
                    log.warn(
                            "DingTalk Stream [{}] handler error: {}",
                            channelLabel,
                            e.getClass().getSimpleName());
                }
            }
            webSocket.request(1);
            return null;
        }

        @Override
        public CompletionStage<?> onPong(WebSocket webSocket, ByteBuffer message) {
            synchronized (lock) {
                if (currentSocket == webSocket || currentSocket == null) {
                    pendingPingSentMonoNs = 0L;
                    pendingProbe = false;
                    lastPongEpochMs = time.wallClockMs();
                }
            }
            webSocket.request(1);
            return null;
        }

        @Override
        public CompletionStage<?> onPing(WebSocket webSocket, ByteBuffer message) {
            // default implementation replies pong
            WebSocket.Listener.super.onPing(webSocket, message);
            webSocket.request(1);
            return null;
        }

        @Override
        public CompletionStage<?> onClose(WebSocket webSocket, int statusCode, String reason) {
            partialFrame.setLength(0);
            if (stale()) {
                return null;
            }
            log.info(
                    "DingTalk Stream [{}] closed code={}, reason={}",
                    channelLabel,
                    statusCode,
                    sanitize(reason));
            dropSocket(webSocket, "closed code=" + statusCode, false, false, false);
            return null;
        }

        @Override
        public void onError(WebSocket webSocket, Throwable error) {
            partialFrame.setLength(0);
            if (stale()) {
                return;
            }
            log.warn(
                    "DingTalk Stream [{}] socket error: {}",
                    channelLabel,
                    error == null ? "unknown" : error.getClass().getSimpleName());
            dropSocket(
                    webSocket,
                    "socket error: "
                            + (error == null ? "unknown" : error.getClass().getSimpleName()),
                    false,
                    false,
                    false);
        }
    }

    private record Endpoint(String url, String ticket) {}
}
