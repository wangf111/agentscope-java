import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

function requireProxyGateway(raw: string | undefined): string {
  const value = String(raw ?? "").trim();
  if (!value) {
    throw new Error("JAVA_BASE must be set explicitly to an http(s) URL for bot-client dev/preview proxy");
  }
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    throw new Error(`JAVA_BASE must be a valid http(s) URL: ${value}`);
  }
  if ((parsed.protocol !== "http:" && parsed.protocol !== "https:") || !parsed.host) {
    throw new Error(`JAVA_BASE must be a valid http(s) URL: ${value}`);
  }
  return value.replace(/\/+$/, "");
}

export default defineConfig(({ command, mode }) => {
  const loaded = loadEnv(mode, process.cwd(), "");
  const proxy =
    command === "serve"
      ? (() => {
          const gateway = requireProxyGateway(process.env.JAVA_BASE ?? loaded.JAVA_BASE);
          return {
            "/api": gateway,
            "/mcp": gateway,
          };
        })()
      : undefined;

  return {
    plugins: [react()],
    server: {
      port: 52774,
      ...(proxy ? { proxy } : {}),
    },
  };
});
