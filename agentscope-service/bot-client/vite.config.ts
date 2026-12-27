import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const adapter = process.env.BOT_ADAPTER_URL || "http://127.0.0.1:52775";

export default defineConfig({
  plugins: [react()],
  server: {
    port: 52774,
    proxy: {
      "/bot-plaza": adapter,
      "/desktop-updates": adapter,
      "/sessions": adapter,
      "/chat": adapter,
      "/agent": adapter,
      "/schedule": adapter,
      "/credential": adapter,
      "/health": adapter,
      "/api": adapter,
    },
  },
});
