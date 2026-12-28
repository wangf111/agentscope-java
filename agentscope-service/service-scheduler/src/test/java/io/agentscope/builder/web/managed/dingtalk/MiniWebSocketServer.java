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

import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Base64;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * Minimal RFC 6455 WebSocket server on a plain {@link ServerSocket} for isolated tests. Supports
 * the opening handshake, reading masked client text / ping / pong / close frames, optionally
 * answering pings with pongs, a silent black-hole mode, and pushing server text frames.
 */
final class MiniWebSocketServer implements AutoCloseable {

    static final class Conn {
        final Socket socket;
        final OutputStream out;
        final List<String> texts = new CopyOnWriteArrayList<>();
        final AtomicInteger pings = new AtomicInteger();
        volatile boolean closed;
        volatile boolean closeReceived;

        Conn(Socket socket) throws IOException {
            this.socket = socket;
            this.out = socket.getOutputStream();
        }

        synchronized void sendFrame(int opcode, byte[] payload) throws IOException {
            ByteArrayOutputStream b = new ByteArrayOutputStream();
            b.write(0x80 | opcode);
            if (payload.length < 126) {
                b.write(payload.length);
            } else if (payload.length < 65536) {
                b.write(126);
                b.write((payload.length >> 8) & 0xff);
                b.write(payload.length & 0xff);
            } else {
                throw new IOException("frame too large for test server");
            }
            b.write(payload);
            out.write(b.toByteArray());
            out.flush();
        }

        void sendText(String text) throws IOException {
            sendFrame(0x1, text.getBytes(StandardCharsets.UTF_8));
        }
    }

    private final ServerSocket server;
    private final List<Conn> conns = new CopyOnWriteArrayList<>();
    private final AtomicInteger accepted = new AtomicInteger();
    volatile boolean replyPong = true;
    private volatile boolean stopped;

    MiniWebSocketServer() throws IOException {
        server = new ServerSocket(0, 50, InetAddress.getByName("127.0.0.1"));
        Thread t = new Thread(this::acceptLoop, "mini-ws-accept");
        t.setDaemon(true);
        t.start();
    }

    int port() {
        return server.getLocalPort();
    }

    int acceptedConnections() {
        return accepted.get();
    }

    List<Conn> connections() {
        return new ArrayList<>(conns);
    }

    List<Conn> openConnections() {
        List<Conn> open = new ArrayList<>();
        for (Conn c : conns) {
            if (!c.closed && !c.socket.isClosed()) {
                open.add(c);
            }
        }
        return open;
    }

    Conn latest() {
        return conns.isEmpty() ? null : conns.get(conns.size() - 1);
    }

    private void acceptLoop() {
        while (!stopped) {
            try {
                Socket s = server.accept();
                Thread t = new Thread(() -> handle(s), "mini-ws-conn");
                t.setDaemon(true);
                t.start();
            } catch (IOException e) {
                return;
            }
        }
    }

    private void handle(Socket s) {
        Conn c = null;
        try {
            InputStream in = s.getInputStream();
            ByteArrayOutputStream head = new ByteArrayOutputStream();
            int state = 0;
            while (state < 4) {
                int b = in.read();
                if (b < 0) {
                    return;
                }
                head.write(b);
                if (b == '\r' && (state == 0 || state == 2)) {
                    state++;
                } else if (b == '\n' && (state == 1 || state == 3)) {
                    state++;
                } else {
                    state = 0;
                }
            }
            String req = head.toString(StandardCharsets.US_ASCII);
            String key = null;
            for (String line : req.split("\r\n")) {
                int idx = line.indexOf(':');
                if (idx > 0
                        && line.substring(0, idx).trim().equalsIgnoreCase("Sec-WebSocket-Key")) {
                    key = line.substring(idx + 1).trim();
                }
            }
            String accept =
                    Base64.getEncoder()
                            .encodeToString(
                                    MessageDigest.getInstance("SHA-1")
                                            .digest(
                                                    (key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")
                                                            .getBytes(StandardCharsets.US_ASCII)));
            String resp =
                    "HTTP/1.1 101 Switching Protocols\r\n"
                            + "Upgrade: websocket\r\n"
                            + "Connection: Upgrade\r\n"
                            + "Sec-WebSocket-Accept: "
                            + accept
                            + "\r\n\r\n";
            s.getOutputStream().write(resp.getBytes(StandardCharsets.US_ASCII));
            s.getOutputStream().flush();
            c = new Conn(s);
            conns.add(c);
            accepted.incrementAndGet();
            readFrames(c, new DataInputStream(in));
        } catch (Exception ignored) {
            // connection ended
        } finally {
            if (c != null) {
                c.closed = true;
            }
            try {
                s.close();
            } catch (IOException ignored) {
                // ignore
            }
        }
    }

    private void readFrames(Conn c, DataInputStream in) throws IOException {
        ByteArrayOutputStream message = new ByteArrayOutputStream();
        while (true) {
            int b0;
            try {
                b0 = in.readUnsignedByte();
            } catch (EOFException e) {
                return;
            }
            int opcode = b0 & 0x0f;
            boolean fin = (b0 & 0x80) != 0;
            int b1 = in.readUnsignedByte();
            boolean masked = (b1 & 0x80) != 0;
            long len = b1 & 0x7f;
            if (len == 126) {
                len = in.readUnsignedShort();
            } else if (len == 127) {
                len = in.readLong();
            }
            byte[] mask = new byte[4];
            if (masked) {
                in.readFully(mask);
            }
            byte[] payload = new byte[(int) len];
            in.readFully(payload);
            if (masked) {
                for (int i = 0; i < payload.length; i++) {
                    payload[i] ^= mask[i % 4];
                }
            }
            switch (opcode) {
                case 0x0:
                case 0x1:
                case 0x2:
                    message.write(payload);
                    if (fin) {
                        c.texts.add(message.toString(StandardCharsets.UTF_8));
                        message.reset();
                    }
                    break;
                case 0x8:
                    c.closeReceived = true;
                    return;
                case 0x9:
                    c.pings.incrementAndGet();
                    if (replyPong) {
                        try {
                            c.sendFrame(0xA, payload);
                        } catch (IOException ignored) {
                            // ignore
                        }
                    }
                    break;
                default:
                    break;
            }
        }
    }

    @Override
    public void close() {
        stopped = true;
        try {
            server.close();
        } catch (IOException ignored) {
            // ignore
        }
        for (Conn c : conns) {
            try {
                c.socket.close();
            } catch (IOException ignored) {
                // ignore
            }
        }
    }
}
