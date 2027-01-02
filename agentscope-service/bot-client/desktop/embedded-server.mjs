import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import net from "node:net";
import { spawn } from "node:child_process";

const MIME_TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".ico": "image/x-icon",
  ".woff": "font/woff",
  ".woff2": "font/woff2",
};

const API_PREFIXES = [
  "/bot-plaza",
  "/desktop-updates",
  "/sessions",
  "/chat",
  "/agent",
  "/schedule",
  "/credential",
  "/health",
  "/api",
];

function isApiPath(pathname) {
  return API_PREFIXES.some((prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`));
}

export function findFreePort(host = "127.0.0.1") {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on("error", reject);
    srv.listen(0, host, () => {
      const addr = srv.address();
      const port = typeof addr === "object" && addr ? addr.port : 0;
      srv.close(() => resolve(port));
    });
  });
}

async function waitForHealth(url, timeoutMs = 8000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url);
      if (res.ok) return true;
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 120));
  }
  return false;
}

function proxyHttpRequest(req, res, targetPort) {
  const upstream = http.request(
    {
      hostname: "127.0.0.1",
      port: targetPort,
      path: req.url,
      method: req.method,
      headers: {
        ...req.headers,
        host: `127.0.0.1:${targetPort}`,
      },
    },
    (upstreamRes) => {
      res.writeHead(upstreamRes.statusCode || 502, upstreamRes.headers);
      upstreamRes.pipe(res);
    },
  );
  upstream.on("error", (err) => {
    if (!res.headersSent) {
      res.writeHead(502, { "Content-Type": "application/json; charset=utf-8" });
      res.end(JSON.stringify({ error: `本地适配层暂不可用: ${err.message}` }));
    } else {
      res.end();
    }
  });
  req.pipe(upstream);
}

function serveStaticFile(distDir, pathname, res) {
  const resolvedRoot = path.resolve(distDir);
  const rel = pathname === "/" ? "index.html" : pathname.replace(/^\/+/, "");
  let target = path.resolve(resolvedRoot, rel);
  if (!target.startsWith(resolvedRoot + path.sep) && target !== resolvedRoot) {
    res.writeHead(403, { "Content-Type": "text/plain; charset=utf-8" });
    res.end("Forbidden");
    return;
  }
  if (!fs.existsSync(target) || fs.statSync(target).isDirectory()) {
    target = path.join(resolvedRoot, "index.html");
  }
  if (!fs.existsSync(target)) {
    res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" });
    res.end("bot-client dist/index.html not found");
    return;
  }
  const ext = path.extname(target).toLowerCase();
  res.writeHead(200, { "Content-Type": MIME_TYPES[ext] || "application/octet-stream" });
  fs.createReadStream(target).pipe(res);
}

export async function startEmbeddedServer({
  distDir,
  adapterEntry,
  dataDir,
  backendServiceUrl = "",
  startAdapter = true,
  proxyPort = 0,
  nodeExecPath = process.execPath,
  extraEnv = {},
} = {}) {
  let adapterChild = null;
  let adapterPort = proxyPort || 0;
  let adapterReady = Boolean(proxyPort);

  const explicitBackendUrl = String(backendServiceUrl || "").trim();
  if (startAdapter && adapterEntry && fs.existsSync(adapterEntry) && explicitBackendUrl) {
    adapterPort = await findFreePort("127.0.0.1");
    const childEnv = {
      ...process.env,
      ...extraEnv,
      ELECTRON_RUN_AS_NODE: "1",
      BOT_ADAPTER_PORT: String(adapterPort),
      ...(dataDir ? { BOT_DATA_DIR: dataDir } : {}),
      JAVA_BASE: explicitBackendUrl,
    };
    adapterChild = spawn(nodeExecPath, [adapterEntry], {
      env: childEnv,
      stdio: ["ignore", "pipe", "pipe"],
    });
    adapterReady = await waitForHealth(`http://127.0.0.1:${adapterPort}/health`, 6000);
  }

  const server = http.createServer((req, res) => {
    const parsedUrl = new URL(req.url || "/", "http://127.0.0.1");
    const pathname = parsedUrl.pathname;

    if (req.method === "GET" && pathname === "/healthz") {
      res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
      res.end(
        JSON.stringify({
          ok: true,
          mode: "embedded",
          adapterReady,
          adapterPort,
          backendServiceUrl: backendServiceUrl || "",
        }),
      );
      return;
    }

    if (isApiPath(pathname) && adapterPort > 0) {
      proxyHttpRequest(req, res, adapterPort);
      return;
    }

    serveStaticFile(distDir, pathname, res);
  });

  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => resolve());
  });

  const addr = server.address();
  const port = typeof addr === "object" && addr ? addr.port : 0;
  const baseUrl = `http://127.0.0.1:${port}`;

  async function close() {
    await new Promise((resolve) => server.close(() => resolve()));
    if (adapterChild && !adapterChild.killed) {
      adapterChild.kill("SIGTERM");
      await new Promise((resolve) => {
        const timer = setTimeout(() => {
          try {
            adapterChild.kill("SIGKILL");
          } catch {
            // ignore
          }
          resolve();
        }, 1500);
        adapterChild.once("exit", () => {
          clearTimeout(timer);
          resolve();
        });
      });
    }
  }

  return {
    port,
    baseUrl,
    adapterPort,
    adapterReady,
    close,
  };
}
