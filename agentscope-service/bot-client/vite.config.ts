import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const gateway = process.env.JAVA_BASE || "http://localhost:28080";

export default defineConfig({
  plugins: [react()],
  server: {
    port: 52774,
    proxy: {
      "/api": gateway,
      "/mcp": gateway,
    },
  },
});
