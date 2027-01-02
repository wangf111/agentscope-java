import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { fileURLToPath, URL } from 'node:url';

function requireApiProxyTarget(raw: string | undefined): string {
  const value = String(raw ?? '').trim();
  if (!value) {
    throw new Error(
      'FRONTEND_API_PROXY_TARGET (or JAVA_BASE) must be set explicitly to an http(s) URL for frontend dev server',
    );
  }
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    throw new Error(`FRONTEND_API_PROXY_TARGET (or JAVA_BASE) must be a valid http(s) URL: ${value}`);
  }
  if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.host) {
    throw new Error(`FRONTEND_API_PROXY_TARGET (or JAVA_BASE) must be a valid http(s) URL: ${value}`);
  }
  return value.replace(/\/+$/, '');
}

export default defineConfig(({ command, mode }) => {
  const loaded = loadEnv(mode, process.cwd(), '');
  const proxy =
    command === 'serve'
      ? {
          '/api': {
            target: requireApiProxyTarget(
              process.env.FRONTEND_API_PROXY_TARGET ??
                process.env.JAVA_BASE ??
                loaded.FRONTEND_API_PROXY_TARGET ??
                loaded.JAVA_BASE,
            ),
            changeOrigin: true,
          },
        }
      : undefined;

  return {
    plugins: [react(), tailwindcss()],
    resolve: {
      alias: {
        '@': fileURLToPath(new URL('./src', import.meta.url)),
      },
    },
    build: {
      outDir: '../aistio/ui',
      emptyOutDir: true,
    },
    server: {
      ...(proxy ? { proxy } : {}),
    },
  };
});
